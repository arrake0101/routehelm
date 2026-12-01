import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App, prefetchLazyWorkspaces } from '@/App';
import * as bridge from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { resetStandaloneSubscriptionState } from '@/lib/subscription-standalone';
import { SubscriptionWorkbench } from '@/features/subscription/SubscriptionWorkbench';
import {
  SftpFilesTab,
  detectSftpEditorLang,
  octalToPermBits,
  parseModeToOctal,
  permBitsToOctal,
  validateRemoteConfigSyntax,
} from '../SftpFilesTab';
import {
  disconnectHostTerminal,
  getBroadcastHostGroup,
  resetHostTerminal,
  setBroadcastHostGroup,
} from '../sshSessionPool';
import { SshTerminalTab } from '../SshTerminalTab';

const MOCK_HOSTS: bridge.HostRecord[] = [
  {
    id: 'jp-tokyo-01',
    name: 'Tokyo Edge 01',
    host: '203.0.113.42',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/jp-tokyo-01',
    hostKeyFp: '',
    tagsJson: '["direct"]',
    role: 'direct',
    provider: 'mock',
    region: 'JP',
    expireDate: '2027-06-30',
    monthlyBwGb: 1000,
    usedBwGb: 180,
    status: 'online',
    lastRttMs: 38,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-01T00:00:00Z',
  },
  {
    id: 'sg-bgp-02',
    name: 'Singapore Relay 02',
    host: '198.51.100.22',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/sg-bgp-02',
    hostKeyFp: '',
    tagsJson: '["relay"]',
    role: 'relay',
    provider: 'mock',
    region: 'SG',
    expireDate: '2027-06-30',
    monthlyBwGb: 2000,
    usedBwGb: 260,
    status: 'online',
    lastRttMs: 62,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-01T00:00:00Z',
  },
];

function selectBaseUiOption(trigger: HTMLElement, labelMatcher: RegExp | string): Promise<void> {
  fireEvent.pointerDown(trigger);
  fireEvent.mouseDown(trigger);
  fireEvent.pointerUp(trigger);
  fireEvent.mouseUp(trigger);
  fireEvent.click(trigger);
  return waitFor(() => {
    const options = screen.getAllByRole('option');
    const target = options.find((el) => {
      const text = el.textContent ?? '';
      return typeof labelMatcher === 'string' ? text.includes(labelMatcher) : labelMatcher.test(text);
    });
    expect(target, `Option matching ${String(labelMatcher)} not found`).toBeDefined();
    fireEvent.pointerDown(target!);
    fireEvent.mouseDown(target!);
    fireEvent.pointerUp(target!);
    fireEvent.mouseUp(target!);
    fireEvent.click(target!);
  });
}

function assertNoCjkInMono(root: ParentNode): void {
  for (const el of Array.from(root.querySelectorAll('.mono, code, pre, kbd'))) {
    expect(hasCjk(el.textContent ?? ''), `CJK leaked into mono element: ${el.textContent}`).toBe(
      false,
    );
  }
}

