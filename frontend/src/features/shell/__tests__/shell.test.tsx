import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { I18nApi, SettingsApi, ShellApi, UpdaterApi } from '@/lib/bridge';
import { defaultSettings, type Settings } from '@/lib/settings-schema';

describe('Desktop Shell Frame, Palette & Live Log Bar', () => {
  afterEach(async () => {
    cleanup();
    await new Promise((r) => setTimeout(r, 0));
    vi.restoreAllMocks();
    const defaults = defaultSettings();
    const cur = await SettingsApi.get();
    const ops: Array<{ path: string; value: unknown }> = [];
    if (
      cur.appearance.mode !== defaults.appearance.mode ||
      cur.appearance.theme !== defaults.appearance.theme ||
      cur.appearance.density !== defaults.appearance.density ||
      cur.appearance.radius !== defaults.appearance.radius ||
      Object.keys(cur.appearance.overrides ?? {}).length > 0
    ) {
      ops.push({ path: 'appearance', value: defaults.appearance });
    }
    if (
      cur.ui.locale !== defaults.ui.locale ||
      cur.ui.railExpanded !== defaults.ui.railExpanded ||
      cur.ui.logBarExpanded !== defaults.ui.logBarExpanded
    ) {
      ops.push({ path: 'ui', value: defaults.ui });
    }
    if (ops.length > 0) {
      await SettingsApi.patch({ caller: 'user', ops });
    }
    document.documentElement.lang = defaults.ui.locale;
    document.documentElement.setAttribute('data-theme', defaults.appearance.mode);
  });

  it('toggles 52px/172px rail, omits duplicate rail theme button, opens Command Palette, expands Live Log Bar, and sets aria-labels', async () => {
    render(<App />);

    const rail = await screen.findByTestId('nav-rail');
    expect(rail.className).toBe('rh-rail');
    expect(screen.queryByTestId('rail-theme')).not.toBeInTheDocument();
    expect(screen.getByTestId('titlebar-theme')).toBeInTheDocument();

    // Expand rail and confirm duplicate theme toggle stays absent
    const toggleRailBtn = screen.getByRole('button', { name: /navigation rail/i });
    fireEvent.click(toggleRailBtn);
    await waitFor(() => {
      expect(screen.getByTestId('nav-rail').className).toContain('is-expanded');
    });
    expect(screen.queryByTestId('rail-theme')).not.toBeInTheDocument();

    // Open Command Palette via rail button and navigate to Workflows
    fireEvent.click(screen.getByTestId('rail-palette'));
    const paletteInput = await screen.findByTestId('palette-input');
    fireEvent.change(paletteInput, { target: { value: 'Workflow' } });
    fireEvent.keyDown(paletteInput, { key: 'Enter' });

    await waitFor(() => {
      expect(screen.queryByTestId('palette-input')).not.toBeInTheDocument();
    });

    // Expand bottom Live Log Bar and verify REDACTED marker & pure ASCII log stream
    fireEvent.click(screen.getByTestId('logbar-toggle'));
    const logStream = await screen.findByRole('log');
    expect(logStream.textContent).toContain('[REDACTED_SECRET]');
    expect(/[\u4e00-\u9fff]/.test(logStream.textContent ?? '')).toBe(false);

    // Every button on page has accessible name
    for (const btn of screen.getAllByRole('button')) {
      const name = btn.getAttribute('aria-label') || btn.textContent?.trim();
      expect(name, 'Interactive button missing accessible name').toBeTruthy();
    }
  });

  it('does not leak Enter onto a previously focused Select trigger after Select -> Ctrl+K -> Enter', async () => {
    const checkSpy = vi.spyOn(UpdaterApi, 'checkNow');
    const windowKeydownSpy = vi.fn();
    window.addEventListener('keydown', windowKeydownSpy);

    try {
      render(<App initialRoute="settings" />);
      fireEvent.click(await screen.findByTestId('settings-nav-general'));

      // 1. Interact with Select (ui-locale-select) so focus returns to its trigger
      const localeTrigger = await screen.findByTestId('ui-locale-select');
      fireEvent.click(localeTrigger);
      const enOption = await screen.findByRole('option', { name: /en-US/i });
      fireEvent.pointerDown(enOption);
      fireEvent.mouseDown(enOption);
      fireEvent.pointerUp(enOption);
      fireEvent.mouseUp(enOption);
      fireEvent.click(enOption);

      await waitFor(() => {
        expect(screen.queryByRole('listbox')).not.toBeInTheDocument();
        expect(document.activeElement).toBe(localeTrigger);
      });

      // 2. Open CommandPalette via Ctrl+K, search Check for Updates, press Enter
      fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
      const paletteInput = await screen.findByTestId('palette-input');
      await waitFor(() => {
        expect(document.activeElement).toBe(paletteInput);
      });

      fireEvent.change(paletteInput, { target: { value: 'Check for Updates' } });
      await within(screen.getByRole('dialog')).findByText('Check for Updates');

      windowKeydownSpy.mockClear();
      const enterEvent = new KeyboardEvent('keydown', {
        key: 'Enter',
        bubbles: true,
        cancelable: true,
      });
      await act(async () => {
        paletteInput.dispatchEvent(enterEvent);
      });
      // Flush FloatingFocusManager's queueMicrotask focus restoration
      await act(async () => {
        await Promise.resolve();
      });

      // Mimic Chromium's trailing activation if keydown was NOT defaultPrevented
      if (!enterEvent.defaultPrevented && document.activeElement instanceof HTMLElement) {
        fireEvent.click(document.activeElement);
      }

      await waitFor(() => {
        expect(checkSpy).toHaveBeenCalledTimes(1);
        expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      });

      // 3. Verify Enter was intercepted and Select listbox / inert overlay never opened
      expect(enterEvent.defaultPrevented).toBe(true);
      expect(
        windowKeydownSpy.mock.calls.some(([ev]) => (ev as KeyboardEvent).key === 'Enter'),
      ).toBe(false);
      expect(screen.queryByRole('listbox')).not.toBeInTheDocument();
      expect(document.querySelectorAll('[role="listbox"]:not([data-closed])')).toHaveLength(0);
      expect(document.querySelectorAll('[data-base-ui-inert]')).toHaveLength(0);
      expect(localeTrigger).toHaveAttribute('aria-expanded', 'false');

      // 4. Shell controls remain clickable; re-opening Ctrl+K starts with empty query
      fireEvent.click(screen.getByTestId('rail-settings'));
      fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
      const reopenedInput = (await screen.findByTestId('palette-input')) as HTMLInputElement;
      expect(reopenedInput.value).toBe('');
      fireEvent.keyDown(reopenedInput, { key: 'Escape' });
      await waitFor(() => {
        expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      });
      expect(screen.queryByRole('listbox')).not.toBeInTheDocument();
      expect(document.querySelectorAll('[role="listbox"]:not([data-closed])')).toHaveLength(0);
      expect(document.querySelectorAll('[data-base-ui-inert]')).toHaveLength(0);
    } finally {
      window.removeEventListener('keydown', windowKeydownSpy);
    }
  });

  it('switches UI locale via Ctrl+K Command Palette and syncs documentElement.lang', async () => {
    render(<App />);
    const localeBtn = await screen.findByRole('button', { name: 'Quick switch interface language' });
    expect(localeBtn.textContent).toContain('zh-CN');
    expect(document.documentElement.lang).toBe('zh-CN');

    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    const paletteInput = await screen.findByTestId('palette-input');
    fireEvent.change(paletteInput, { target: { value: 'en-US' } });
    const enResult = await within(screen.getByRole('dialog')).findByRole('button', {
      name: /en-US|English/i,
    });
    fireEvent.click(enResult);

    await waitFor(() => {
      expect(localeBtn.textContent).toContain('en-US');
      expect(document.documentElement.lang).toBe('en-US');
    });

    // Switch back to zh-CN via Ctrl+K
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    const paletteInput2 = await screen.findByTestId('palette-input');
    fireEvent.change(paletteInput2, { target: { value: 'zh-CN' } });
    const zhResult = await within(screen.getByRole('dialog')).findByRole('button', {
      name: /zh-CN|Chinese/i,
    });
    fireEvent.click(zhResult);

    await waitFor(() => {
      expect(localeBtn.textContent).toContain('zh-CN');
      expect(document.documentElement.lang).toBe('zh-CN');
    });
  });

  it('switches UI locale via Titlebar dropdown menu, shows disabled ja-JP next-version preview, and keeps .mono ASCII-only', async () => {
    render(<App />);
    const localeBtn = await screen.findByTestId('titlebar-locale-trigger');
    expect(localeBtn.textContent).toContain('zh-CN');

    fireEvent.click(localeBtn);
    const menu = await screen.findByTestId('titlebar-locale-menu');
    expect(within(menu).getByTestId('titlebar-locale-option-zh-CN')).toHaveAttribute('data-active', 'true');
    const jaPreview = within(menu).getByTestId('titlebar-locale-option-ja-JP-preview');
    expect(jaPreview).toHaveAttribute('aria-disabled', 'true');
    expect(jaPreview.textContent).toContain('日本語');
    expect(jaPreview.textContent).toContain('ja-JP');
    expect(jaPreview.textContent).toContain('下一版');

    // Verify strict ASCII-only inside every .mono span within the open locale dropdown
    for (const monoEl of Array.from(menu.querySelectorAll('.mono'))) {
      expect(/[\u3040-\u30ff\u3400-\u4dbf\u4e00-\u9fff]/.test(monoEl.textContent ?? '')).toBe(false);
    }

    fireEvent.click(within(menu).getByTestId('titlebar-locale-option-en-US'));
    await waitFor(() => {
      expect(localeBtn.textContent).toContain('en-US');
      expect(document.documentElement.lang).toBe('en-US');
    });

    // Reopen in en-US and verify Japanese preview badge localizes to "Soon"
    fireEvent.click(localeBtn);
    const menuEn = await screen.findByTestId('titlebar-locale-menu');
    expect(within(menuEn).getByTestId('titlebar-locale-option-en-US')).toHaveAttribute('data-active', 'true');
    expect(within(menuEn).getByTestId('titlebar-locale-option-ja-JP-preview').textContent).toContain('Soon');
  });

  it('promotes installed external ja-JP pack to selectable option and hides disabled preview row', async () => {
    vi.spyOn(I18nApi, 'listLocales').mockResolvedValue([
      { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
      { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
      { code: 'ja-JP', name: '日本語', builtIn: false, coverage: 92, valid: true },
    ]);
    vi.spyOn(I18nApi, 'getPack').mockResolvedValue({});

    render(<App />);
    const localeBtn = await screen.findByTestId('titlebar-locale-trigger');
    fireEvent.click(localeBtn);
    const menu = await screen.findByTestId('titlebar-locale-menu');

    await waitFor(() => {
      expect(within(menu).getByTestId('titlebar-locale-option-ja-JP')).toBeInTheDocument();
    });
    expect(within(menu).queryByTestId('titlebar-locale-option-ja-JP-preview')).not.toBeInTheDocument();
  });

  it('preserves final theme and alternating locale under rapid thrashing with out-of-order RPC latencies', async () => {
    let state: Settings = defaultSettings();
    let toggleCallIdx = 0;
    let localeCallIdx = 0;
    const localeArgs: string[] = [];
    const pendingCalls = new Set<Promise<Settings>>();

    vi.spyOn(SettingsApi, 'get').mockImplementation(async () => structuredClone(state));
    vi.spyOn(ShellApi, 'toggleThemeMode').mockImplementation(() => {
      const idx = toggleCallIdx++;
      const delay = idx === 0 ? 45 : 5;
      const p = (async () => {
        await new Promise((r) => setTimeout(r, delay));
        const nextMode = state.appearance.mode === 'dark' ? 'light' : 'dark';
        state = {
          ...state,
          appearance: {
            ...state.appearance,
            mode: nextMode,
            theme: nextMode === 'dark' ? 'obsidian-charcoal-v2' : 'routehelm-daylight',
          },
        };
        return structuredClone(state);
      })();
      pendingCalls.add(p);
      void p.finally(() => pendingCalls.delete(p));
      return p;
    });
    vi.spyOn(I18nApi, 'setLocale').mockImplementation((loc: string) => {
      localeArgs.push(loc);
      const idx = localeCallIdx++;
      const delay = idx === 0 ? 40 : 5;
      const p = (async () => {
        await new Promise((r) => setTimeout(r, delay));
        state = { ...state, ui: { ...state.ui, locale: loc } };
        return structuredClone(state);
      })();
      pendingCalls.add(p);
      void p.finally(() => pendingCalls.delete(p));
      return p;
    });

    try {
      render(<App />);
      const themeBtn = await screen.findByTestId('titlebar-theme');
      const localeBtn = screen.getByRole('button', { name: 'Quick switch interface language' });
      await waitFor(() => {
        expect(document.documentElement.getAttribute('data-theme')).toBe('light');
        expect(localeBtn.textContent).toContain('zh-CN');
      });

      const sequence = ['en-US', 'zh-CN', 'en-US', 'zh-CN', 'en-US'];
      for (const nextLoc of sequence) {
        fireEvent.click(themeBtn);
        fireEvent.click(localeBtn);
        const opt = await screen.findByTestId(`titlebar-locale-option-${nextLoc}`);
        fireEvent.click(opt);
      }

      await waitFor(
        () => {
          expect(toggleCallIdx).toBe(5);
          expect(localeCallIdx).toBe(5);
          expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
          expect(localeBtn.textContent).toContain('en-US');
        },
        { timeout: 5000 },
      );
      expect(localeArgs).toEqual(['en-US', 'zh-CN', 'en-US', 'zh-CN', 'en-US']);
    } finally {
      await Promise.allSettled(Array.from(pendingCalls));
    }
  });

  it('guards boot hydration against overwriting early user rail, log bar, theme, and locale actions', async () => {
    let resolveBootSettings!: (s: Settings) => void;
    const deferredBoot = new Promise<Settings>((resolve) => {
      resolveBootSettings = resolve;
    });
    vi.spyOn(SettingsApi, 'get').mockReturnValueOnce(deferredBoot);

    render(<App />);
    fireEvent.click(screen.getByRole('button', { name: /navigation rail/i }));
    fireEvent.click(screen.getByTestId('logbar-toggle'));
    fireEvent.click(screen.getByTestId('titlebar-theme'));
    fireEvent.click(screen.getByTestId('titlebar-locale-trigger'));
    fireEvent.click(await screen.findByTestId('titlebar-locale-option-en-US'));

    await waitFor(
      () => {
        expect(screen.getByTestId('nav-rail').className).toContain('is-expanded');
        expect(screen.getByTestId('live-log-bar').className).toContain('is-expanded');
        expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
        expect(screen.getByRole('button', { name: 'Quick switch interface language' }).textContent).toContain(
          'en-US',
        );
      },
      { timeout: 5000 },
    );

    // Now resolve the slow initial SettingsApi.get() with stale light / collapsed defaults
    await act(async () => {
      const stale = defaultSettings();
      stale.ui.railExpanded = false;
      stale.ui.logBarExpanded = false;
      stale.ui.locale = 'zh-CN';
      stale.appearance.mode = 'light';
      resolveBootSettings(stale);
      await Promise.resolve();
    });

    expect(screen.getByTestId('nav-rail').className).toContain('is-expanded');
    expect(screen.getByTestId('live-log-bar').className).toContain('is-expanded');
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
    expect(screen.getByRole('button', { name: 'Quick switch interface language' }).textContent).toContain(
      'en-US',
    );
  });

  it('hydrates rail and log bar on fresh mount when user has not interacted', async () => {
    const hydrated = defaultSettings();
    hydrated.ui.railExpanded = true;
    hydrated.ui.logBarExpanded = true;
    vi.spyOn(SettingsApi, 'get').mockResolvedValueOnce(hydrated);

    render(<App />);
    await waitFor(() => {
      expect(screen.getByTestId('nav-rail').className).toContain('is-expanded');
      expect(screen.getByTestId('live-log-bar').className).toContain('is-expanded');
    });
  });
});
