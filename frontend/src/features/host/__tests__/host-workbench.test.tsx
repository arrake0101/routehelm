import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { EditHostModal } from '@/features/host/EditHostModal';
import { HostOverviewTab } from '@/features/host/HostOverviewTab';
import { SftpFilesTab } from '@/features/host/SftpFilesTab';
import { SshTerminalTab } from '@/features/host/SshTerminalTab';
import { resetHostTerminal } from '@/features/host/sshSessionPool';
import { HostsApi, SftpApi, SshApi, type HostRecord } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';

describe('Wave 2 Host Workbench, Email Import, SSH PTY & SFTP', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });
  it('filters VPS tree by search/tag, selects multiple hosts for batch actions, and handles empty search', async () => {
    render(<App />);

    await screen.findByTestId('vps-item-jp-tokyo-01');
    expect(screen.getByTestId('vps-item-sg-bgp-02')).toBeInTheDocument();

    // Search filters down to jp-tokyo-01
    const search = screen.getByTestId('vps-search-input');
    fireEvent.change(search, { target: { value: 'tokyo' } });
    expect(screen.queryByTestId('vps-item-sg-bgp-02')).not.toBeInTheDocument();
    expect(screen.getByTestId('vps-item-jp-tokyo-01')).toBeInTheDocument();

    // Empty search query shows reset option
    fireEvent.change(search, { target: { value: 'zz-nonexistent-99' } });
    expect(screen.getByText(/未找到匹配的主机|No matching hosts/)).toBeInTheDocument();
    fireEvent.change(search, { target: { value: '' } });

    // Tag filter 'landing' shows us-lax-03
    fireEvent.click(screen.getByTestId('vps-tag-landing'));
    expect(screen.getByTestId('vps-item-us-lax-03')).toBeInTheDocument();
    expect(screen.queryByTestId('vps-item-jp-tokyo-01')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('vps-tag-all'));
    await screen.findByTestId('vps-item-jp-tokyo-01');

    // Multi-select shows batch bar and opens Agent drawer with host context
    fireEvent.click(screen.getByTestId('vps-check-jp-tokyo-01'));
    fireEvent.click(screen.getByTestId('vps-check-sg-bgp-02'));
    const batchBar = await screen.findByTestId('vps-batch-bar');
    expect(batchBar.textContent).toContain('2');

    fireEvent.click(screen.getByTestId('batch-agent-btn'));
    await screen.findByTestId('agent-drawer');
    await waitFor(() => {
      const text = screen.getByTestId('agent-drawer').textContent ?? '';
      expect(text).toContain('@JP-Tokyo-01');
      expect(text).toContain('@SG-BGP-02');
    });
  });

  it('opens AddHostModal directly onto manual form without regex tab, saves host immediately to Vault, and renders core Host Overview', async () => {
    const createSpy = vi.spyOn(HostsApi, 'create');
    render(<App />);

    fireEvent.click(await screen.findByTestId('add-host-btn'));
    const modal = await screen.findByTestId('add-host-modal');

    // Fake regex Smart Extract tab is removed; Agent Smart Import banner & instant CTA are present
    expect(screen.queryByTestId('add-host-tab-parse')).not.toBeInTheDocument();
    expect(screen.queryByTestId('add-host-tab-manual')).not.toBeInTheDocument();
    expect(screen.getByTestId('add-host-agent-import-btn')).toBeInTheDocument();
    expect(screen.getByTestId('add-host-submit-btn').textContent).toMatch(/加密保存主机|Save Host/);
    expect(screen.getByTestId('add-host-async-probe-caption').textContent).toMatch(/后台自动检测|automatically in background/);

    const secretPw = 'P@ss!Secret#2026_RAW';
    fireEvent.change(screen.getByTestId('add-host-name-input'), { target: { value: 'Tokyo-New-KVM' } });
    fireEvent.change(screen.getByTestId('add-host-ip-input'), { target: { value: '198.51.100.77' } });
    fireEvent.change(screen.getByTestId('add-host-port-input'), { target: { value: '22022' } });
    fireEvent.change(screen.getByTestId('add-host-user-input'), { target: { value: 'root' } });
    fireEvent.change(screen.getByTestId('add-host-secret-input'), { target: { value: secretPw } });
    fireEvent.change(screen.getByTestId('add-host-expire-input'), { target: { value: '2026-12-10' } });

    // Strict ASCII-only inside .mono elements
    for (const el of modal.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }

    fireEvent.click(screen.getByTestId('add-host-submit-btn'));
    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledTimes(1);
      expect(screen.queryByTestId('add-host-modal')).not.toBeInTheDocument();
    });
    expect(createSpy.mock.calls[0][0]).toMatchObject({
      name: 'Tokyo-New-KVM',
      host: '198.51.100.77',
      port: 22022,
      username: 'root',
      secret: secretPw,
      expireDate: '2026-12-10',
    });
    expect(document.body.textContent).not.toContain(secretPw);

    // Core Host Overview renders KPIs, HostFacts, and unlock matrix without removed refund export card
    const overview = await screen.findByTestId('host-overview-tab');
    expect(overview.textContent).toContain('Scamalytics');
    expect(overview.textContent).toContain('ChatGPT');
    expect(screen.queryByTestId('refund-evidence-card')).not.toBeInTheDocument();
  });

  it('keeps SSH PTY alive across host switches, exposes live session in expanded NavRail, and enforces SFTP .bak & readonly guard', { timeout: 15000 }, async () => {
    render(<App />);

    // Open SSH tab on jp-tokyo-01 -> must NOT auto-connect; shows Ready-to-Connect panel first
    fireEvent.click(await screen.findByTestId('vps-item-jp-tokyo-01'));
    fireEvent.click(screen.getByTestId('host-tab-ssh'));
    await screen.findByTestId('ssh-idle-connect-panel');
    expect(screen.queryByTestId('ssh-xterm-jp-tokyo-01')).not.toBeInTheDocument();
    expect(screen.queryByTestId('vps-pty-badge-jp-tokyo-01')).not.toBeInTheDocument();

    // Explicit click on Connect SSH starts PTY session
    fireEvent.click(screen.getByTestId('ssh-connect-btn'));
    await screen.findByTestId('ssh-xterm-jp-tokyo-01');

    // Wait for PTY badge >_ and live session in expanded NavRail
    await screen.findByTestId('vps-pty-badge-jp-tokyo-01');

    // Switch to sg-bgp-02 -> jp-tokyo-01 retains >_ badge, while sg-bgp-02 stays idle (no auto-connect)
    fireEvent.click(screen.getByTestId('vps-item-sg-bgp-02'));
    expect(screen.getByTestId('vps-pty-badge-jp-tokyo-01')).toBeInTheDocument();
    await screen.findByTestId('ssh-idle-connect-panel');
    expect(screen.queryByTestId('ssh-xterm-sg-bgp-02')).not.toBeInTheDocument();

    // Expand NavRail -> active session button appears for JP-Tokyo-01
    const toggleRailBtn = screen.getByTestId('titlebar-rail-toggle');
    fireEvent.click(toggleRailBtn);
    await screen.findByTestId('rail-session-jp-tokyo-01');

    // Connect sg-bgp-02 explicitly, then send SSH diagnostic to Agent
    fireEvent.click(screen.getByTestId('ssh-connect-btn'));
    await screen.findByTestId('ssh-xterm-sg-bgp-02');
    fireEvent.click(screen.getByTestId('ssh-send-agent-btn'));
    await screen.findByTestId('agent-drawer');
    await waitFor(() => {
      expect(screen.getByTestId('agent-drawer').textContent).toContain('@SG-BGP-02');
    });

    // Switch to SFTP tab (starts safely at /), jump to /etc/sing-box bookmark, open config.json
    fireEvent.click(screen.getByTestId('host-tab-sftp'));
    fireEvent.click(await screen.findByTestId('sftp-bookmark-singbox'));
    const cfgBtn = await screen.findByRole('button', { name: 'config.json' });
    fireEvent.click(cfgBtn);

    const editor = (await screen.findByTestId('sftp-editor-textarea')) as HTMLTextAreaElement;
    fireEvent.change(editor, { target: { value: editor.value.replace('"info"', '"debug"') } });

    fireEvent.click(screen.getByTestId('sftp-save-btn'));
    await screen.findByTestId('sftp-bak-dialog');
    fireEvent.click(screen.getByTestId('sftp-bak-cancel-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('sftp-bak-dialog')).not.toBeInTheDocument();
    });
    expect(screen.getByTestId('sftp-dirty-badge')).toBeInTheDocument();

    // Now confirm .bak save
    fireEvent.click(screen.getByTestId('sftp-save-btn'));
    await screen.findByTestId('sftp-bak-dialog');
    fireEvent.click(screen.getByTestId('sftp-bak-confirm-btn'));
    const statusAlert = await screen.findByTestId('sftp-status-alert');
    expect(statusAlert.textContent).toContain('config.json.bak');

    // Attach file to Agent
    fireEvent.click(screen.getByTestId('sftp-attach-agent-btn'));
    await screen.findByTestId('agent-drawer');
    await waitFor(() => {
      expect(screen.getByTestId('agent-drawer').textContent).toContain('/etc/sing-box/config.json');
    });

    // Navigate to /readonly and verify permission error on locked.conf save
    const pathInput = screen.getByTestId('sftp-path-input');
    fireEvent.change(pathInput, { target: { value: '/readonly' } });
    fireEvent.keyDown(pathInput, { key: 'Enter' });
    fireEvent.click(await screen.findByRole('button', { name: 'locked.conf' }));
    const roEditor = (await screen.findByTestId('sftp-editor-textarea')) as HTMLTextAreaElement;
    fireEvent.change(roEditor, { target: { value: 'hacked' } });
    fireEvent.click(screen.getByTestId('sftp-save-btn'));
    fireEvent.click(await screen.findByTestId('sftp-bak-confirm-btn'));
    await screen.findByTestId('sftp-error-alert');

    // Switch back to Overview and confirm core overview renders cleanly without refund export UI
    fireEvent.click(screen.getByTestId('host-tab-overview'));
    await screen.findByTestId('host-overview-tab');
    expect(screen.queryByTestId('refund-evidence-card')).not.toBeInTheDocument();
    expect(screen.queryByTestId('zero-write-status-badge')).not.toBeInTheDocument();

    // Check Flows & Logs tab
    fireEvent.click(screen.getByTestId('host-tab-logs'));
    await screen.findByTestId('host-logs-tab');
  });

  it('opens and closes AddHostModal cleanly via Escape without leaving listbox or inert overlays', async () => {
    render(<App />);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    fireEvent.click(await screen.findByTestId('add-host-btn'));
    const modal = await screen.findByTestId('add-host-modal');
    expect(modal).toHaveAttribute('role', 'dialog');

    const roleSelect = await screen.findByTestId('add-host-role-select');
    fireEvent.click(roleSelect);
    const relayOption = await screen.findByRole('option', { name: /relay|中转/i });
    fireEvent.pointerDown(relayOption);
    fireEvent.mouseDown(relayOption);
    fireEvent.pointerUp(relayOption);
    fireEvent.mouseUp(relayOption);
    fireEvent.click(relayOption);

    await waitFor(() => {
      expect(screen.queryByRole('listbox')).not.toBeInTheDocument();
    });

    fireEvent.keyDown(modal, { key: 'Escape' });
    await waitFor(() => {
      expect(screen.queryByTestId('add-host-modal')).not.toBeInTheDocument();
    });
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(0);
    expect(document.querySelectorAll('[role="listbox"]')).toHaveLength(0);
    expect(document.querySelectorAll('[data-base-ui-inert]')).toHaveLength(0);
  });

  it('hands off AddHostModal Smart Import directly to Agent Drawer with prefilled composer prompt', async () => {
    render(<App />);

    fireEvent.click(await screen.findByTestId('add-host-btn'));
    await screen.findByTestId('add-host-modal');

    fireEvent.click(screen.getByTestId('add-host-agent-import-btn'));

    await waitFor(() => {
      expect(screen.queryByTestId('add-host-modal')).not.toBeInTheDocument();
    });
    await screen.findByTestId('agent-drawer');
    const textarea = (await screen.findByTestId('agent-composer-textarea')) as HTMLTextAreaElement;
    expect(textarea.value).toMatch(/智能解析|parse the following host/i);
  });

  it('edits existing VPS host metadata and rotates SSH password from Host Header and Host Tree entry points', async () => {
    const updateSpy = vi.spyOn(HostsApi, 'update');
    render(<App />);

    await screen.findByTestId('vps-item-jp-tokyo-01');

    // 1. Entry point A: Host Workspace Header "Edit" button
    fireEvent.click(screen.getByTestId('host-edit-btn'));
    const editModal = await screen.findByTestId('edit-host-modal');
    expect((screen.getByTestId('edit-host-name-input') as HTMLInputElement).value).toBe('JP-Tokyo-01');
    expect(screen.getByTestId('edit-host-current-cred-badge').textContent).toContain('vault://ssh/');
    expect(screen.getByTestId('edit-host-cred-mode').textContent).toMatch(/保持当前凭据不变|Keep current/);

    // Verify strict ASCII inside .mono
    for (const el of editModal.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }

    // Update name, notes, and rotate SSH password
    fireEvent.change(screen.getByTestId('edit-host-name-input'), {
      target: { value: 'JP-Tokyo-Primary' },
    });
    fireEvent.change(screen.getByTestId('edit-host-notes-input'), {
      target: { value: 'Rotated password via EditHostModal' },
    });
    fireEvent.click(screen.getByTestId('edit-host-cred-mode'));
    const rotatePwOpt = await screen.findByRole('option', { name: /修改 SSH 密码|Change SSH Password/i });
    fireEvent.pointerDown(rotatePwOpt);
    fireEvent.mouseDown(rotatePwOpt);
    fireEvent.pointerUp(rotatePwOpt);
    fireEvent.mouseUp(rotatePwOpt);
    fireEvent.click(rotatePwOpt);

    const rotatedSecret = 'Rotated#Secret!2026';
    const secretInput = await screen.findByTestId('edit-host-secret-input');
    fireEvent.change(secretInput, { target: { value: rotatedSecret } });
    fireEvent.click(screen.getByTestId('edit-host-save-btn'));

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledTimes(1);
      expect(screen.queryByTestId('edit-host-modal')).not.toBeInTheDocument();
    });
    expect(updateSpy.mock.calls[0][0]).toMatchObject({
      id: 'jp-tokyo-01',
      name: 'JP-Tokyo-Primary',
      credMode: 'ssh_password',
      secret: rotatedSecret,
      notes: 'Rotated password via EditHostModal',
    });
    expect(document.body.textContent).not.toContain(rotatedSecret);

    // 2. Entry point B: Host Tree Sidebar quick Edit icon button
    fireEvent.click(screen.getByTestId('host-tree-edit-sg-bgp-02'));
    await screen.findByTestId('edit-host-modal');
    expect((screen.getByTestId('edit-host-name-input') as HTMLInputElement).value).toBe('SG-BGP-02');
    fireEvent.click(screen.getByTestId('edit-host-cancel-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('edit-host-modal')).not.toBeInTheDocument();
    });

    // 3. Entry point C: Host Tree Sidebar right-click context menu
    fireEvent.contextMenu(screen.getByTestId('vps-item-us-lax-03'));
    const ctxEdit = await screen.findByTestId('host-tree-ctx-edit-us-lax-03');
    fireEvent.click(ctxEdit);
    await screen.findByTestId('edit-host-modal');
    expect((screen.getByTestId('edit-host-name-input') as HTMLInputElement).value).toBe('US-LAX-03');
  });

  it('renders 1-click Trust New Fingerprint & Retry in HostOverviewTab on host key mismatch and re-triggers probe', async () => {
    const mismatchMsg =
      'ssh host key fingerprint mismatch: expected SHA256:OldKey123, got SHA256:NewKey456';
    const baseHost: HostRecord = {
      id: 'hk-overview-01',
      name: 'HK-Overview-01',
      host: '203.0.113.88',
      port: 22,
      username: 'root',
      credRef: 'vault://ssh/hk01',
      hostKeyFp: 'SHA256:OldKey123',
      tagsJson: '[]',
      role: 'direct',
      provider: 'Vultr',
      region: 'Tokyo',
      expireDate: '',
      monthlyBwGb: 1000,
      usedBwGb: 0,
      status: 'error',
      lastRttMs: 28,
      factsJson: '{}',
      probeJson: JSON.stringify({
        hostId: 'hk-overview-01',
        stale: true,
        error: mismatchMsg,
        probedAt: '2026-12-09T06:00:00Z',
      }),
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      notes: '',
      createdAt: '2026-12-09T00:00:00Z',
      updatedAt: '2026-12-09T00:00:00Z',
    };

    const clearedHost: HostRecord = { ...baseHost, hostKeyFp: '' };
    const resetSpy = vi.spyOn(HostsApi, 'resetHostKey').mockResolvedValue(clearedHost);
    const onProbe = vi.fn();
    const onHostUpdated = vi.fn();

    const { rerender } = render(
      <HostOverviewTab
        host={baseHost}
        locale="zh-CN"
        probing={false}
        onProbe={onProbe}
        onManageVault={vi.fn()}
        onHostUpdated={onHostUpdated}
      />,
    );

    const staleAlert = screen.getByTestId('host-probe-stale-alert');
    expect(staleAlert.textContent).toContain('host key fingerprint mismatch');
    const trustBtn = screen.getByTestId('host-trust-new-key-btn');
    expect(trustBtn.textContent).toContain('信任新指纹并重试');

    fireEvent.click(trustBtn);
    await waitFor(() => {
      expect(resetSpy).toHaveBeenCalledWith('hk-overview-01');
      expect(onHostUpdated).toHaveBeenCalledWith(clearedHost);
      expect(onProbe).toHaveBeenCalledTimes(1);
    });

    // Non-mismatch stale error must not show the host-key re-trust button.
    rerender(
      <HostOverviewTab
        host={{
          ...baseHost,
          probeJson: JSON.stringify({
            hostId: 'hk-overview-01',
            stale: true,
            error: 'dial tcp: connection refused',
            probedAt: '2026-12-09T06:00:00Z',
          }),
        }}
        locale="en-US"
        probing={false}
        onProbe={onProbe}
        onManageVault={vi.fn()}
      />,
    );
    expect(screen.getByTestId('host-probe-stale-alert')).toBeInTheDocument();
    expect(screen.queryByTestId('host-trust-new-key-btn')).not.toBeInTheDocument();
  });

  it('displays existing hostKeyFp in EditHostModal and sends resetHostKey=true when toggled', async () => {
    const sampleHost: HostRecord = {
      id: 'hk-edit-01',
      name: 'HK-Edit-01',
      host: '203.0.113.99',
      port: 22,
      username: 'root',
      credRef: 'vault://ssh/hkedit',
      hostKeyFp: 'SHA256:ExistingFp987654321',
      tagsJson: '[]',
      role: 'direct',
      provider: '',
      region: '',
      expireDate: '',
      monthlyBwGb: 1000,
      usedBwGb: 0,
      status: 'online',
      lastRttMs: 20,
      factsJson: '{}',
      probeJson: '{}',
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      notes: '',
      createdAt: '2026-12-09T00:00:00Z',
      updatedAt: '2026-12-09T00:00:00Z',
    };
    const updateSpy = vi
      .spyOn(HostsApi, 'update')
      .mockResolvedValue({ ...sampleHost, hostKeyFp: '' });
    const onClose = vi.fn();
    const onHostUpdated = vi.fn();

    render(
      <EditHostModal
        host={sampleHost}
        locale="zh-CN"
        credentials={[]}
        onClose={onClose}
        onHostUpdated={onHostUpdated}
      />,
    );

    const fpEl = await screen.findByTestId('edit-host-hostkey-fp');
    expect(fpEl.textContent).toBe('SHA256:ExistingFp987654321');
    expect(hasCjk(fpEl.textContent || '')).toBe(false);

    const resetBtn = screen.getByTestId('edit-host-reset-key-btn');
    expect(resetBtn).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(resetBtn);
    expect(resetBtn).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('edit-host-reset-key-hint')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('edit-host-save-btn'));
    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledTimes(1);
    });
    expect(updateSpy.mock.calls[0][0]).toMatchObject({
      id: 'hk-edit-01',
      host: '203.0.113.99',
      port: 22,
      resetHostKey: true,
    });
  });

  it('offers 1-click Trust New Fingerprint & Retry on host key mismatch in SshTerminalTab and SftpFilesTab', async () => {
    const mismatchMsg =
      'ssh host key fingerprint mismatch: expected SHA256:OldFp, got SHA256:NewFp';
    const sampleHost: HostRecord = {
      id: 'hk-tabs-01',
      name: 'HK-Tabs-01',
      host: '203.0.113.55',
      port: 22,
      username: 'root',
      credRef: 'vault://ssh/hktabs',
      hostKeyFp: 'SHA256:OldFp',
      tagsJson: '[]',
      role: 'direct',
      provider: '',
      region: '',
      expireDate: '',
      monthlyBwGb: 500,
      usedBwGb: 0,
      status: 'error',
      lastRttMs: 30,
      factsJson: '{}',
      probeJson: '{}',
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      notes: '',
      createdAt: '2026-12-09T00:00:00Z',
      updatedAt: '2026-12-09T00:00:00Z',
    };

    resetHostTerminal(sampleHost.id);
    const resetSpy = vi
      .spyOn(HostsApi, 'resetHostKey')
      .mockResolvedValue({ ...sampleHost, hostKeyFp: '' });

    // SFTP mismatch -> click Trust New Fingerprint & Retry -> resets key and reloads dir.
    const listDirSpy = vi
      .spyOn(SftpApi, 'listDir')
      .mockRejectedValueOnce(new Error(mismatchMsg))
      .mockResolvedValueOnce([
        {
          name: 'etc',
          path: '/etc',
          isDir: true,
          size: 4096,
          mode: 'drwxr-xr-x',
          modTime: '2026-12-09T00:00:00Z',
        },
      ]);
    const onHostMutated = vi.fn();

    const { unmount } = render(
      <SftpFilesTab
        host={sampleHost}
        locale="en-US"
        onHostMutated={onHostMutated}
        onAttachToAgent={vi.fn()}
      />,
    );

    const sftpTrustBtn = await screen.findByTestId('sftp-trust-new-key-btn');
    expect(sftpTrustBtn.textContent).toContain('Trust New Fingerprint & Retry');
    fireEvent.click(sftpTrustBtn);
    await waitFor(() => {
      expect(resetSpy).toHaveBeenCalledWith(sampleHost.id);
      expect(listDirSpy).toHaveBeenCalledTimes(2);
      expect(screen.queryByTestId('sftp-error-alert')).not.toBeInTheDocument();
    });
    unmount();

    // SSH mismatch -> click Trust New Fingerprint & Retry -> resets key and reconnects PTY.
    const openPtySpy = vi
      .spyOn(SshApi, 'openOrAttach')
      .mockRejectedValueOnce(new Error(mismatchMsg))
      .mockResolvedValueOnce({
        sessionId: 'pty_recovered_01',
        hostId: sampleHost.id,
        hostName: sampleHost.name,
        state: 'connected',
        reused: false,
        scrollback: 'root@hk-tabs-01:~# ',
        seq: 1,
        cols: 100,
        rows: 30,
      });

    render(
      <SshTerminalTab
        host={sampleHost}
        locale="zh-CN"
        mode="dark"
        fontSize={12}
        scrollback={5000}
        onSessionStateChanged={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByTestId('ssh-connect-btn'));
    const sshTrustBtn = await screen.findByTestId('ssh-trust-new-key-btn');
    expect(sshTrustBtn.textContent).toContain('信任新指纹并重试');
    fireEvent.click(sshTrustBtn);
    await waitFor(() => {
      expect(resetSpy).toHaveBeenCalledTimes(2);
      expect(openPtySpy).toHaveBeenCalledTimes(2);
      expect(screen.getByTestId('ssh-pty-state-badge')).toHaveAttribute(
        'data-pty-state',
        'connected',
      );
    });
    resetHostTerminal(sampleHost.id);
  });
});