describe('Wave 22 Ops Polish, Clash/Mihomo & Route Tester, SSH Split/Broadcast, SFTP Drop/Chmod/Shiki/Validation & Lazy Routes', () => {
  const prevGetAnimations = Element.prototype.getAnimations;

  beforeEach(() => {
    if (typeof Element.prototype.getAnimations !== 'function') {
      Element.prototype.getAnimations = () => [];
    }
    resetStandaloneSubscriptionState();
    resetHostTerminal('jp-tokyo-01');
    resetHostTerminal('sg-bgp-02');
  });

  afterEach(() => {
    vi.restoreAllMocks();
    resetHostTerminal('jp-tokyo-01');
    resetHostTerminal('sg-bgp-02');
    Element.prototype.getAnimations = prevGetAnimations;
  });

  it('SFTP helpers: validates .json/.jsonc/.yaml/.yml syntax accurately and round-trips octal/rwx permissions', () => {
    expect(detectSftpEditorLang('/etc/sing-box/config.json')).toBe('json');
    expect(detectSftpEditorLang('/etc/mihomo/config.yaml')).toBe('yaml');
    expect(detectSftpEditorLang('/etc/caddy/Caddyfile')).toBe('nginx');
    expect(detectSftpEditorLang('/root/install.sh')).toBe('shellscript');

    expect(validateRemoteConfigSyntax('/etc/a.json', '{"ok": true}').valid).toBe(true);
    expect(validateRemoteConfigSyntax('/etc/a.json', '{"broken": }').valid).toBe(false);
    expect(
      validateRemoteConfigSyntax(
        '/etc/a.jsonc',
        '// comment\n{\n  /* block */\n  "port": 10443,\n}',
      ).valid,
    ).toBe(true);
    expect(
      validateRemoteConfigSyntax('/etc/a.yaml', 'mixed-port: 7890\nrules:\n  - MATCH,Proxy\n')
        .valid,
    ).toBe(true);
    const badYamlTab = validateRemoteConfigSyntax('/etc/a.yaml', 'port: 7890\n\tbad: true');
    expect(badYamlTab.valid).toBe(false);
    expect(badYamlTab.line).toBe(2);
    const badYamlQuote = validateRemoteConfigSyntax('/etc/a.yaml', 'name: "unclosed');
    expect(badYamlQuote.valid).toBe(false);
    expect(badYamlQuote.line).toBe(1);

    expect(parseModeToOctal('-rwxr-xr-x')).toBe('0755');
    expect(parseModeToOctal('600')).toBe('0600');
    const bits = octalToPermBits('0750')!;
    expect(bits.owner).toEqual({ r: true, w: true, x: true });
    expect(bits.group).toEqual({ r: true, w: false, x: true });
    expect(bits.other).toEqual({ r: false, w: false, x: false });
    expect(permBitsToOctal(bits)).toBe('0750');
    expect(octalToPermBits('4755')).toBeNull();
  });

  it('SftpFilesTab: supports drag-drop upload, live sftp:progress bar, bi-directional chmod modal, line gutter, Shiki preview (0 dangerouslySetInnerHTML), and pre-save syntax block', async () => {
    const subscribers: Array<(ev: string, data: unknown) => void> = [];
    vi.spyOn(bridge.LogsApi, 'subscribe').mockImplementation((cb) => {
      subscribers.push(cb);
      return () => {
        const idx = subscribers.indexOf(cb);
        if (idx >= 0) subscribers.splice(idx, 1);
      };
    });

    const entries: bridge.RemoteFileEntry[] = [
      {
        name: 'config.json',
        path: '/etc/sing-box/config.json',
        isDir: false,
        size: 128,
        mode: '0644',
        modTime: '2026-12-01T08:00:00Z',
      },
    ];
    vi.spyOn(bridge.SftpApi, 'listDir').mockResolvedValue(entries);
    vi.spyOn(bridge.SftpApi, 'readTextPreview').mockResolvedValue({
      path: '/etc/sing-box/config.json',
      content: '{\n  "log": { "level": "info" },\n  "note": "中文配置注释"\n}',
      size: 64,
      isBinary: false,
      tooLarge: false,
    });
    const saveSpy = vi.spyOn(bridge.SftpApi, 'saveTextFile').mockResolvedValue({
      path: '/etc/sing-box/config.json',
      backupPath: '/etc/sing-box/config.json.bak',
      bytes: 64,
    });
    const uploadSpy = vi.spyOn(bridge.SftpApi, 'uploadFile').mockResolvedValue(undefined);
    const chmodSpy = vi.spyOn(bridge.SftpApi, 'chmod').mockResolvedValue({
      ...entries[0],
      mode: '0600',
    });

    const { container, baseElement } = render(
      <div style={{ width: 1120, height: 740, display: 'flex' }}>
        <SftpFilesTab
          host={MOCK_HOSTS[0]}
          locale="zh-CN"
          onHostMutated={vi.fn()}
          onAttachToAgent={vi.fn()}
        />
      </div>,
    );

    expect(await screen.findByText('config.json')).toBeInTheDocument();

    // 1. Desktop drag-and-drop upload onto dropzone
    const dropzone = screen.getByTestId('sftp-dropzone');
    fireEvent.dragEnter(dropzone, { dataTransfer: { files: [] } });
    expect(screen.getByTestId('sftp-drop-overlay')).toBeInTheDocument();
    const droppedFile = new File(['hello'], 'deploy.sh', { type: 'text/plain' });
    fireEvent.drop(dropzone, { dataTransfer: { files: [droppedFile] } });
    await waitFor(() => {
      expect(uploadSpy).toHaveBeenCalledWith('jp-tokyo-01', '/deploy.sh', droppedFile);
    });
    expect(screen.queryByTestId('sftp-drop-overlay')).toBeNull();

    // 2. Real-time sftp:progress bar renders strict-ASCII progress metrics
    act(() => {
      for (const cb of subscribers) {
        cb('sftp:progress', {
          transferId: 'tx-1',
          hostId: 'jp-tokyo-01',
          direction: 'upload',
          remotePath: '/deploy.sh',
          fileName: 'deploy.sh',
          bytesSent: 65536,
          totalBytes: 102400,
          percent: 64,
          done: false,
        } satisfies bridge.SftpProgressEvent);
      }
    });
    const progressBar = await screen.findByTestId('sftp-transfer-progress');
    expect(progressBar.textContent).toContain('deploy.sh');
    expect(progressBar.textContent).toContain('64%');

    // 3. Chmod modal bi-directional octal <-> checkbox sync + invalid SUID rejection + SftpApi.chmod
    fireEvent.click(screen.getByTestId('sftp-actions-config.json'));
    const chmodMenuItem = await screen.findByTestId('sftp-chmod-action-config.json');
    fireEvent.click(chmodMenuItem);
    expect(await screen.findByTestId('sftp-chmod-dialog')).toBeInTheDocument();

    const octalInput = screen.getByTestId('sftp-chmod-octal-input') as HTMLInputElement;
    expect(octalInput.value).toBe('0644');

    fireEvent.click(screen.getByTestId('sftp-chmod-preset-0755'));
    expect(octalInput.value).toBe('0755');
    expect(screen.getByTestId('sftp-chmod-owner-x')).toHaveAttribute('aria-checked', 'true');

    // Uncheck group-r, group-x, other-r, other-x -> 0700
    fireEvent.click(screen.getByTestId('sftp-chmod-group-r'));
    fireEvent.click(screen.getByTestId('sftp-chmod-group-x'));
    fireEvent.click(screen.getByTestId('sftp-chmod-other-r'));
    fireEvent.click(screen.getByTestId('sftp-chmod-other-x'));
    expect(octalInput.value).toBe('0700');

    // Invalid SUID octal 4755 disables Apply and displays hint
    fireEvent.change(octalInput, { target: { value: '4755' } });
    expect(screen.getByTestId('sftp-chmod-invalid-hint')).toBeInTheDocument();
    expect(screen.getByTestId('sftp-chmod-apply-btn')).toBeDisabled();

    // Preset 0600 -> Apply calls SftpApi.chmod and updates table row mode
    fireEvent.click(screen.getByTestId('sftp-chmod-preset-0600'));
    fireEvent.click(screen.getByTestId('sftp-chmod-apply-btn'));
    await waitFor(() => {
      expect(chmodSpy).toHaveBeenCalledWith('jp-tokyo-01', '/etc/sing-box/config.json', '0600');
      expect(screen.queryByTestId('sftp-chmod-dialog')).toBeNull();
    });
    expect(screen.getByTestId('sftp-mode-config.json').textContent).toBe('0600');

    // 4. Remote editor line gutter, pure-JS Shiki preview (CJK-safe), and pre-save syntax validation blocking invalid JSON
    fireEvent.click(screen.getByText('config.json'));
    await screen.findByTestId('sftp-editor-textarea');
    expect(screen.getByTestId('sftp-editor-gutter').textContent).toContain('1234');
    expect(screen.getByTestId('sftp-syntax-valid-badge')).toBeInTheDocument();

    // Switch to Shiki Highlight Preview -> renders lines cleanly without CJK inside .mono
    fireEvent.click(screen.getByTestId('sftp-editor-mode-preview'));
    const previewPane = await screen.findByTestId('sftp-editor-preview');
    expect(previewPane.textContent).toContain('"level"');
    expect(previewPane.textContent).toContain('中文配置注释');
    assertNoCjkInMono(previewPane);

    // Switch back to Edit, break JSON -> blocks saving broken remote config!
    fireEvent.click(screen.getByTestId('sftp-editor-mode-edit'));
    fireEvent.change(screen.getByTestId('sftp-editor-textarea'), {
      target: { value: '{ "broken": ' },
    });
    expect(await screen.findByTestId('sftp-editor-syntax-error')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('sftp-save-btn'));
    expect(screen.queryByTestId('sftp-bak-dialog')).toBeNull();
    expect(saveSpy).not.toHaveBeenCalled();

    assertNoCjkInMono(container);
    assertNoCjkInMono(baseElement);
  });

  it('App.tsx Lazy Routes, Idle Prefetch, General Close-to-Tray & AntiKillGuardModal Minimize-to-Tray', async () => {
    const subscribers: Array<(ev: string, data: unknown) => void> = [];
    vi.spyOn(bridge.LogsApi, 'subscribe').mockImplementation((cb) => {
      subscribers.push(cb);
      return () => {
        const idx = subscribers.indexOf(cb);
        if (idx >= 0) subscribers.splice(idx, 1);
      };
    });
    vi.spyOn(bridge.HostsApi, 'list').mockResolvedValue(MOCK_HOSTS);
    const minTraySpy = vi.spyOn(bridge.ShellApi, 'minimizeToTray').mockResolvedValue(undefined);

    render(<App initialRoute="hosts" />);
    expect(await screen.findByTestId('host-workbench')).toBeInTheDocument();

    // Verify lazy routes load smoothly via React.lazy + Suspense
    fireEvent.click(screen.getByTestId('nav-subscriptions'));
    expect(
      await screen.findByTestId('subscription-workbench', undefined, { timeout: 5000 }),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('rail-workflows'));
    expect(
      await screen.findByTestId('workflow-workspace', undefined, { timeout: 5000 }),
    ).toBeInTheDocument();

    // Open Settings -> General tab -> Close-to-Tray switch is rendered
    act(() => {
      for (const cb of subscribers) {
        cb('agent:ui_nav', { route: 'settings', tab: 'general' });
      }
    });
    expect(
      await screen.findByTestId('ui-close-to-tray-switch', undefined, { timeout: 5000 }),
    ).toBeInTheDocument();

    // Quit guard modal exposes Minimize-to-Tray button calling ShellApi.minimizeToTray()
    act(() => {
      for (const cb of subscribers) {
        cb('shell:quit_blocked', {
          allowed: false,
          activeSshCount: 1,
          activeRunCount: 0,
          activeAgentCount: 0,
          message: '1 active SSH session',
        });
      }
    });
    expect(await screen.findByTestId('anti-kill-guard-modal')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('guard-minimize-tray-btn'));
    await waitFor(() => {
      expect(minTraySpy).toHaveBeenCalledTimes(1);
      expect(screen.queryByTestId('anti-kill-guard-modal')).toBeNull();
    });

    // Explicit prefetch helper resolves cleanly without throwing
    expect(() => prefetchLazyWorkspaces()).not.toThrow();
  });

  it('Wave 22 Cross-Track Smoke: RoutingTab SimulateRoute tester, PublishTab Clash/Mihomo YAML + clash:// copy, and SshTerminalTab Split View + Broadcast banner', async () => {
    // 1. RoutingTab Interactive Route Match Tester
    const subView = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench locale="zh-CN" hosts={MOCK_HOSTS} initialTab="routing" />
      </div>,
    );
    const targetInput = await screen.findByTestId('sub-routing-tester-target');
    fireEvent.change(targetInput, { target: { value: 'claude.ai' } });
    fireEvent.click(screen.getByTestId('sub-routing-tester-run-btn'));
    const testerResult = await screen.findByTestId('sub-routing-tester-result');
    expect(testerResult.textContent).toContain('L1');
    expect(testerResult.textContent).toContain('严选');
    assertNoCjkInMono(subView.container);
    subView.unmount();

    // 2. PublishTab Clash/Mihomo YAML compile preview & clash:// copy button
    const pubView = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench locale="zh-CN" hosts={MOCK_HOSTS} initialTab="publish" />
      </div>,
    );
    const fmtTrigger = await screen.findByTestId('sub-profile-format-select');
    await selectBaseUiOption(fmtTrigger, /Clash|Mihomo/i);
    fireEvent.click(screen.getByTestId('sub-profile-save-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('sub-copy-clash-btn')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByTestId('sub-preview-compile-btn'));
    const previewCard = await screen.findByTestId('sub-compile-redacted-preview');
    expect(previewCard.textContent).toContain('proxies:');
    expect(previewCard.textContent).toContain('proxy-groups:');
    assertNoCjkInMono(pubView.container);
    pubView.unmount();

    // 3. SshTerminalTab Snippets + Split View + Broadcast Input safety banner
    vi.spyOn(bridge.SshApi, 'openOrAttach').mockResolvedValue({
      sessionId: 'pty_w22_1',
      hostId: 'jp-tokyo-01',
      hostName: 'Tokyo Edge 01',
      state: 'connected',
      reused: false,
      scrollback: 'Welcome\n',
      seq: 1,
      cols: 100,
      rows: 30,
    });
    vi.spyOn(bridge.SshApi, 'sendInput').mockResolvedValue(undefined);
    const sshView = render(
      <div style={{ width: 1120, height: 700, display: 'flex' }}>
        <SshTerminalTab
          host={MOCK_HOSTS[0]}
          hosts={MOCK_HOSTS}
          locale="zh-CN"
          mode="dark"
          fontSize={12}
          scrollback={1000}
          onSessionStateChanged={vi.fn()}
          onOpenVaultSettings={vi.fn()}
          onAskAgent={vi.fn()}
        />
      </div>,
    );

    fireEvent.click(await screen.findByTestId('ssh-connect-btn'));
    expect(await screen.findByTestId('ssh-split-toggle-btn')).toBeInTheDocument();

    // Toggle Split View -> mounts right pane & Broadcast toggle -> displays warning banner
    fireEvent.click(screen.getByTestId('ssh-split-toggle-btn'));
    expect(await screen.findByTestId('ssh-split-pane')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('ssh-broadcast-toggle-btn'));
    expect(await screen.findByTestId('ssh-broadcast-banner')).toBeInTheDocument();
    assertNoCjkInMono(sshView.container);
    sshView.unmount();
  });

  it('Wave 22 Hardening Regressions: multi-line flow YAML + quoted #, disconnectHostTerminal clears broadcast, empty snippets respected', async () => {
    // 1. Multi-line flow YAML & quoted '#' comments MUST pass syntax validation; unclosed '{' still fails
    const multiLineFlowYaml = [
      'proxies:',
      '  - {',
      '      name: "edge | #1",',
      '      server: edge.example.com,',
      '      port: 443',
      '    }',
      'note: "value with # inside quotes"',
    ].join('\n');
    expect(validateRemoteConfigSyntax('/etc/mihomo/config.yaml', multiLineFlowYaml).valid).toBe(true);

    const unclosedFlowYaml = 'proxies:\n  - {\n      name: broken\n';
    const badRes = validateRemoteConfigSyntax('/etc/mihomo/config.yaml', unclosedFlowYaml);
    expect(badRes.valid).toBe(false);
    expect(badRes.line).toBe(2);

    // 2. disconnectHostTerminal removes the disconnected host from the broadcast group immediately
    setBroadcastHostGroup(['jp-tokyo-01', 'sg-bgp-02']);
    expect(getBroadcastHostGroup()).toEqual(['jp-tokyo-01', 'sg-bgp-02']);
    await disconnectHostTerminal('sg-bgp-02');
    expect(getBroadcastHostGroup()).toEqual([]);

    // 3. Explicit empty saved snippets ([]) MUST NOT resurrect default snippet buttons
    vi.spyOn(bridge.SshApi, 'openOrAttach').mockResolvedValue({
      sessionId: 'pty_empty_snip',
      hostId: 'jp-tokyo-01',
      hostName: 'Tokyo Edge 01',
      state: 'connected',
      reused: false,
      scrollback: 'ok\n',
      seq: 1,
      cols: 100,
      rows: 30,
    });
    render(
      <SshTerminalTab
        host={MOCK_HOSTS[0]}
        hosts={MOCK_HOSTS}
        snippets={[]}
        locale="zh-CN"
        mode="dark"
        fontSize={12}
        scrollback={1000}
        onSessionStateChanged={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );
    fireEvent.click(await screen.findByTestId('ssh-connect-btn'));
    expect(await screen.findByTestId('ssh-manage-snippets-btn')).toBeInTheDocument();
    expect(screen.queryByTestId('ssh-snippet-btn-snip-ports')).toBeNull();
  });
});
