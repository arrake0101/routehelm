import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { App } from '@/App';
import { hasCjk } from '@/lib/i18n';

describe('Wave 2 Host Workbench, Email Import, SSH PTY, SFTP & Refund Evidence', () => {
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

  it('extracts merchant email in AddHostModal, scrubs password, and generates ASCII EN refund evidence under zh-CN UI', async () => {
    render(<App />);

    fireEvent.click(await screen.findByTestId('add-host-btn'));
    await screen.findByTestId('add-host-modal');

    const secretPw = 'P@ss!Secret#2026_RAW';
    const mail = `Welcome!\nIP: 198.51.100.77\nSSH Port: 22022\nUsername: root\nPassword: ${secretPw}\nPlan: Tokyo-New-KVM | Bandwidth: 1000GB/mo\nTag: 直连`;
    fireEvent.change(screen.getByTestId('add-host-email-textarea'), {
      target: { value: mail },
    });
    fireEvent.click(screen.getByTestId('add-host-parse-btn'));

    await screen.findByTestId('add-host-preview-card');
    expect(document.body.textContent).not.toContain(secretPw);

    fireEvent.click(screen.getByTestId('add-host-submit-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('add-host-modal')).not.toBeInTheDocument();
    });
    expect(document.body.textContent).not.toContain(secretPw);

    // Overview tab shows pure ASCII English refund evidence even under zh-CN UI
    const refundPre = await screen.findByTestId('refund-evidence-pre');
    expect(refundPre.textContent).toContain('Disk Writes: 0 bytes');
    expect(hasCjk(refundPre.textContent ?? '')).toBe(false);
  });

  it('keeps SSH PTY alive across host switches, exposes live session in expanded NavRail, and enforces SFTP .bak & readonly guard', { timeout: 15000 }, async () => {
    render(<App />);

    // Open SSH terminal on jp-tokyo-01
    fireEvent.click(await screen.findByTestId('vps-item-jp-tokyo-01'));
    fireEvent.click(screen.getByTestId('host-tab-ssh'));
    await screen.findByTestId('ssh-xterm-jp-tokyo-01');

    // Wait for PTY badge >_ and live session in expanded NavRail
    await screen.findByTestId('vps-pty-badge-jp-tokyo-01');

    // Switch to sg-bgp-02 -> jp-tokyo-01 retains >_ badge!
    fireEvent.click(screen.getByTestId('vps-item-sg-bgp-02'));
    expect(screen.getByTestId('vps-pty-badge-jp-tokyo-01')).toBeInTheDocument();

    // Expand NavRail -> active session button appears for JP-Tokyo-01
    const toggleRailBtn = screen.getByRole('button', { name: /navigation rail/i });
    fireEvent.click(toggleRailBtn);
    await screen.findByTestId('rail-session-jp-tokyo-01');

    // Send SSH diagnostic to Agent
    fireEvent.click(screen.getByTestId('ssh-send-agent-btn'));
    await screen.findByTestId('agent-drawer');
    await waitFor(() => {
      expect(screen.getByTestId('agent-drawer').textContent).toContain('@SG-BGP-02');
    });

    // Switch to SFTP tab, open config.json, cancel .bak dialog, then confirm .bak save
    fireEvent.click(screen.getByTestId('host-tab-sftp'));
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

    // Switch to Overview -> zero-write badge must now reflect mutated!
    fireEvent.click(screen.getByTestId('host-tab-overview'));
    const zwBadge = await screen.findByTestId('zero-write-status-badge');
    expect(zwBadge.textContent).toMatch(/已写入|Mutated/);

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

    fireEvent.click(screen.getByTestId('add-host-tab-manual'));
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
});
