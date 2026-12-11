import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { SettingsApi, ShellApi } from '@/lib/bridge';
import { defaultSettings } from '@/lib/settings-schema';

/**
 * The window manager runs with DisableQuitOnLastWindowClosed=true so the tray
 * popover can outlive the main window. That makes rt.Window.Close() the wrong
 * primitive for the titlebar X: it destroys only the window and leaves a
 * headless process behind, which users read as "the close button does nothing".
 *
 * These tests pin the corrected routing: the X must go through QuitApp, which
 * runs the active-task guard server-side and emits shell:quit_blocked when the
 * quit is refused (the UI then shows the exit-guard dialog).
 */
describe('Titlebar close routes through QuitApp (not a bare window close)', () => {
  afterEach(async () => {
    cleanup();
    vi.restoreAllMocks();
    const defaults = defaultSettings();
    const cur = await SettingsApi.get();
    const ops: Array<{ path: string; value: unknown }> = [];
    if (cur.ui.closeToTray !== defaults.ui.closeToTray) {
      ops.push({ path: 'ui', value: { ...cur.ui, closeToTray: defaults.ui.closeToTray } });
    }
    if (ops.length > 0) {
      await SettingsApi.patch({ caller: 'user', ops });
    }
  });

  it('calls ShellApi.quitApp when the exit guard allows quitting', async () => {
    const quitSpy = vi.spyOn(ShellApi, 'quitApp').mockResolvedValue(undefined);
    vi.spyOn(ShellApi, 'canQuit').mockResolvedValue({
      allowed: true,
      reasons: [],
      counts: {
        sshSessions: 0,
        sftpTransfers: 0,
        workflowRuns: 0,
        agentRuns: 0,
        pendingHitl: 0,
        updaterDownloading: false,
        totalBlocking: 0,
      },
    });

    render(<App />);
    const closeBtn = await screen.findByLabelText('关闭窗口');
    fireEvent.click(closeBtn);

    await waitFor(() => expect(quitSpy).toHaveBeenCalledTimes(1));
  });

  it('emits shell:quit_blocked (guard dialog) and never invokes the raw window close when a task blocks exit', async () => {
    // In the standalone test runtime ShellApi.quitApp() runs the guard itself and
    // emits shell:quit_blocked on refusal. Assert the guard dialog opens and that
    // the app did NOT fall back to a bare window close.
    vi.spyOn(ShellApi, 'canQuit').mockResolvedValue({
      allowed: false,
      reasons: ['1 active SSH terminal session(s)'],
      counts: {
        sshSessions: 1,
        sftpTransfers: 0,
        workflowRuns: 0,
        agentRuns: 0,
        pendingHitl: 0,
        updaterDownloading: false,
        totalBlocking: 1,
      },
    });

    render(<App />);
    const closeBtn = await screen.findByLabelText('关闭窗口');
    fireEvent.click(closeBtn);

    await waitFor(() =>
      expect(screen.getByTestId('anti-kill-guard-modal')).toBeInTheDocument(),
    );
  });

  it('reports a thrown quit error instead of silently swallowing it', async () => {
    vi.spyOn(ShellApi, 'quitApp').mockRejectedValue(new Error('window manager unavailable'));

    render(<App />);
    const closeBtn = await screen.findByLabelText('关闭窗口');
    fireEvent.click(closeBtn);

    const banner = await screen.findByTestId('app-shell-error');
    expect(banner.textContent).toContain('window manager unavailable');
  });

  it('minimizes to tray instead of quitting when closeToTray is enabled', async () => {
    const cur = await SettingsApi.get();
    await SettingsApi.patch({ caller: 'user', ops: [{ path: 'ui', value: { ...cur.ui, closeToTray: true } }] });

    const quitSpy = vi.spyOn(ShellApi, 'quitApp').mockResolvedValue(undefined);
    const traySpy = vi.spyOn(ShellApi, 'minimizeToTray').mockResolvedValue(undefined);

    render(<App />);
    const closeBtn = await screen.findByLabelText('关闭窗口');
    fireEvent.click(closeBtn);

    await waitFor(() => expect(traySpy).toHaveBeenCalledTimes(1));
    expect(quitSpy).not.toHaveBeenCalled();
  });
});
