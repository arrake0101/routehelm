import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { AddHostModal } from '@/features/host/AddHostModal';
import { HostWorkbench } from '@/features/host/HostWorkbench';
import {
  attachHostTerminal,
  disconnectHostTerminal,
  getOrCreateEntry,
  handleSshDataFromWsOrEvent,
  resetHostTerminal,
} from '@/features/host/sshSessionPool';
import { AgentDrawerShell } from '@/features/shell/ShellPlaceholders';
import { HostsApi, SshApi, type HostRecord } from '@/lib/bridge';
import { defaultSettings } from '@/lib/settings-schema';

describe('Wave 2 Remediation Regression Tests', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    for (const id of ['ws-host-1', 'loop-host-1', 'auth-fail-host', 'disconnect-host-1']) {
      resetHostTerminal(id);
    }
  });

  it('appends WS PTY data via ws.onmessage when WebSocket is OPEN, ignores duplicate SSE, and deduplicates seq', async () => {
    const mockWs = {
      readyState: WebSocket.OPEN,
      onmessage: null as ((ev: MessageEvent) => void) | null,
      onclose: null as (() => void) | null,
      send: vi.fn(),
      close: vi.fn(),
    };
    const openOrAttachSpy = vi.spyOn(SshApi, 'openOrAttach').mockResolvedValue({
      sessionId: 'pty_ws_1',
      hostId: 'ws-host-1',
      hostName: 'WS-Host-1',
      state: 'connected',
      reused: true,
      scrollback: 'Welcome\n',
      seq: 1,
      cols: 100,
      rows: 30,
    });
    const openWsSpy = vi
      .spyOn(SshApi, 'openWebSocket')
      .mockReturnValue(mockWs as unknown as WebSocket);

    const mount = document.createElement('div');
    const unsub = await attachHostTerminal('ws-host-1', mount, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
    });

    expect(openOrAttachSpy).toHaveBeenCalledTimes(1);
    expect(openWsSpy).toHaveBeenCalledWith('pty_ws_1');
    const entry = getOrCreateEntry('ws-host-1');
    expect(entry.rawTail).toBe('Welcome\n');

    // Simulate WS ?scrollback=1 replay with same seq=1 -> must NOT duplicate
    mockWs.onmessage?.({
      data: JSON.stringify({
        type: 'data',
        sessionId: 'pty_ws_1',
        hostId: 'ws-host-1',
        data: 'Welcome\n',
        seq: 1,
      }),
    } as MessageEvent);
    expect(entry.rawTail).toBe('Welcome\n');

    // Simulate live WS frame seq=2 -> MUST append!
    mockWs.onmessage?.({
      data: JSON.stringify({
        type: 'data',
        sessionId: 'pty_ws_1',
        hostId: 'ws-host-1',
        data: 'ERROR[0194] TLS handshake timeout\n',
        seq: 2,
      }),
    } as MessageEvent);
    expect(entry.rawTail).toContain('ERROR[0194] TLS handshake timeout');

    // Simulate duplicate SSE chunk (fromWs=false) while WS is OPEN -> MUST ignore!
    handleSshDataFromWsOrEvent(
      {
        type: 'data',
        sessionId: 'pty_ws_1',
        hostId: 'ws-host-1',
        data: 'ERROR[0194] TLS handshake timeout\n',
        seq: 2,
      },
      false,
    );
    expect(entry.rawTail.match(/ERROR\[0194\]/g)?.length).toBe(1);

    // Also verify SshApi.openWebSocket appends ?scrollback=1 in http mode
    vi.restoreAllMocks();
    (window as unknown as { __ROUTEHELM_HTTP_API__?: string }).__ROUTEHELM_HTTP_API__ =
      'http://127.0.0.1:18490';
    const wsCtorSpy = vi.fn().mockImplementation(function (this: unknown, url: string) {
      return { url, close: vi.fn() };
    });
    const origWS = globalThis.WebSocket;
    globalThis.WebSocket = wsCtorSpy as unknown as typeof WebSocket;
    try {
      SshApi.openWebSocket('pty_abc');
      expect(wsCtorSpy).toHaveBeenCalledWith(
        'ws://127.0.0.1:18490/api/ws/ssh/pty_abc?scrollback=1',
      );
    } finally {
      globalThis.WebSocket = origWS;
      delete (window as unknown as { __ROUTEHELM_HTTP_API__?: string }).__ROUTEHELM_HTTP_API__;
    }

    unsub();
  });

  it('deduplicates ResizeObserver resize frames when terminal dimensions do not change', async () => {
    let roCallback: ResizeObserverCallback | undefined;
    const setRoCallback = (cb: ResizeObserverCallback) => {
      roCallback = cb;
    };
    const origRO = globalThis.ResizeObserver;
    globalThis.ResizeObserver = class {
      constructor(cb: ResizeObserverCallback) {
        setRoCallback(cb);
      }
      observe() {}
      disconnect() {}
      unobserve() {}
    } as unknown as typeof ResizeObserver;

    try {
      const mockWs = {
        readyState: WebSocket.OPEN,
        onmessage: null as ((ev: MessageEvent) => void) | null,
        onclose: null as (() => void) | null,
        send: vi.fn(),
        close: vi.fn(),
      };
      vi.spyOn(SshApi, 'openOrAttach').mockResolvedValue({
        sessionId: 'pty_ro_1',
        hostId: 'ws-host-1',
        hostName: 'WS-Host-1',
        state: 'connected',
        reused: false,
        scrollback: '',
        seq: 0,
        cols: 100,
        rows: 30,
      });
      vi.spyOn(SshApi, 'openWebSocket').mockReturnValue(mockWs as unknown as WebSocket);

      const entry = getOrCreateEntry('ws-host-1');
      const fakeTerm = { cols: 100, rows: 30, options: {}, write: vi.fn(), dispose: vi.fn() };
      entry.term = fakeTerm as unknown as NonNullable<typeof entry.term>;
      entry.fitAddon = { fit: vi.fn() } as unknown as NonNullable<typeof entry.fitAddon>;

      const mount = document.createElement('div');
      const unsub = await attachHostTerminal('ws-host-1', mount, {
        fontSize: 12,
        scrollback: 5000,
        mode: 'dark',
      });

      // Same dimensions (100x30) fired multiple times -> 0 resize frames sent
      roCallback?.([], {} as ResizeObserver);
      roCallback?.([], {} as ResizeObserver);
      roCallback?.([], {} as ResizeObserver);
      expect(mockWs.send).not.toHaveBeenCalled();

      // Dimension change to 120x40 fired multiple times -> exactly 1 resize frame sent
      fakeTerm.cols = 120;
      fakeTerm.rows = 40;
      roCallback?.([], {} as ResizeObserver);
      roCallback?.([], {} as ResizeObserver);
      expect(mockWs.send).toHaveBeenCalledTimes(1);
      expect(mockWs.send).toHaveBeenCalledWith(JSON.stringify({ type: 'resize', cols: 120, rows: 40 }));

      unsub();
    } finally {
      globalThis.ResizeObserver = origRO;
    }
  });

  it('does not loop ListHosts/ListActiveSessions/OpenOrAttachPTY when SshTerminalTab is mounted inside HostWorkbench', async () => {
    const fakeHost: HostRecord = {
      id: 'loop-host-1',
      name: '节点一号',
      host: '198.51.100.10',
      port: 22,
      username: 'root',
      credRef: 'vault://ssh/loop1',
      tagsJson: '["direct"]',
      role: 'direct',
      provider: '搬瓦工',
      region: 'JP',
      expireDate: '2027-01-01',
      monthlyBwGb: 1000,
      usedBwGb: 10,
      status: 'online',
      lastRttMs: 25,
      hostKeyFp: '',
      factsJson: '{}',
      probeJson: '{}',
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      notes: '',
      createdAt: '2026-11-27T00:00:00Z',
      updatedAt: '2026-11-27T00:00:00Z',
    };

    const listHostsSpy = vi.spyOn(HostsApi, 'list').mockResolvedValue([fakeHost]);
    const listSessionsSpy = vi.spyOn(SshApi, 'listActiveSessions').mockResolvedValue([]);
    const openPtySpy = vi.spyOn(SshApi, 'openOrAttach').mockResolvedValue({
      sessionId: 'pty_loop_1',
      hostId: 'loop-host-1',
      hostName: '节点一号',
      state: 'connected',
      reused: false,
      scrollback: 'Welcome\n',
      seq: 1,
      cols: 100,
      rows: 30,
    });
    vi.spyOn(SshApi, 'closeSession').mockResolvedValue();

    render(
      <HostWorkbench
        locale="zh-CN"
        effectiveMode="dark"
        settings={defaultSettings()}
        credentials={[]}
        selectedHostId="loop-host-1"
        activeTab="ssh"
        onSelectHost={vi.fn()}
        onChangeTab={vi.fn()}
        onActiveSessionsChange={vi.fn()}
        onRefreshVault={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onRunWorkflow={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );

    await screen.findByTestId('ssh-xterm-loop-host-1');
    await waitFor(() => {
      expect(openPtySpy).toHaveBeenCalledTimes(1);
    });

    // Wait briefly to prove no infinite re-render/re-attach loop occurs
    await new Promise((r) => setTimeout(r, 80));
    expect(openPtySpy).toHaveBeenCalledTimes(1);
    expect(listHostsSpy.mock.calls.length).toBeLessThanOrEqual(3);
    expect(listSessionsSpy.mock.calls.length).toBeLessThanOrEqual(3);

    // Explicit disconnect must stay disconnected without auto-reconnecting
    fireEvent.click(await screen.findByTestId('ssh-disconnect-btn'));
    await screen.findByTestId('ssh-disconnected-alert');
    await new Promise((r) => setTimeout(r, 60));
    expect(openPtySpy).toHaveBeenCalledTimes(1);

    // Explicit click on Reconnect button DOES trigger a new openOrAttach
    fireEvent.click(screen.getByTestId('ssh-reconnect-btn'));
    await waitFor(() => {
      expect(openPtySpy).toHaveBeenCalledTimes(2);
    });
  });

  it('does not auto-reconnect over auth_failed or disconnected states on re-attach unless forced', async () => {
    const authSpy = vi
      .spyOn(SshApi, 'openOrAttach')
      .mockRejectedValue(new Error('ssh_auth_failed: invalid password'));

    const mount = document.createElement('div');
    const unsub1 = await attachHostTerminal('auth-fail-host', mount, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
    });
    expect(authSpy).toHaveBeenCalledTimes(1);
    expect(getOrCreateEntry('auth-fail-host').state).toBe('auth_failed');
    unsub1();

    // Re-attaching without forceReconnect must NOT auto-reconnect
    const unsub2 = await attachHostTerminal('auth-fail-host', mount, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
    });
    expect(authSpy).toHaveBeenCalledTimes(1);
    expect(getOrCreateEntry('auth-fail-host').state).toBe('auth_failed');
    unsub2();

    // Disconnecting a connected session also stays disconnected on re-attach
    vi.spyOn(SshApi, 'openOrAttach').mockResolvedValueOnce({
      sessionId: 'pty_disc_1',
      hostId: 'disconnect-host-1',
      hostName: 'Disc-1',
      state: 'connected',
      reused: false,
      scrollback: '',
      seq: 0,
      cols: 100,
      rows: 30,
    });
    vi.spyOn(SshApi, 'closeSession').mockResolvedValue();
    const unsub3 = await attachHostTerminal('disconnect-host-1', mount, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
    });
    await disconnectHostTerminal('disconnect-host-1');
    unsub3();

    const callCountBefore = authSpy.mock.calls.length;
    const unsub4 = await attachHostTerminal('disconnect-host-1', mount, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
    });
    expect(authSpy.mock.calls.length).toBe(callCountBefore);
    expect(getOrCreateEntry('disconnect-host-1').state).toBe('disconnected');
    unsub4();
  });

  it('scrubs PEM private key on email extraction and infers ssh_private_key on direct submit in AddHostModal', async () => {
    const pemKey = [
      '-----BEGIN OPENSSH PRIVATE KEY-----',
      'b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW',
      '-----END OPENSSH PRIVATE KEY-----',
    ].join('\n');

    vi.spyOn(HostsApi, 'parseMerchantEmail').mockResolvedValue({
      name: 'SG-Key-Node',
      host: '198.51.100.88',
      port: 2222,
      username: 'ubuntu',
      privateKey: pemKey,
      role: 'direct',
      tags: ['direct'],
      provider: 'TestCloud',
      region: 'SG',
      monthlyBwGb: 2000,
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      valid: true,
    });
    const createSpy = vi.spyOn(HostsApi, 'create').mockResolvedValue({
      host: {
        id: 'sg-key-node',
        name: 'SG-Key-Node',
        host: '198.51.100.88',
        port: 2222,
        username: 'ubuntu',
        credRef: 'vault://ssh/pem1',
        tagsJson: '["direct"]',
        role: 'direct',
        provider: 'TestCloud',
        region: 'SG',
        expireDate: '',
        monthlyBwGb: 2000,
        usedBwGb: 0,
        status: 'online',
        lastRttMs: 18,
        hostKeyFp: '',
        factsJson: '{}',
        probeJson: '{}',
        zeroWrite: true,
        mutatingOps: 0,
        lastMutatedAt: '',
        networkMode: 'public_ip',
        portRange: '',
        internalIp: '',
        notes: '',
        createdAt: '2026-11-27T00:00:00Z',
        updatedAt: '2026-11-27T00:00:00Z',
      },
    });

    const rawMail = `Host: 198.51.100.88\nPort: 2222\nUser: ubuntu\n${pemKey}`;

    // 1. Extract scrubs PEM private key from textarea & DOM
    const { rerender } = render(
      <AddHostModal
        open={true}
        locale="zh-CN"
        credentials={[]}
        onOpenChange={vi.fn()}
        onHostAdded={vi.fn()}
      />,
    );

    const textarea = screen.getByTestId('add-host-email-textarea') as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: rawMail } });
    fireEvent.click(screen.getByTestId('add-host-parse-btn'));
    await screen.findByTestId('add-host-preview-card');
    expect(textarea.value).not.toContain('BEGIN OPENSSH PRIVATE KEY');
    expect(document.body.textContent).not.toContain('b3BlbnNzaC1rZXktdjE');

    // 2. Direct submit from parse tab infers authKind: 'ssh_private_key'
    rerender(
      <AddHostModal
        open={false}
        locale="zh-CN"
        credentials={[]}
        onOpenChange={vi.fn()}
        onHostAdded={vi.fn()}
      />,
    );
    rerender(
      <AddHostModal
        open={true}
        locale="zh-CN"
        credentials={[]}
        onOpenChange={vi.fn()}
        onHostAdded={vi.fn()}
      />,
    );
    const freshTextarea = screen.getByTestId('add-host-email-textarea') as HTMLTextAreaElement;
    fireEvent.change(freshTextarea, { target: { value: rawMail } });
    fireEvent.click(screen.getByTestId('add-host-submit-btn'));

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledTimes(1);
    });
    expect(createSpy.mock.calls[0][0].authKind).toBe('ssh_private_key');
    expect(createSpy.mock.calls[0][0].secret).toBe(pemKey);
  });

  it('prevents CJK characters in monospace zones (AgentDrawerShell promptSeed & Chinese host names)', async () => {
    render(
      <AgentDrawerShell
        open={true}
        settings={defaultSettings()}
        promptSeed={'@香港节点 · 诊断日志\nTLS handshake timeout'}
        onClose={vi.fn()}
      />,
    );
    const seedCard = await screen.findByTestId('agent-prompt-seed-card');
    expect(seedCard.textContent).toContain('@香港节点');
    expect(seedCard.closest('.rh-term')).toBeNull();
    expect(seedCard.className).not.toContain('mono');

    // Also verify preserving checkedHostIds across route switch in App
    render(<App />);
    const check = await screen.findByTestId('vps-check-jp-tokyo-01');
    fireEvent.click(check);
    await screen.findByTestId('vps-batch-bar');
    fireEvent.click(screen.getByTestId('rail-workflows'));
    fireEvent.click(screen.getByTestId('rail-hosts'));
    expect(await screen.findByTestId('vps-batch-bar')).toBeInTheDocument();
  });
});
