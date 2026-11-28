import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { SettingsApi, UpdaterApi } from '@/lib/bridge';

describe('Desktop Shell Frame, Palette & Live Log Bar', () => {
  afterEach(async () => {
    vi.restoreAllMocks();
    const cur = await SettingsApi.get();
    if (cur.ui.locale !== 'zh-CN') {
      await SettingsApi.patch({
        caller: 'user',
        ops: [{ path: 'ui.locale', value: 'zh-CN' }],
      });
    }
  });

  it('toggles 52px/172px rail, opens Command Palette, expands Live Log Bar, and sets aria-labels', async () => {
    render(<App />);

    const rail = await screen.findByTestId('nav-rail');
    expect(rail.className).toBe('rh-rail');

    // Expand rail
    const toggleRailBtn = screen.getByRole('button', { name: /navigation rail/i });
    fireEvent.click(toggleRailBtn);
    await waitFor(() => {
      expect(screen.getByTestId('nav-rail').className).toContain('is-expanded');
    });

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
});
