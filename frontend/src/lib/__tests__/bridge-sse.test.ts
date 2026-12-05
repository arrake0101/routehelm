import { afterEach, describe, expect, it, vi } from 'vitest';
import { detectRuntimeMode, LogsApi, SettingsApi } from '@/lib/bridge';
import { defaultSettings } from '@/lib/settings-schema';

const eventsOnMock = vi.fn();
vi.mock('@wailsio/runtime', () => ({
  Events: {
    On: (...args: unknown[]) => eventsOnMock(...args),
  },
}));

type ListenerFn = (ev: MessageEvent) => void;

class MockEventSource {
  static instances: MockEventSource[] = [];
  url: string;
  closed = false;
  close = vi.fn(() => {
    this.closed = true;
  });
  listeners = new Map<string, Set<ListenerFn>>();

  constructor(url: string) {
    this.url = url;
    MockEventSource.instances.push(this);
  }

  addEventListener(type: string, fn: ListenerFn): void {
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(fn);
  }

  emit(type: string, data: unknown, lastEventId = ''): void {
    const ev = {
      data: typeof data === 'string' ? data : JSON.stringify(data),
      lastEventId,
    } as MessageEvent;
    for (const fn of this.listeners.get(type) ?? []) {
      fn(ev);
    }
  }
}

