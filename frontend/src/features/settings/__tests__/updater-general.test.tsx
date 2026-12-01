import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { HitlDiffModal } from '@/features/settings/HitlDiffModal';
import { SettingsApi, ShellApi, UpdaterApi, type QuitGuardStatus } from '@/lib/bridge';

const CJK_RE = /[\u4e00-\u9fff\u3400-\u4dbf\u3040-\u30ff\uac00-\ud7af]/;

function assertZeroCjkInMono(container: HTMLElement) {
  const monoNodes = container.querySelectorAll('.mono, code, pre, kbd, [role="log"]');
  for (const el of monoNodes) {
    const txt = el.textContent ?? '';
    expect(CJK_RE.test(txt), `CJK found in mono element: ${txt}`).toBe(false);
  }
}

describe('S_SETTINGS_GENERAL Auto-Updater, HITL Policy & Anti-Kill Guard', () => {
  beforeEach(async () => {
    await UpdaterApi.cancelDownload();
    await UpdaterApi.setInstallOnQuit(false);
    await UpdaterApi.skipVersion('');
    const cur = await SettingsApi.get();
    if (cur.updater.channel !== 'stable' || cur.updater.mirrorUrl) {
      const out = await SettingsApi.patch({
        caller: 'user',
        ops: [
          { path: 'updater.channel', value: 'stable' },
          { path: 'updater.downloadPolicy', value: 'notify-only' },
          { path: 'updater.mirrorUrl', value: '' },
        ],
      });
      if (out.hitlCard) {
        await SettingsApi.approvePatch(out.hitlCard.token);
      }
    }
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('enforces notify-only default, lights NavRail gear dot, supports skip & download verify + snapshot/rollback', async () => {
    const dlSpy = vi.spyOn(UpdaterApi, 'startDownload');
    const { container } = render(<App initialRoute="settings" />);

    fireEvent.click(await screen.findByTestId('settings-nav-general', undefined, { timeout: 5000 }));
    await screen.findByTestId('general-i18n-tab');

    // 1. Click Check for Updates under default notify-only -> zero auto-download
    fireEvent.click(screen.getByTestId('updater-check-now-btn'));
    await screen.findByTestId('updater-version-badge');
    expect(dlSpy).not.toHaveBeenCalled();

    // Quiet gear dot badge appears on NavRail + footer badge in Settings subnav
    const railSettings = screen.getByTestId('rail-settings');
    expect(railSettings.querySelector('.rh-rail-badge-dot')).not.toBeNull();
    expect(screen.getByTestId('settings-footer-update-badge')).toBeInTheDocument();
    expect(screen.getByTestId('updater-changelog').textContent).toContain('v2.1.0');
    assertZeroCjkInMono(container);

    // 2. Skip This Version clears gear dot badge
    fireEvent.click(screen.getByTestId('updater-skip-btn'));
    await waitFor(() => {
      expect(railSettings.querySelector('.rh-rail-badge-dot')).toBeNull();
    });
    const afterSkip = await SettingsApi.get();
    expect(afterSkip.updater.skippedVersion).toBe('v2.1.0');

    // 3. Switch channel to beta (HITL gated) -> check updates -> manual Download -> PASS badge
    const channelSelect = screen.getByTestId('updater-channel-select');
    expect(channelSelect).toBeInTheDocument();
    const out = await SettingsApi.patch({
      caller: 'user',
      ops: [{ path: 'updater.channel', value: 'beta' }],
    });
    expect(out.hitlCard).toBeDefined();
    await SettingsApi.approvePatch(out.hitlCard!.token);

    fireEvent.click(screen.getByTestId('updater-check-now-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('updater-version-badge').textContent).toContain('v2.2.0-beta.1');
    });

    fireEvent.click(screen.getByTestId('updater-download-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('updater-verify-badge').textContent).toContain('SHA-256 + Ed25519');
      expect(screen.getByTestId('updater-restart-btn')).not.toBeDisabled();
    });

    // 4. Install on Quit persists without closing app
    fireEvent.click(screen.getByTestId('updater-install-on-quit-btn'));
    await waitFor(async () => {
      const s = await SettingsApi.get();
      expect(s.updater.installOnQuit).toBe(true);
    });

    // 5. Create & Rollback snapshot (with ConfirmDialog)
    fireEvent.click(screen.getByTestId('updater-create-snapshot-btn'));
    const rollbackBtn = await screen.findByText(/回滚快照|Rollback/);
    fireEvent.click(rollbackBtn);
    await screen.findByTestId('snapshot-rollback-confirm');
    fireEvent.click(screen.getByTestId('snapshot-rollback-confirm-confirm'));
    await waitFor(() => {
      expect(screen.queryByTestId('snapshot-rollback-confirm')).not.toBeInTheDocument();
    });
    assertZeroCjkInMono(container);
    await UpdaterApi.cancelDownload();
  });

  it('requires HITL Diff confirmation for mirrorUrl and shows verification discard alert on failure', async () => {
    render(<App initialRoute="settings" />);
    fireEvent.click(await screen.findByTestId('settings-nav-general', undefined, { timeout: 5000 }));

    const mirrorInput = await screen.findByTestId('updater-mirror-input');
    fireEvent.change(mirrorInput, { target: { value: 'http://127.0.0.1:9000/mirror' } });
    fireEvent.click(screen.getByTestId('updater-apply-mirror-btn'));

    const modal = await screen.findByTestId('hitl-diff-modal');
    expect(modal).toHaveAttribute('role', 'dialog');
    expect(modal).toHaveAttribute('aria-modal', 'true');
    expect(modal.textContent).toContain('updater.mirrorUrl');
    fireEvent.click(screen.getByTestId('hitl-approve-btn'));
    await waitFor(async () => {
      expect(screen.queryByTestId('hitl-diff-modal')).not.toBeInTheDocument();
      const s = await SettingsApi.get();
      expect(s.updater.mirrorUrl).toBe('http://127.0.0.1:9000/mirror');
    });

    // Verify failure alert when download verification fails
    vi.spyOn(UpdaterApi, 'startDownload').mockResolvedValueOnce({
      currentVersion: '1.0.0',
      latestVersion: 'v2.1.0',
      channel: 'stable',
      checkInterval: 'daily',
      downloadPolicy: 'notify-only',
      proxyMode: 'system',
      state: 'error',
      updateAvailable: true,
      skipped: false,
      assetSize: 40265318,
      downloadedBytes: 0,
      totalBytes: 40265318,
      progressPercent: 0,
      verifyStatus: 'fail',
      verified: false,
      installOnQuit: false,
      lastError: 'downloaded package Ed25519 signature verification failed',
      restartPending: false,
    });
    fireEvent.click(screen.getByTestId('updater-check-now-btn'));
    await screen.findByTestId('updater-download-btn');
    fireEvent.click(screen.getByTestId('updater-download-btn'));
    const errAlert = await screen.findByTestId('updater-error-alert');
    expect(errAlert.textContent).toContain('Ed25519');
    expect(screen.getByTestId('updater-restart-btn')).toBeDisabled();
  });

  it('opens 3-choice Anti-Kill Guard modal on Restart & Update and Window Close when tasks are active', async () => {
    const busyGuard: QuitGuardStatus = {
      allowed: false,
      reasons: ['1 active SSH PTY session(s)', '1 pending Agent HITL approval(s)'],
      counts: {
        sshSessions: 1,
        sftpTransfers: 0,
        workflowRuns: 0,
        agentRuns: 0,
        pendingHitl: 1,
        updaterDownloading: false,
        totalBlocking: 2,
      },
    };
    vi.spyOn(UpdaterApi, 'checkRestartGuard').mockResolvedValue(busyGuard);
    vi.spyOn(ShellApi, 'canQuit').mockResolvedValue(busyGuard);
    const prepareSpy = vi.spyOn(UpdaterApi, 'prepareInstall');

    const { container } = render(<App initialRoute="settings" />);
    fireEvent.click(await screen.findByTestId('settings-nav-general', undefined, { timeout: 5000 }));
    fireEvent.click(screen.getByTestId('updater-check-now-btn'));
    await screen.findByTestId('updater-download-btn');
    fireEvent.click(screen.getByTestId('updater-download-btn'));
    await waitFor(
      () => {
        expect(screen.getByTestId('updater-restart-btn')).not.toBeDisabled();
      },
      { timeout: 5000 },
    );

    // Click Restart & Update Now -> Anti-Kill Guard Modal appears with 3 choices
    fireEvent.click(screen.getByTestId('updater-restart-btn'));
    const guardModal = await screen.findByTestId('anti-kill-guard-modal');
    expect(guardModal).toBeInTheDocument();
    expect(guardModal).toHaveAttribute('role', 'dialog');
    expect(guardModal).toHaveAttribute('aria-modal', 'true');
    expect(screen.getByTestId('guard-active-counts').textContent).toContain('(1)');
    expect(screen.getByTestId('guard-wait-btn')).toBeInTheDocument();
    expect(screen.getByTestId('guard-install-on-quit-btn')).toBeInTheDocument();
    expect(screen.getByTestId('guard-force-restart-btn')).toBeInTheDocument();
    assertZeroCjkInMono(container);

    // Choose Wait for Tasks -> calls prepareInstall('wait_completion')
    fireEvent.click(screen.getByTestId('guard-wait-btn'));
    await waitFor(() => {
      expect(prepareSpy).toHaveBeenCalledWith('wait_completion');
    });

    // Even if UpdaterApi.cancelWait() rejects, handleCancelWait closes the modal cleanly
    const cancelSpy = vi.spyOn(UpdaterApi, 'cancelWait').mockRejectedValueOnce(new Error('rpc transport closed'));
    fireEvent.click(await screen.findByTestId('guard-cancel-wait-btn'));
    await waitFor(() => {
      expect(cancelSpy).toHaveBeenCalledTimes(1);
      expect(screen.queryByTestId('anti-kill-guard-modal')).not.toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: /关闭窗口|Close window/i }));
    await screen.findByTestId('anti-kill-guard-modal');
  });

  it('supports silent Check for Updates via Command Palette without blocking modal', async () => {
    const checkSpy = vi.spyOn(UpdaterApi, 'checkNow');
    render(<App initialRoute="hosts" />);

    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    const searchInput = await screen.findByTestId('palette-input');
    fireEvent.change(searchInput, { target: { value: '更新' } });

    const checkItem = await screen.findByText('检查软件更新');
    fireEvent.click(checkItem);

    await waitFor(() => {
      expect(checkSpy).toHaveBeenCalledTimes(1);
    });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('handles wait_completion polling and cancellation when closing window without a staged update', async () => {
    const busyGuard: QuitGuardStatus = {
      allowed: false,
      reasons: ['1 active SSH PTY session(s)'],
      counts: {
        sshSessions: 1,
        sftpTransfers: 0,
        workflowRuns: 0,
        agentRuns: 0,
        pendingHitl: 0,
        updaterDownloading: false,
        totalBlocking: 1,
      },
    };
    const clearGuard: QuitGuardStatus = {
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
    };
    const canQuitSpy = vi.spyOn(ShellApi, 'canQuit').mockResolvedValue(busyGuard);

    render(<App initialRoute="hosts" />);
    fireEvent.click(await screen.findByRole('button', { name: /关闭窗口|Close window/i }));

    const guardModal = await screen.findByTestId('anti-kill-guard-modal');
    expect(guardModal).toHaveAttribute('role', 'dialog');
    expect(guardModal).toHaveAttribute('aria-modal', 'true');

    // Choose wait_completion -> enters waiting state without staged update
    fireEvent.click(screen.getByTestId('guard-wait-btn'));
    await screen.findByTestId('guard-waiting-alert');
    expect(screen.getByTestId('guard-wait-btn')).toBeDisabled();

    // Cancel wait -> exits waiting state and closes modal cleanly
    fireEvent.click(screen.getByTestId('guard-cancel-wait-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('anti-kill-guard-modal')).not.toBeInTheDocument();
    });

    // Re-open close guard, choose wait_completion, then clear blockers -> auto-closes modal
    fireEvent.click(screen.getByRole('button', { name: /关闭窗口|Close window/i }));
    await screen.findByTestId('anti-kill-guard-modal');
    fireEvent.click(screen.getByTestId('guard-wait-btn'));
    await screen.findByTestId('guard-waiting-alert');

    canQuitSpy.mockResolvedValue(clearGuard);
    await waitFor(
      () => {
        expect(screen.queryByTestId('anti-kill-guard-modal')).not.toBeInTheDocument();
      },
      { timeout: 2500 },
    );
  });

  it('renders HitlDiffModal safely with null card, supports error && onForceClose, and leaves zero inert/listbox overlays after Select -> HITL -> Escape', async () => {
    const onApprove = vi.fn();
    const onReject = vi.fn();
    const onForceClose = vi.fn();

    // 1. Controlled mount with card === null renders zero dialogs and zero errors
    const { rerender, unmount } = render(
      <HitlDiffModal card={null} locale="zh-CN" onApprove={onApprove} onReject={onReject} />,
    );
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    // 2. When error && onForceClose are set, Escape calls onForceClose instead of onReject
    rerender(
      <HitlDiffModal
        card={{
          token: 'hitl-tok-1',
          summary: 'Change updater.channel',
          unifiedDiff: '--- a/settings.json\n+++ b/settings.json\n-stable\n+beta',
          expiresAt: new Date(Date.now() + 60_000).toISOString(),
          diffs: [{ path: 'updater.channel', oldValue: 'stable', newValue: 'beta', risk: 'high' }],
        }}
        locale="zh-CN"
        error="stale token"
        onApprove={onApprove}
        onReject={onReject}
        onForceClose={onForceClose}
      />,
    );
    const modal = await screen.findByTestId('hitl-diff-modal');
    fireEvent.keyDown(modal, { key: 'Escape' });
    await waitFor(() => {
      expect(onForceClose).toHaveBeenCalledTimes(1);
    });
    expect(onReject).not.toHaveBeenCalled();
    unmount();

    // 3. Select (updater-channel-select) -> HITL -> Escape leaves zero listbox / inert overlays
    render(<App initialRoute="settings" />);
    fireEvent.click(await screen.findByTestId('settings-nav-general', undefined, { timeout: 5000 }));

    const channelSelect = await screen.findByTestId('updater-channel-select');
    fireEvent.click(channelSelect);
    const betaOption = await screen.findByRole('option', { name: /测试版|Beta/i });
    fireEvent.pointerDown(betaOption);
    fireEvent.mouseDown(betaOption);
    fireEvent.pointerUp(betaOption);
    fireEvent.mouseUp(betaOption);
    fireEvent.click(betaOption);

    const hitlModal = await screen.findByTestId('hitl-diff-modal');
    expect(hitlModal).toHaveAttribute('aria-modal', 'true');
    fireEvent.keyDown(hitlModal, { key: 'Escape' });

    await waitFor(() => {
      expect(screen.queryByTestId('hitl-diff-modal')).not.toBeInTheDocument();
      expect(screen.queryByRole('listbox')).not.toBeInTheDocument();
      expect(document.querySelectorAll('[role="listbox"]:not([data-closed])')).toHaveLength(0);
      expect(document.querySelectorAll('[data-base-ui-inert]')).toHaveLength(0);
    });
    expect(channelSelect).toHaveAttribute('aria-expanded', 'false');
  });
});
