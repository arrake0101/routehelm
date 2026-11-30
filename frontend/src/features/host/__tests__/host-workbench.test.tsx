import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { HostsApi } from '@/lib/bridge';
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
});
