import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { AddHostModal } from '@/features/host/AddHostModal';
import { HostOverviewTab } from '@/features/host/HostOverviewTab';
import { HostWorkbench } from '@/features/host/HostWorkbench';
import { SftpFilesTab } from '@/features/host/SftpFilesTab';
import { SshTerminalTab } from '@/features/host/SshTerminalTab';
import {
  attachHostTerminal,
  disconnectHostTerminal,
  flushPendingTerminalWork,
  getBroadcastHostGroup,
  getOrCreateEntry,
  getSelectionOrTail,
  handleSshChunk,
  handleSshDataFromWsOrEvent,
  isTerminalEngineLoaded,
  preloadTerminalEngine,
  resetHostTerminal,
  sendRawInput,
  setBroadcastHostGroup,
} from '@/features/host/sshSessionPool';
import { MarkdownMessage } from '@/features/agent/MarkdownMessage';
import { HostsApi, SettingsApi, SftpApi, SshApi, type HostRecord, type RemoteFileEntry } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings, type TerminalSnippet } from '@/lib/settings-schema';

describe('Wave 2 Remediation Regression Tests', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    setBroadcastHostGroup([]);
    for (const id of [
      'ws-host-1',
      'loop-host-1',
      'auth-fail-host',
      'disconnect-host-1',
      'ro-drop-host',
      'fifo-http-host',
      'fifo-ws-handoff-host',
      'fifo-drop-host',
      'stale-sse-host',
      'stale-connecting-host',
      'race-disc-host',
      'race-reset-host',
      'race-reject-host',
      'w22-host-a',
      'w22-host-b',
    ]) {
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
      flushPendingTerminalWork('ws-host-1');
      expect(mockWs.send).not.toHaveBeenCalled();

      // Dimension change to 120x40 fired multiple times -> exactly 1 resize frame sent
      fakeTerm.cols = 120;
      fakeTerm.rows = 40;
      roCallback?.([], {} as ResizeObserver);
      roCallback?.([], {} as ResizeObserver);
      flushPendingTerminalWork('ws-host-1');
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

    // Opening SSH tab must NOT auto-connect before clicking Connect SSH
    await screen.findByTestId('ssh-idle-connect-panel');
    expect(openPtySpy).toHaveBeenCalledTimes(0);

    // Explicit click on Connect SSH starts PTY once with zero re-attach loop
    fireEvent.click(screen.getByTestId('ssh-connect-btn'));
    await screen.findByTestId('ssh-xterm-loop-host-1');
    await waitFor(() => {
      expect(openPtySpy).toHaveBeenCalledTimes(1);
    });

    // Wait briefly to prove no infinite re-render/re-attach loop occurs
    await new Promise((r) => setTimeout(r, 80));
    expect(openPtySpy).toHaveBeenCalledTimes(1);
    expect(listHostsSpy.mock.calls.length).toBeLessThanOrEqual(3);
    expect(listSessionsSpy.mock.calls.length).toBeLessThanOrEqual(3);

    // Explicit disconnect returns to Ready-to-Connect idle state without auto-reconnecting
    fireEvent.click(await screen.findByTestId('ssh-disconnect-btn'));
    await screen.findByTestId('ssh-idle-connect-panel');
    await new Promise((r) => setTimeout(r, 60));
    expect(openPtySpy).toHaveBeenCalledTimes(1);

    // Explicit click on Connect SSH button DOES trigger a new openOrAttach
    fireEvent.click(screen.getByTestId('ssh-connect-btn'));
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

  it('infers ssh_private_key when pasting a PEM key in AddHostModal and wipes secret immediately after save', async () => {
    const pemKey = [
      '-----BEGIN OPENSSH PRIVATE KEY-----',
      'b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW',
      '-----END OPENSSH PRIVATE KEY-----',
    ].join('\n');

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

    render(
      <AddHostModal
        open={true}
        locale="zh-CN"
        credentials={[]}
        onOpenChange={vi.fn()}
        onHostAdded={vi.fn()}
      />,
    );

    // No legacy regex parse tab exists
    expect(screen.queryByTestId('add-host-tab-parse')).not.toBeInTheDocument();

    fireEvent.change(screen.getByTestId('add-host-name-input'), { target: { value: 'SG-Key-Node' } });
    fireEvent.change(screen.getByTestId('add-host-ip-input'), { target: { value: '198.51.100.88' } });
    fireEvent.change(screen.getByTestId('add-host-port-input'), { target: { value: '2222' } });
    fireEvent.change(screen.getByTestId('add-host-user-input'), { target: { value: 'ubuntu' } });

    // Switch credential mode to SSH Private Key PEM (multiline textarea)
    fireEvent.click(screen.getByTestId('add-host-cred-mode'));
    const pemOpt = await screen.findByRole('option', { name: /私钥|Private Key/i });
    fireEvent.pointerDown(pemOpt);
    fireEvent.mouseDown(pemOpt);
    fireEvent.pointerUp(pemOpt);
    fireEvent.mouseUp(pemOpt);
    fireEvent.click(pemOpt);

    fireEvent.change(await screen.findByTestId('add-host-secret-input'), { target: { value: pemKey } });
    fireEvent.click(screen.getByTestId('add-host-submit-btn'));

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledTimes(1);
    });
    expect(createSpy.mock.calls[0][0].authKind).toBe('ssh_private_key');
    expect(createSpy.mock.calls[0][0].secret).toBe(pemKey);
    await waitFor(() => {
      expect((screen.getByTestId('add-host-secret-input') as HTMLInputElement).value).toBe('');
    });
  });

  it('prevents CJK characters in monospace zones (MarkdownMessage code & Chinese host names)', async () => {
    const { container: mdContainer } = render(
      <MarkdownMessage
        locale="zh-CN"
        text={'@香港节点 · 诊断日志\n\n```sh\n# 中文注释\necho "ok"\n```'}
      />,
    );
    expect(mdContainer.textContent).toContain('@香港节点');
    for (const el of Array.from(mdContainer.querySelectorAll('.mono, pre, code'))) {
      expect(hasCjk(el.textContent ?? '')).toBe(false);
    }

    // Also verify preserving checkedHostIds across route switch in App
    render(<App />);
    const check = await screen.findByTestId('vps-check-jp-tokyo-01');
    fireEvent.click(check);
    await screen.findByTestId('vps-batch-bar');
    fireEvent.click(screen.getByTestId('rail-workflows'));
    fireEvent.click(screen.getByTestId('rail-hosts'));
    expect(await screen.findByTestId('vps-batch-bar')).toBeInTheDocument();
  });

  it('swallows ResizeObserver SshApi.resize rejection and suppresses resize during disconnect/reset teardown', async () => {
    let roCallback: ResizeObserverCallback | undefined;
    const origRO = globalThis.ResizeObserver;
    globalThis.ResizeObserver = class {
      constructor(cb: ResizeObserverCallback) {
        roCallback = cb;
      }
      observe() {}
      disconnect() {}
      unobserve() {}
    } as unknown as typeof ResizeObserver;

    const unhandledRejections: unknown[] = [];
    const onUnhandled = (ev: PromiseRejectionEvent) => {
      unhandledRejections.push(ev.reason);
    };
    window.addEventListener('unhandledrejection', onUnhandled);
    const consoleErrSpy = vi.spyOn(console, 'error').mockImplementation(() => {});

    try {
      vi.spyOn(SshApi, 'openOrAttach').mockResolvedValue({
        sessionId: 'pty_ro_drop',
        hostId: 'ro-drop-host',
        hostName: 'RO-Drop',
        state: 'connected',
        reused: false,
        scrollback: '',
        seq: 0,
        cols: 100,
        rows: 30,
      });
      vi.spyOn(SshApi, 'openWebSocket').mockReturnValue(null);
      const resizeSpy = vi
        .spyOn(SshApi, 'resize')
        .mockRejectedValue(new Error('ssh session not found: pty_ro_drop'));

      const entry = getOrCreateEntry('ro-drop-host');
      const fakeTerm = { cols: 100, rows: 30, options: {}, write: vi.fn(), dispose: vi.fn() };
      entry.term = fakeTerm as unknown as NonNullable<typeof entry.term>;
      entry.fitAddon = { fit: vi.fn() } as unknown as NonNullable<typeof entry.fitAddon>;

      const mount = document.createElement('div');
      const unsub = await attachHostTerminal('ro-drop-host', mount, {
        fontSize: 12,
        scrollback: 5000,
        mode: 'dark',
      });

      // 1. Resize rejects when WS is null -> must NOT leak unhandledrejection or console.error
      fakeTerm.cols = 110;
      fakeTerm.rows = 32;
      roCallback?.([], {} as ResizeObserver);
      flushPendingTerminalWork('ro-drop-host');
      await new Promise((r) => setTimeout(r, 20));
      expect(resizeSpy).toHaveBeenCalledTimes(1);
      expect(unhandledRejections).toHaveLength(0);
      expect(consoleErrSpy).not.toHaveBeenCalled();

      // 2. While closeSession is in flight, ResizeObserver must NOT invoke SshApi.resize
      let resolveClose!: () => void;
      vi.spyOn(SshApi, 'closeSession').mockReturnValue(
        new Promise<void>((resolve) => {
          resolveClose = resolve;
        }),
      );
      const discPromise = disconnectHostTerminal('ro-drop-host');
      fakeTerm.cols = 120;
      fakeTerm.rows = 35;
      roCallback?.([], {} as ResizeObserver);
      expect(resizeSpy).toHaveBeenCalledTimes(1);
      resolveClose();
      await discPromise;

      // 3. After resetHostTerminal, pending ResizeObserver callback is a no-op
      resetHostTerminal('ro-drop-host');
      fakeTerm.cols = 130;
      fakeTerm.rows = 40;
      roCallback?.([], {} as ResizeObserver);
      expect(resizeSpy).toHaveBeenCalledTimes(1);
      unsub();
    } finally {
      window.removeEventListener('unhandledrejection', onUnhandled);
      globalThis.ResizeObserver = origRO;
    }
  });

  it('serializes and coalesces sendRawInput HTTP fallback in strict FIFO order and across CONNECTING -> OPEN', async () => {
    const unhandledRejections: unknown[] = [];
    const onUnhandled = (ev: PromiseRejectionEvent) => {
      unhandledRejections.push(ev.reason);
    };
    window.addEventListener('unhandledrejection', onUnhandled);

    try {
      // Case A: pure HTTP fallback coalescing ('e' then 'xport A=1\n')
      let resolveFirst!: () => void;
      const sentChunks: string[] = [];
      const sendSpy = vi.spyOn(SshApi, 'sendInput').mockImplementation((_sid, data) => {
        sentChunks.push(data);
        if (sentChunks.length === 1) {
          return new Promise<void>((resolve) => {
            resolveFirst = resolve;
          });
        }
        return Promise.resolve();
      });
      vi.spyOn(SshApi, 'openOrAttach').mockResolvedValueOnce({
        sessionId: 'pty_fifo_1',
        hostId: 'fifo-http-host',
        hostName: 'FIFO-HTTP',
        state: 'connected',
        reused: false,
        scrollback: '',
        seq: 0,
        cols: 100,
        rows: 30,
      });
      vi.spyOn(SshApi, 'openWebSocket').mockReturnValueOnce(null);

      const unsubA = await attachHostTerminal('fifo-http-host', document.createElement('div'), {
        fontSize: 12,
        scrollback: 5000,
        mode: 'dark',
      });
      for (const ch of 'export A=1\n') {
        sendRawInput('fifo-http-host', ch);
      }
      expect(sendSpy).toHaveBeenCalledTimes(1);
      expect(sentChunks).toEqual(['e']);

      resolveFirst();
      await waitFor(() => {
        expect(sentChunks).toEqual(['e', 'xport A=1\n']);
      });
      unsubA();

      // Case B: CONNECTING -> OPEN cross-channel handoff preserves order ('a' via HTTP, then 'bc' via WS)
      const orderLog: string[] = [];
      let resolveHttpA!: () => void;
      vi.spyOn(SshApi, 'sendInput').mockImplementation((_sid, data) => {
        return new Promise<void>((resolve) => {
          resolveHttpA = () => {
            orderLog.push(`http:${data}`);
            resolve();
          };
        });
      });
      const mockWs = {
        readyState: WebSocket.CONNECTING as number,
        onmessage: null as ((ev: MessageEvent) => void) | null,
        onclose: null as (() => void) | null,
        send: vi.fn((raw: string) => {
          const parsed = JSON.parse(raw) as { type: string; data: string };
          orderLog.push(`ws:${parsed.data}`);
        }),
        close: vi.fn(),
      };
      vi.spyOn(SshApi, 'openOrAttach').mockResolvedValueOnce({
        sessionId: 'pty_fifo_2',
        hostId: 'fifo-ws-handoff-host',
        hostName: 'FIFO-WS',
        state: 'connected',
        reused: false,
        scrollback: '',
        seq: 0,
        cols: 100,
        rows: 30,
      });
      vi.spyOn(SshApi, 'openWebSocket').mockReturnValueOnce(mockWs as unknown as WebSocket);

      const unsubB = await attachHostTerminal('fifo-ws-handoff-host', document.createElement('div'), {
        fontSize: 12,
        scrollback: 5000,
        mode: 'dark',
      });
      sendRawInput('fifo-ws-handoff-host', 'a');
      mockWs.readyState = WebSocket.OPEN;
      sendRawInput('fifo-ws-handoff-host', 'b');
      sendRawInput('fifo-ws-handoff-host', 'c');

      expect(mockWs.send).not.toHaveBeenCalled();
      resolveHttpA();
      await waitFor(() => {
        expect(orderLog).toEqual(['http:a', 'ws:bc']);
      });
      unsubB();

      // Case C: hung/rejecting sendInput does not block disconnect or leak stale bytes into reconnect
      let rejectHung!: (err: Error) => void;
      const dropCalls: Array<{ sid: string; data: string }> = [];
      vi.spyOn(SshApi, 'sendInput').mockImplementation((sid, data) => {
        dropCalls.push({ sid, data });
        if (sid === 'pty_old') {
          return new Promise<void>((_resolve, reject) => {
            rejectHung = reject;
          });
        }
        return Promise.resolve();
      });
      vi.spyOn(SshApi, 'closeSession').mockResolvedValue();
      vi.spyOn(SshApi, 'openOrAttach')
        .mockResolvedValueOnce({
          sessionId: 'pty_old',
          hostId: 'fifo-drop-host',
          hostName: 'FIFO-Drop',
          state: 'connected',
          reused: false,
          scrollback: '',
          seq: 0,
          cols: 100,
          rows: 30,
        })
        .mockResolvedValueOnce({
          sessionId: 'pty_new',
          hostId: 'fifo-drop-host',
          hostName: 'FIFO-Drop',
          state: 'connected',
          reused: false,
          scrollback: '',
          seq: 0,
          cols: 100,
          rows: 30,
        });
      vi.spyOn(SshApi, 'openWebSocket').mockReturnValue(null);

      const unsubC1 = await attachHostTerminal('fifo-drop-host', document.createElement('div'), {
        fontSize: 12,
        scrollback: 5000,
        mode: 'dark',
      });
      sendRawInput('fifo-drop-host', 'old1');
      sendRawInput('fifo-drop-host', 'old2');
      await disconnectHostTerminal('fifo-drop-host');
      unsubC1();

      // Reconnect with new session and reject the old hung call -> zero leaks & zero unhandled rejections
      const unsubC2 = await attachHostTerminal('fifo-drop-host', document.createElement('div'), {
        fontSize: 12,
        scrollback: 5000,
        mode: 'dark',
        forceReconnect: true,
      });
      rejectHung(new Error('ssh session not found: pty_old'));
      await new Promise((r) => setTimeout(r, 20));
      sendRawInput('fifo-drop-host', 'new');
      await waitFor(() => {
        expect(dropCalls).toContainEqual({ sid: 'pty_new', data: 'new' });
      });
      expect(dropCalls.some((c) => c.sid === 'pty_new' && c.data.includes('old2'))).toBe(false);
      expect(unhandledRejections).toHaveLength(0);
      unsubC2();
    } finally {
      window.removeEventListener('unhandledrejection', onUnhandled);
    }
  });

  it('ignores stale ssh:state and ssh:data from prior session after reconnect without clobbering ws or lastSeq', async () => {
    const mockWs1 = {
      readyState: WebSocket.OPEN,
      onmessage: null as ((ev: MessageEvent) => void) | null,
      onclose: null as (() => void) | null,
      send: vi.fn(),
      close: vi.fn(),
    };
    const mockWs2 = {
      readyState: WebSocket.OPEN,
      onmessage: null as ((ev: MessageEvent) => void) | null,
      onclose: null as (() => void) | null,
      send: vi.fn(),
      close: vi.fn(),
    };
    vi.spyOn(SshApi, 'openOrAttach')
      .mockResolvedValueOnce({
        sessionId: 'pty_old_1',
        hostId: 'stale-sse-host',
        hostName: 'Stale-SSE',
        state: 'connected',
        reused: false,
        scrollback: 'old\n',
        seq: 5,
        cols: 100,
        rows: 30,
      })
      .mockResolvedValueOnce({
        sessionId: 'pty_new_2',
        hostId: 'stale-sse-host',
        hostName: 'Stale-SSE',
        state: 'connected',
        reused: false,
        scrollback: 'new\n',
        seq: 1,
        cols: 100,
        rows: 30,
      });
    vi.spyOn(SshApi, 'openWebSocket')
      .mockReturnValueOnce(mockWs1 as unknown as WebSocket)
      .mockReturnValueOnce(mockWs2 as unknown as WebSocket);
    vi.spyOn(SshApi, 'closeSession').mockResolvedValue();

    const mount = document.createElement('div');
    const unsub1 = await attachHostTerminal('stale-sse-host', mount, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
    });
    await disconnectHostTerminal('stale-sse-host');
    unsub1();

    const unsub2 = await attachHostTerminal('stale-sse-host', mount, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
      forceReconnect: true,
    });

    const entry = getOrCreateEntry('stale-sse-host');
    expect(entry.state).toBe('connected');
    expect(entry.sessionId).toBe('pty_new_2');
    expect(entry.lastSeq).toBe(1);

    // Delayed SSE & WS frames from pty_old_1 must be ignored
    handleSshChunk({
      type: 'state',
      sessionId: 'pty_old_1',
      hostId: 'stale-sse-host',
      state: 'disconnected',
      error: 'closed by user',
    });
    handleSshChunk({
      type: 'data',
      sessionId: 'pty_old_1',
      hostId: 'stale-sse-host',
      data: 'STALE\n',
      seq: 99,
    });
    mockWs1.onmessage?.({
      data: JSON.stringify({
        type: 'data',
        sessionId: 'pty_old_1',
        hostId: 'stale-sse-host',
        data: 'STALE_WS\n',
        seq: 100,
      }),
    } as MessageEvent);

    expect(entry.state).toBe('connected');
    expect(entry.sessionId).toBe('pty_new_2');
    expect(entry.lastSeq).toBe(1);
    expect(entry.rawTail).not.toContain('STALE');
    expect(mockWs2.close).not.toHaveBeenCalled();

    // Live frame from pty_new_2 advances seq and appends output
    mockWs2.onmessage?.({
      data: JSON.stringify({
        type: 'data',
        sessionId: 'pty_new_2',
        hostId: 'stale-sse-host',
        data: 'LIVE_OK\n',
        seq: 2,
      }),
    } as MessageEvent);
    expect(entry.lastSeq).toBe(2);
    expect(entry.rawTail).toContain('LIVE_OK');

    // Legitimate disconnect for pty_new_2 transitions state and closes mockWs2
    handleSshChunk({
      type: 'state',
      sessionId: 'pty_new_2',
      hostId: 'stale-sse-host',
      state: 'disconnected',
      error: 'remote exit',
    });
    expect(entry.state).toBe('disconnected');
    expect(entry.sessionId).toBe('');
    expect(mockWs2.close).toHaveBeenCalledTimes(1);
    unsub2();
  });

  it('ignores stale ssh:state and ssh:data frames arriving while a new attachHostTerminal is still connecting', async () => {
    let resolveAttach!: (snap: Awaited<ReturnType<typeof SshApi.openOrAttach>>) => void;
    vi.spyOn(SshApi, 'openOrAttach').mockReturnValueOnce(
      new Promise((resolve) => {
        resolveAttach = resolve;
      }),
    );
    vi.spyOn(SshApi, 'openWebSocket').mockReturnValueOnce(null);

    const mount = document.createElement('div');
    const attachPromise = attachHostTerminal('stale-connecting-host', mount, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
    });

    const entry = getOrCreateEntry('stale-connecting-host');
    expect(entry.state).toBe('connecting');
    expect(entry.sessionId).toBe('');

    handleSshChunk({
      type: 'state',
      sessionId: 'pty_unknown_old',
      hostId: 'stale-connecting-host',
      state: 'disconnected',
      error: 'stale exit',
    });
    handleSshChunk({
      type: 'data',
      sessionId: 'pty_unknown_old',
      hostId: 'stale-connecting-host',
      data: 'OLD_DATA\n',
      seq: 50,
    });
    handleSshChunk({
      type: 'state',
      sessionId: '',
      hostId: 'stale-connecting-host',
      state: 'disconnected',
      error: 'late dial fail',
    });

    expect(entry.state).toBe('connecting');
    expect(entry.sessionId).toBe('');
    expect(entry.lastSeq).toBe(0);
    expect(entry.rawTail).toBe('');

    resolveAttach({
      sessionId: 'pty_connect_ok',
      hostId: 'stale-connecting-host',
      hostName: 'Connect-OK',
      state: 'connected',
      reused: false,
      scrollback: '',
      seq: 0,
      cols: 100,
      rows: 30,
    });
    const unsub = await attachPromise;

    handleSshChunk({
      type: 'data',
      sessionId: 'pty_connect_ok',
      hostId: 'stale-connecting-host',
      data: 'FIRST\n',
      seq: 1,
    });
    expect(entry.state).toBe('connected');
    expect(entry.sessionId).toBe('pty_connect_ok');
    expect(entry.lastSeq).toBe(1);
    expect(entry.rawTail).toContain('FIRST');
    unsub();
  });

  it('closes late-resolving openOrAttach session when disconnectHostTerminal or resetHostTerminal runs mid-connect, and ignores superseded rejections', async () => {
    const closeSpy = vi.spyOn(SshApi, 'closeSession').mockResolvedValue();
    const openWsSpy = vi.spyOn(SshApi, 'openWebSocket').mockReturnValue(null);

    // Subcase A: disconnectHostTerminal mid-connect
    let resolveDiscAttach!: (snap: Awaited<ReturnType<typeof SshApi.openOrAttach>>) => void;
    vi.spyOn(SshApi, 'openOrAttach').mockReturnValueOnce(
      new Promise((resolve) => {
        resolveDiscAttach = resolve;
      }),
    );
    const statesA: string[] = [];
    const mountA = document.createElement('div');
    const attachA = attachHostTerminal('race-disc-host', mountA, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
      onState: (st) => statesA.push(st),
    });

    await disconnectHostTerminal('race-disc-host');
    const idxDisc = statesA.length;
    resolveDiscAttach({
      sessionId: 'pty_zombie_disc',
      hostId: 'race-disc-host',
      hostName: 'Race-Disc',
      state: 'connected',
      reused: false,
      scrollback: '',
      seq: 0,
      cols: 100,
      rows: 30,
    });
    const unsubA = await attachA;

    expect(closeSpy).toHaveBeenCalledWith('pty_zombie_disc');
    expect(openWsSpy).not.toHaveBeenCalled();
    expect(getOrCreateEntry('race-disc-host').state).toBe('disconnected');
    expect(getOrCreateEntry('race-disc-host').sessionId).toBe('');
    expect(statesA.slice(idxDisc)).not.toContain('connected');
    unsubA();

    // Subcase B: resetHostTerminal mid-connect
    let resolveResetAttach!: (snap: Awaited<ReturnType<typeof SshApi.openOrAttach>>) => void;
    vi.spyOn(SshApi, 'openOrAttach')
      .mockReturnValueOnce(
        new Promise((resolve) => {
          resolveResetAttach = resolve;
        }),
      )
      .mockResolvedValueOnce({
        sessionId: 'pty_fresh_after_reset',
        hostId: 'race-reset-host',
        hostName: 'Race-Reset',
        state: 'connected',
        reused: false,
        scrollback: '',
        seq: 0,
        cols: 100,
        rows: 30,
      });

    const mountB = document.createElement('div');
    const attachB1 = attachHostTerminal('race-reset-host', mountB, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
    });
    resetHostTerminal('race-reset-host');
    resolveResetAttach({
      sessionId: 'pty_zombie_reset',
      hostId: 'race-reset-host',
      hostName: 'Race-Reset',
      state: 'connected',
      reused: false,
      scrollback: '',
      seq: 0,
      cols: 100,
      rows: 30,
    });
    const unsubB1 = await attachB1;
    unsubB1();

    expect(closeSpy).toHaveBeenCalledWith('pty_zombie_reset');
    expect(openWsSpy).not.toHaveBeenCalled();

    const freshEntry = getOrCreateEntry('race-reset-host');
    expect(freshEntry.state).toBe('idle');
    const unsubB2 = await attachHostTerminal('race-reset-host', mountB, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
    });
    expect(freshEntry.state).toBe('connected');
    expect(freshEntry.sessionId).toBe('pty_fresh_after_reset');
    unsubB2();

    // Subcase C: late rejection from superseded attach #1 must not clobber attach #2
    let rejectSuperseded!: (err: Error) => void;
    vi.spyOn(SshApi, 'openOrAttach')
      .mockReturnValueOnce(
        new Promise((_resolve, reject) => {
          rejectSuperseded = reject;
        }),
      )
      .mockResolvedValueOnce({
        sessionId: 'pty_alive_2',
        hostId: 'race-reject-host',
        hostName: 'Race-Reject',
        state: 'connected',
        reused: false,
        scrollback: '',
        seq: 0,
        cols: 100,
        rows: 30,
      });

    const mountC = document.createElement('div');
    const attachC1 = attachHostTerminal('race-reject-host', mountC, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
    });
    await disconnectHostTerminal('race-reject-host');
    const unsubC2 = await attachHostTerminal('race-reject-host', mountC, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
      forceReconnect: true,
    });
    rejectSuperseded(new Error('ssh_auth_failed: invalid key'));
    const unsubC1 = await attachC1;

    const entryC = getOrCreateEntry('race-reject-host');
    expect(entryC.state).toBe('connected');
    expect(entryC.sessionId).toBe('pty_alive_2');
    expect(entryC.error).toBeUndefined();
    unsubC1();
    unsubC2();
  });

  it('guards SftpFilesTab against host-switch races, strips CJK from mono cells, and handles binary files & mkdir', async () => {
    const hostA = (await HostsApi.list())[0];
    const hostB = { ...hostA, id: 'sg-bgp-02', name: 'SG-BGP-02' };

    let resolveHostADir!: (entries: RemoteFileEntry[]) => void;
    const listDirSpy = vi.spyOn(SftpApi, 'listDir').mockImplementation((hostId) => {
      if (hostId === hostA.id) {
        return new Promise<RemoteFileEntry[]>((resolve) => {
          resolveHostADir = resolve;
        });
      }
      return Promise.resolve([
        { name: '配置说明.json', path: '/etc/sing-box/配置说明.json', isDir: false, size: 128, mode: '-rw-r--r--', modTime: '2026-11-28T00:00:00Z' },
        { name: 'archive.tar.gz', path: '/etc/sing-box/archive.tar.gz', isDir: false, size: 4096, mode: '-rw-r--r--', modTime: '2026-11-28T00:00:00Z' },
      ]);
    });
    vi.spyOn(SftpApi, 'readTextPreview').mockImplementation(async (_hid, path) => {
      if (path.endsWith('.tar.gz')) {
        return { path, content: '', isBinary: true, tooLarge: false, size: 4096 };
      }
      return { path, content: '{"ok":true}', isBinary: false, tooLarge: false, size: 11 };
    });
    const mkdirSpy = vi.spyOn(SftpApi, 'mkdir').mockResolvedValue(undefined);

    const { container, rerender } = render(
      <SftpFilesTab
        host={hostA}
        locale="en-US"
        onHostMutated={vi.fn()}
        onAttachToAgent={vi.fn()}
      />,
    );

    // Switch immediately to hostB while hostA listDir is still in flight
    rerender(
      <SftpFilesTab
        host={hostB}
        locale="en-US"
        onHostMutated={vi.fn()}
        onAttachToAgent={vi.fn()}
      />,
    );

    await screen.findByRole('button', { name: '配置说明.json' });
    // Now resolve stale hostA listDir -> MUST NOT overwrite hostB's file list
    await act(async () => {
      resolveHostADir([
        { name: 'stale-host-a.conf', path: '/etc/sing-box/stale-host-a.conf', isDir: false, size: 10, mode: '-rw-r--r--', modTime: '2026-11-28T00:00:00Z' },
      ]);
    });
    expect(screen.queryByRole('button', { name: 'stale-host-a.conf' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: '配置说明.json' })).toBeInTheDocument();
    expect(listDirSpy).toHaveBeenCalledTimes(2);

    // Mono cells must have zero CJK characters
    for (const el of Array.from(container.querySelectorAll('.mono, pre, code'))) {
      expect(hasCjk(el.textContent ?? '')).toBe(false);
    }

    // Binary file preview renders binaryNotice and disables Save button
    fireEvent.click(screen.getByRole('button', { name: 'archive.tar.gz' }));
    await screen.findByTestId('sftp-binary-notice');
    expect(screen.getByTestId('sftp-save-btn')).toBeDisabled();

    // New folder opens modal, validates name, and triggers SftpApi.mkdir
    fireEvent.click(screen.getByTestId('sftp-mkdir-btn'));
    await screen.findByTestId('sftp-mkdir-dialog');
    fireEvent.change(screen.getByTestId('sftp-mkdir-input'), { target: { value: 'backup-dir' } });
    fireEvent.click(screen.getByTestId('sftp-mkdir-confirm-btn'));
    await waitFor(() => expect(mkdirSpy).toHaveBeenCalledWith(hostB.id, '/backup-dir'));
  });

  it('surfaces HostWorkbench probe/delete errors cleanly, renders HostOverviewTab stale/fraud/bw states, and covers ws.onclose + getSelectionOrTail', async () => {
    const hosts = await HostsApi.list();
    vi.spyOn(HostsApi, 'probe').mockRejectedValue(new Error('probe unreachable'));

    render(
      <HostWorkbench
        locale="en-US"
        effectiveMode="light"
        settings={defaultSettings()}
        credentials={[]}
        selectedHostId={hosts[0].id}
        activeTab="overview"
        onSelectHost={vi.fn()}
        onChangeTab={vi.fn()}
        onActiveSessionsChange={vi.fn()}
        onRefreshVault={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onRunWorkflow={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );

    fireEvent.click(await screen.findByTestId('host-probe-btn'));
    const errAlert = await screen.findByTestId('host-workbench-error');
    expect(errAlert.textContent).toContain('probe unreachable');

    // HostOverviewTab stale alert + high fraud + 95% bandwidth
    const highHost: HostRecord = {
      ...hosts[0],
      usedBwGb: 950,
      monthlyBwGb: 1000,
      probeJson: JSON.stringify({
        stale: true,
        error: 'cache expired',
        fraud: { score: 85, riskLevel: 'high', provider: 'Scamalytics' },
        network: { avgRttMs: 42, lossPct: 2.5 },
        facts: { os: 'Debian 12', cpuUsagePct: 50, ramUsedMb: 512, ramTotalMb: 1024 },
      }),
    };
    const highView = render(
      <HostOverviewTab
        host={highHost}
        locale="en-US"
        probing={false}
        onProbe={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );
    const highScope = within(highView.container);
    expect(await highScope.findByTestId('host-probe-stale-alert')).toHaveTextContent('cache expired');
    const scamalyticsBadge = highScope.getByTestId('ipq-source-Scamalytics');
    expect(scamalyticsBadge).toHaveTextContent('Scamalytics');
    expect(scamalyticsBadge).toHaveTextContent('85');
    expect(highScope.getByText('95%')).toBeInTheDocument();

    // sshSessionPool ws.onclose fallback & getSelectionOrTail
    const mockWs = {
      readyState: WebSocket.OPEN,
      onmessage: null as ((ev: MessageEvent) => void) | null,
      onclose: null as (() => void) | null,
      onerror: null as (() => void) | null,
      send: vi.fn(),
      close: vi.fn(),
    };
    vi.spyOn(SshApi, 'openOrAttach').mockResolvedValue({
      sessionId: 'pty_tail_1',
      hostId: 'ws-host-1',
      hostName: 'Tail-Host',
      state: 'connected',
      reused: false,
      scrollback: 'line1\nline2\n',
      seq: 2,
      cols: 80,
      rows: 24,
    });
    vi.spyOn(SshApi, 'openWebSocket').mockReturnValue(mockWs as unknown as WebSocket);
    const sendInputSpy = vi.spyOn(SshApi, 'sendInput').mockResolvedValue(undefined);

    const mount = document.createElement('div');
    const unsub = await attachHostTerminal('ws-host-1', mount, {
      fontSize: 12,
      scrollback: 5000,
      mode: 'dark',
    });
    expect(getSelectionOrTail('ws-host-1', 10).text).toContain('line2');

    // Simulate WebSocket closing -> sendRawInput falls back to HTTP sendInput
    mockWs.onclose?.();
    sendRawInput('ws-host-1', 'uptime\n');
    await waitFor(() => expect(sendInputSpy).toHaveBeenCalledWith('pty_tail_1', 'uptime\n'));
    unsub();
  });

  it('Wave 22: lazy-loads xterm engine on demand, supports dynamic snippets (autoRun/insert-only + CRUD), split dual-host view, and broadcast input mirroring', async () => {
    // 1. Lazy engine check: cold startup / jsdom fallback does not eagerly load xterm until preloadTerminalEngine()
    expect(isTerminalEngineLoaded()).toBe(false);
    const engine = await preloadTerminalEngine();
    expect(typeof engine.Terminal).toBe('function');
    expect(typeof engine.FitAddon).toBe('function');
    expect(isTerminalEngineLoaded()).toBe(true);

    const baseHosts = await HostsApi.list();
    const hostA: HostRecord = { ...baseHosts[0], id: 'w22-host-a', name: '东京主节点' };
    const hostB: HostRecord = { ...baseHosts[1], id: 'w22-host-b', name: '新加坡备节点' };

    vi.spyOn(SshApi, 'openWebSocket').mockReturnValue(null);
    vi.spyOn(SshApi, 'openOrAttach').mockImplementation(async (hostId) => ({
      sessionId: hostId === hostA.id ? 'pty_w22_a' : 'pty_w22_b',
      hostId,
      hostName: hostId === hostA.id ? hostA.name : hostB.name,
      state: 'connected',
      reused: false,
      scrollback: `welcome ${hostId}\n`,
      seq: 1,
      cols: 100,
      rows: 30,
    }));
    const sentInputs: Array<{ sid: string; data: string }> = [];
    vi.spyOn(SshApi, 'sendInput').mockImplementation(async (sid, data) => {
      sentInputs.push({ sid, data });
    });

    const initialSnippets: TerminalSnippet[] = [
      { id: 'snip-run', label: '查看内存', command: 'free -h', category: 'system', autoRun: true },
      { id: 'snip-ins', label: '跟踪日志', command: 'journalctl -fu ', category: 'service', autoRun: false },
    ];
    const savedPayloads: TerminalSnippet[][] = [];
    const onSaveSnippets = vi.fn(async (next: TerminalSnippet[]) => {
      savedPayloads.push(next);
    });

    const { container, rerender, unmount } = render(
      <SshTerminalTab
        host={hostA}
        hosts={[hostA, hostB]}
        snippets={initialSnippets}
        locale="zh-CN"
        mode="dark"
        fontSize={12}
        scrollback={5000}
        onSessionStateChanged={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onAskAgent={vi.fn()}
        onSaveSnippets={onSaveSnippets}
      />,
    );

    // Connect primary host A (#167 click-to-connect preserved)
    fireEvent.click(screen.getByTestId('ssh-connect-btn'));
    await screen.findByTestId('ssh-xterm-w22-host-a');
    await waitFor(() =>
      expect(screen.getByTestId('ssh-pty-state-badge')).toHaveAttribute('data-pty-state', 'connected'),
    );

    // Dynamic snippets: autoRun=true sends newline, autoRun=false inserts without newline
    fireEvent.click(screen.getByTestId('ssh-snippet-btn-snip-run'));
    fireEvent.click(screen.getByTestId('ssh-snippet-btn-snip-ins'));
    await waitFor(() => {
      expect(sentInputs).toContainEqual({ sid: 'pty_w22_a', data: 'free -h\n' });
      expect(sentInputs).toContainEqual({ sid: 'pty_w22_a', data: 'journalctl -fu ' });
    });

    // Strict ASCII check inside .mono / code / pre despite Chinese snippet labels & Chinese host names
    for (const el of Array.from(container.querySelectorAll('.mono, pre, code'))) {
      expect(hasCjk(el.textContent ?? '')).toBe(false);
    }

    // Manage Snippets Dialog: reject secret, add valid snippet, reorder, delete, and save
    fireEvent.click(screen.getByTestId('ssh-manage-snippets-btn'));
    await screen.findByTestId('ssh-snippets-dialog');

    fireEvent.change(screen.getByTestId('ssh-snippet-form-label'), { target: { value: 'Leak Test' } });
    fireEvent.change(screen.getByTestId('ssh-snippet-form-command'), {
      target: { value: 'export KEY=sk-abcdefghijklmnopqrstuvwxyz1234' },
    });
    fireEvent.click(screen.getByTestId('ssh-snippet-form-submit'));
    expect(await screen.findByTestId('ssh-snippets-error')).toBeInTheDocument();

    fireEvent.change(screen.getByTestId('ssh-snippet-form-label'), { target: { value: '网络接口' } });
    fireEvent.change(screen.getByTestId('ssh-snippet-form-command'), { target: { value: 'ip a' } });
    fireEvent.click(screen.getByTestId('ssh-snippet-form-submit'));
    expect(screen.queryByTestId('ssh-snippets-error')).not.toBeInTheDocument();

    // Move newly added 3rd item up to 2nd position and save
    fireEvent.click(screen.getByTestId('ssh-snippet-up-2'));
    fireEvent.click(screen.getByTestId('ssh-snippets-save-btn'));
    await waitFor(() => expect(onSaveSnippets).toHaveBeenCalledTimes(1));
    expect(savedPayloads[0].map((s) => s.command)).toEqual(['free -h', 'ip a', 'journalctl -fu ']);

    // Split View: open dual-host pane for host B (click-to-connect idle panel first)
    fireEvent.click(screen.getByTestId('ssh-split-toggle-btn'));
    expect(await screen.findByTestId('ssh-split-pane')).toHaveAttribute('data-split-host-id', hostB.id);
    expect(screen.getByTestId('ssh-split-idle-connect-panel')).toBeInTheDocument();
    expect(screen.getByTestId('ssh-xterm-w22-host-a')).toBeInTheDocument();

    // Connect secondary host B
    fireEvent.click(screen.getByTestId('ssh-split-connect-btn'));
    await screen.findByTestId('ssh-xterm-w22-host-b');
    await waitFor(() =>
      expect(screen.getByTestId('ssh-split-pty-state-badge')).toHaveAttribute('data-pty-state', 'connected'),
    );

    // Broadcast Input defaults OFF -> snippet goes ONLY to host A
    expect(screen.queryByTestId('ssh-broadcast-banner')).not.toBeInTheDocument();
    expect(getBroadcastHostGroup()).toEqual([]);
    sentInputs.length = 0;
    fireEvent.click(screen.getByTestId('ssh-snippet-btn-snip-run'));
    await waitFor(() => expect(sentInputs).toEqual([{ sid: 'pty_w22_a', data: 'free -h\n' }]));

    // Toggle Broadcast ON -> banner shown, pool group synced, snippet & Ctrl+C mirror to BOTH hosts
    fireEvent.click(screen.getByTestId('ssh-broadcast-toggle-btn'));
    expect(await screen.findByTestId('ssh-broadcast-banner')).toBeInTheDocument();
    expect(getBroadcastHostGroup()).toEqual([hostA.id, hostB.id]);

    sentInputs.length = 0;
    fireEvent.click(screen.getByTestId('ssh-snippet-btn-snip-run'));
    await waitFor(() => {
      expect(sentInputs).toContainEqual({ sid: 'pty_w22_a', data: 'free -h\n' });
      expect(sentInputs).toContainEqual({ sid: 'pty_w22_b', data: 'free -h\n' });
    });

    // Switching primary host to host B resets broadcast OFF and switches secondary pane away from host B
    rerender(
      <SshTerminalTab
        host={hostB}
        hosts={[hostA, hostB]}
        snippets={initialSnippets}
        locale="zh-CN"
        mode="dark"
        fontSize={12}
        scrollback={5000}
        onSessionStateChanged={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onAskAgent={vi.fn()}
        onSaveSnippets={onSaveSnippets}
      />,
    );
    await waitFor(() => expect(getBroadcastHostGroup()).toEqual([]));
    expect(screen.queryByTestId('ssh-broadcast-banner')).not.toBeInTheDocument();
    expect(screen.getByTestId('ssh-split-pane')).toHaveAttribute('data-split-host-id', hostA.id);

    // Closing split view hides split pane cleanly
    fireEvent.click(screen.getByTestId('ssh-split-close-btn'));
    expect(screen.queryByTestId('ssh-split-pane')).not.toBeInTheDocument();

    // Verify SettingsApi.patch fallback when onSaveSnippets is not supplied
    const patchSpy = vi.spyOn(SettingsApi, 'patch').mockResolvedValue({
      applied: true,
      settings: defaultSettings(),
    });
    rerender(
      <SshTerminalTab
        host={hostB}
        hosts={[hostA, hostB]}
        locale="zh-CN"
        mode="dark"
        fontSize={12}
        scrollback={5000}
        onSessionStateChanged={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByTestId('ssh-manage-snippets-btn'));
    await screen.findByTestId('ssh-snippets-dialog');
    fireEvent.click(screen.getByTestId('ssh-snippets-save-btn'));
    await waitFor(() =>
      expect(patchSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          caller: 'user',
          ops: [expect.objectContaining({ path: 'terminal.snippets' })],
        }),
      ),
    );
    unmount();
    expect(getBroadcastHostGroup()).toEqual([]);
  });
});