describe('LogsApi.subscribe HTTP SSE multiplexing and rev split', () => {
  const origEventSource = globalThis.EventSource;
  const origFetch = globalThis.fetch;

  afterEach(() => {
    MockEventSource.instances = [];
    globalThis.EventSource = origEventSource;
    globalThis.fetch = origFetch;
    delete (window as unknown as { __ROUTEHELM_HTTP_API__?: string }).__ROUTEHELM_HTTP_API__;
    vi.restoreAllMocks();
  });

  it('multiplexes a single EventSource across subscribers and delivers settings:updated rev 2 after RPC rev 1', async () => {
    (window as unknown as { __ROUTEHELM_HTTP_API__?: string }).__ROUTEHELM_HTTP_API__ =
      'http://127.0.0.1:28491';
    globalThis.EventSource = MockEventSource as unknown as typeof EventSource;

    const initialSettings = defaultSettings();
    globalThis.fetch = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      headers: new Headers({ 'X-RouteHelm-Settings-Rev': '1' }),
      json: async () => ({ result: initialSettings }),
    }) as unknown as typeof fetch;

    await SettingsApi.get();

    const agentEvents: Array<{ event: string; data: unknown }> = [];
    const workflowEvents: Array<{ event: string; data: unknown }> = [];
    const appSettingsEvents: unknown[] = [];

    // Non-settings subscribers mount/subscribe alongside App
    const unsubAgent = LogsApi.subscribe((ev, data) => {
      if (ev.startsWith('agent:')) {
        agentEvents.push({ event: ev, data });
      }
    });
    const unsubWorkflow = LogsApi.subscribe((ev, data) => {
      if (ev.startsWith('flow:')) {
        workflowEvents.push({ event: ev, data });
      }
    });
    const unsubApp = LogsApi.subscribe((ev, data) => {
      if (ev === 'settings:updated') {
        appSettingsEvents.push(data);
      }
    });

    expect(MockEventSource.instances).toHaveLength(1);
    const es = MockEventSource.instances[0];
    expect(es.url).toBe('http://127.0.0.1:28491/api/events');

    // Duplicate SSE echo for rev=1 (already observed via X-RouteHelm-Settings-Rev) is dropped
    es.emit('settings:updated', initialSettings, '1');
    expect(appSettingsEvents).toHaveLength(0);

    // Out-of-band Agent settings_patch advances rev to 2 -> MUST reach App even with multiple subscribers
    const patchedSettings = defaultSettings();
    patchedSettings.appearance.overrides = { '--rh-primary': '#0f766e' };
    es.emit('settings:updated', patchedSettings, '2');
    expect(appSettingsEvents).toHaveLength(1);
    expect((appSettingsEvents[0] as typeof patchedSettings).appearance.overrides?.['--rh-primary']).toBe(
      '#0f766e',
    );

    // Duplicate SSE rev=2 is dropped
    es.emit('settings:updated', patchedSettings, '2');
    expect(appSettingsEvents).toHaveLength(1);

    // Other SSE events still fan out to matching subscribers
    const setupEvents: unknown[] = [];
    const unsubSetup = LogsApi.subscribe(
      (ev, data) => {
        if (ev === 'setup:updated') {
          setupEvents.push(data);
        }
      },
      { events: ['setup:updated'] },
    );
    es.emit('agent:stream', { text: 'ok' });
    es.emit('flow:run', { runId: 'r1' });
    es.emit('setup:updated', { expiredCount: 1 });
    expect(agentEvents).toHaveLength(1);
    expect(setupEvents).toEqual([{ expiredCount: 1 }]);
    unsubSetup();
    expect(workflowEvents).toHaveLength(1);

    // Ref-counted cleanup closes EventSource only after the final subscriber unsubscribes
    unsubAgent();
    unsubWorkflow();
    expect(es.close).not.toHaveBeenCalled();

    unsubApp();
    expect(es.close).toHaveBeenCalledTimes(1);
  });

  it('isolates RPC rev per base URL and rotates EventSource when httpApiBase changes', async () => {
    globalThis.EventSource = MockEventSource as unknown as typeof EventSource;

    (window as unknown as { __ROUTEHELM_HTTP_API__?: string }).__ROUTEHELM_HTTP_API__ =
      'http://127.0.0.1:28492';
    globalThis.fetch = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      headers: new Headers({ 'X-RouteHelm-Settings-Rev': '10' }),
      json: async () => ({ result: defaultSettings() }),
    }) as unknown as typeof fetch;
    await SettingsApi.get();

    const base1Events: unknown[] = [];
    const unsub1 = LogsApi.subscribe((ev, data) => {
      if (ev === 'settings:updated') base1Events.push(data);
    });
    expect(MockEventSource.instances).toHaveLength(1);

    // Switch to a different server base starting at rev=1 -> must NOT be poisoned by base 1's rev=10
    (window as unknown as { __ROUTEHELM_HTTP_API__?: string }).__ROUTEHELM_HTTP_API__ =
      'http://127.0.0.1:28493';
    const base2Events: unknown[] = [];
    const unsub2 = LogsApi.subscribe((ev, data) => {
      if (ev === 'settings:updated') base2Events.push(data);
    });

    expect(MockEventSource.instances).toHaveLength(2);
    expect(MockEventSource.instances[0].close).toHaveBeenCalledTimes(1);
    expect(MockEventSource.instances[1].url).toBe('http://127.0.0.1:28493/api/events');

    MockEventSource.instances[1].emit('settings:updated', defaultSettings(), '1');
    expect(base2Events).toHaveLength(1);

    unsub1();
    unsub2();
    expect(MockEventSource.instances[1].close).toHaveBeenCalledTimes(1);
  });

  it('isolates throwing HttpSseHub subscribers, cleans up early Wails unsub, detects runtime modes, and surfaces 502 non-JSON RPC errors', async () => {
    // 1. HttpSseHub subscriber error isolation
    (window as unknown as { __ROUTEHELM_HTTP_API__?: string }).__ROUTEHELM_HTTP_API__ =
      'http://127.0.0.1:28494';
    globalThis.EventSource = MockEventSource as unknown as typeof EventSource;

    const healthyEvents: unknown[] = [];
    const secretPrompts: unknown[] = [];
    const sessionUpdates: unknown[] = [];
    const unsubBad = LogsApi.subscribe(() => {
      throw new Error('subscriber crash');
    });
    const unsubGood = LogsApi.subscribe((ev, data) => {
      if (ev === 'logs:entry') healthyEvents.push(data);
      if (ev === 'agent:secret_prompt') secretPrompts.push(data);
      if (ev === 'agent:session_updated') sessionUpdates.push(data);
    });

    const es = MockEventSource.instances[0];
    expect(() => es.emit('logs:entry', { message: 'still delivered' })).not.toThrow();
    expect(healthyEvents).toEqual([{ message: 'still delivered' }]);
    expect(() =>
      es.emit('agent:secret_prompt', {
        requestId: 'req-sse-1',
        sessionId: 'sess-1',
        kind: 'host_create',
        status: 'awaiting_secret_input',
        vaultPrefix: 'vault://ssh/',
      }),
    ).not.toThrow();
    expect(secretPrompts).toEqual([
      {
        requestId: 'req-sse-1',
        sessionId: 'sess-1',
        kind: 'host_create',
        status: 'awaiting_secret_input',
        vaultPrefix: 'vault://ssh/',
      },
    ]);
    expect(() =>
      es.emit('agent:session_updated', { sessionId: 'sess-1', title: 'Renamed Chat', source: 'agent' }),
    ).not.toThrow();
    expect(sessionUpdates).toEqual([{ sessionId: 'sess-1', title: 'Renamed Chat', source: 'agent' }]);
    unsubBad();
    unsubGood();
    delete (window as unknown as { __ROUTEHELM_HTTP_API__?: string }).__ROUTEHELM_HTTP_API__;

    // 2. Runtime mode detection (_wails, __ROUTEHELM_HTTP_API__, ?api=, <meta>, standalone)
    expect(detectRuntimeMode()).toBe('standalone');

    const meta = document.createElement('meta');
    meta.setAttribute('name', 'routehelm-api');
    meta.setAttribute('content', 'http://127.0.0.1:28495');
    document.head.appendChild(meta);
    expect(detectRuntimeMode()).toBe('http');
    meta.remove();

    window.history.replaceState({}, '', '/?api=http://127.0.0.1:28496');
    expect(detectRuntimeMode()).toBe('http');
    window.history.replaceState({}, '', '/');
    expect(detectRuntimeMode()).toBe('standalone');

    // 3. Non-JSON 502 response rejects cleanly in HTTP callBackend
    (window as unknown as { __ROUTEHELM_HTTP_API__?: string }).__ROUTEHELM_HTTP_API__ =
      'http://127.0.0.1:28497';
    globalThis.fetch = vi.fn().mockResolvedValue({
      ok: false,
      status: 502,
      headers: new Headers(),
      json: async () => {
        throw new SyntaxError('Unexpected token < in JSON');
      },
    }) as unknown as typeof fetch;
    await expect(SettingsApi.get()).rejects.toThrow();
    delete (window as unknown as { __ROUTEHELM_HTTP_API__?: string }).__ROUTEHELM_HTTP_API__;

    // 4. Wails early unsubscribe before dynamic import resolves registers zero Events.On handlers
    eventsOnMock.mockReset();
    (window as unknown as { _wails?: Record<string, unknown> })._wails = { version: 3 };
    expect(detectRuntimeMode()).toBe('wails');
    const unsubWails = LogsApi.subscribe(() => {});
    unsubWails();
    await Promise.resolve();
    await Promise.resolve();
    expect(eventsOnMock).not.toHaveBeenCalled();
    delete (window as unknown as { _wails?: Record<string, unknown> })._wails;
  });
});
