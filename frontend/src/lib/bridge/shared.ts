import { ensureLocaleLoaded, isLocaleLoaded, persistLocaleHint } from '../i18n';
import type { RuntimeMode, LogEntry, LogSubscribeOptions } from './types';

export function detectRuntimeMode(): RuntimeMode {
  if (typeof window === 'undefined') return 'standalone';
  const w = window as unknown as {
    _wails?: unknown;
    wails?: unknown;
    chrome?: { webview?: { postMessage?: unknown } };
    webkit?: { messageHandlers?: { external?: { postMessage?: unknown } } };
    __ROUTEHELM_HTTP_API__?: string;
  };
  if (
    w._wails ||
    w.wails ||
    Boolean(w.chrome?.webview?.postMessage || w.webkit?.messageHandlers?.external?.postMessage)
  ) {
    return 'wails';
  }
  if (
    w.__ROUTEHELM_HTTP_API__ ||
    new URLSearchParams(window.location.search).get('api') ||
    document.querySelector('meta[name="routehelm-api"]')
  ) {
    return 'http';
  }
  return 'standalone';
}

export function getHttpApiBase(): string {
  if (typeof window === 'undefined') return '';
  const w = window as unknown as { __ROUTEHELM_HTTP_API__?: string };
  if (w.__ROUTEHELM_HTTP_API__) return w.__ROUTEHELM_HTTP_API__.replace(/\/$/, '');
  const q = new URLSearchParams(window.location.search).get('api');
  if (q) return q.replace(/\/$/, '');
  const meta = document.querySelector('meta[name="routehelm-api"]')?.getAttribute('content');
  return meta ? meta.replace(/\/$/, '') : '';
}

export function getHttpBridgeToken(): string {
  if (typeof window === 'undefined') return '';
  const w = window as unknown as { __ROUTEHELM_BRIDGE_TOKEN__?: string };
  if (w.__ROUTEHELM_BRIDGE_TOKEN__) return w.__ROUTEHELM_BRIDGE_TOKEN__.trim();
  const meta = document.querySelector('meta[name="rh-bridge-token"]')?.getAttribute('content');
  return meta ? meta.trim() : '';
}

export function getHttpAuthHeaders(extra?: Record<string, string>): Record<string, string> {
  const headers: Record<string, string> = { ...(extra ?? {}) };
  const token = getHttpBridgeToken();
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }
  return headers;
}

const latestHttpRpcSettingsRevByBase = new Map<string, number>();

interface FilteredSubscriber {
  handler: (event: string, data: unknown) => void;
  filter: Set<string> | null;
}

interface HttpSseHub {
  base: string;
  token: string;
  es: EventSource;
  hasConnectedOnce: boolean;
  lastSseRev: number;
  subscribers: Set<FilteredSubscriber>;
}

interface WailsEventHub {
  subscribers: Set<FilteredSubscriber>;
  boundTopics: Map<string, () => void>;
  runtimePromise: Promise<typeof import('@wailsio/runtime')> | null;
  runtime: typeof import('@wailsio/runtime') | null;
  disposed: boolean;
}

let activeHttpSse: HttpSseHub | null = null;

let activeWailsHub: WailsEventHub | null = null;

export async function callBackend<T>(
  serviceMethod: string,
  httpPayload?: unknown,
  wailsArgs: unknown[] = [],
): Promise<T> {
  const mode = detectRuntimeMode();
  if (mode === 'wails') {
    const [svcName, methodName] = serviceMethod.split('.');
    const bindings = (await import('@bindings/routehelm/internal/app/index.js')) as unknown as Record<
      string,
      Record<string, (...args: unknown[]) => Promise<T>>
    >;
    const svc = bindings[svcName];
    if (!svc || typeof svc[methodName] !== 'function') {
      throw new Error(`Wails binding not found: ${serviceMethod}`);
    }
    try {
      return await svc[methodName](...wailsArgs);
    } catch (rawErr: unknown) {
      const msg = rawErr instanceof Error ? rawErr.message : String(rawErr);
      if (msg.trim().startsWith('{')) {
        try {
          const parsed = JSON.parse(msg) as { code?: string; message?: string; details?: unknown };
          if (parsed && (parsed.code || parsed.message || parsed.details !== undefined)) {
            const err = new Error(parsed.message || msg) as Error & {
              code?: string;
              details?: unknown;
            };
            err.code = parsed.code;
            err.details = parsed.details;
            throw err;
          }
        } catch (parseOrRethrow) {
          if (parseOrRethrow instanceof Error && 'code' in parseOrRethrow) {
            throw parseOrRethrow;
          }
        }
      }
      throw rawErr;
    }
  }
  if (mode === 'http') {
    const base = getHttpApiBase();
    const res = await fetch(`${base}/api/rpc/${serviceMethod}`, {
      method: 'POST',
      headers: getHttpAuthHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(httpPayload ?? {}),
    });
    const revHeader = Number(res.headers?.get?.('X-RouteHelm-Settings-Rev') || '0');
    if (Number.isFinite(revHeader) && revHeader > 0) {
      const prevRev = latestHttpRpcSettingsRevByBase.get(base) ?? 0;
      if (revHeader > prevRev) {
        latestHttpRpcSettingsRevByBase.set(base, revHeader);
      }
    }
    const data = (await res.json()) as {
      result?: T;
      error?: { code: string; message: string; details?: unknown };
    };
    if (!res.ok || data.error) {
      const err = new Error(data.error?.message || `HTTP ${res.status}`) as Error & {
        code?: string;
        details?: unknown;
      };
      err.code = data.error?.code;
      err.details = data.error?.details;
      throw err;
    }
    return data.result as T;
  }
  throw new Error('Standalone mode should not invoke network callBackend');
}

// --- Lazy standalone bridge hooks (zero fixtures loaded in wails/http mode) ---

export const standaloneListeners = new Set<(ev: string, data: unknown) => void>();

export function emitStandalone(ev: string, data: unknown): void {
  for (const fn of standaloneListeners) {
    fn(ev, data);
  }
}

interface StandaloneLogBridge {
  scrub: (msg: string) => string;
  appendLog: (entry: LogEntry) => void;
  drainEarlyLogs: (entries: LogEntry[]) => void;
}

let standaloneLogBridge: StandaloneLogBridge | null = null;
const earlyLocalLogs: LogEntry[] = [];

export function registerStandaloneLogBridge(bridge: StandaloneLogBridge): void {
  standaloneLogBridge = bridge;
  if (earlyLocalLogs.length > 0) {
    bridge.drainEarlyLogs(earlyLocalLogs.splice(0, earlyLocalLogs.length));
  }
}

let standaloneSetupResetHook: (() => void) | null = null;

export function registerStandaloneSetupReset(fn: () => void): void {
  standaloneSetupResetHook = fn;
}

export function resetStandaloneSetupInbox(): void {
  standaloneSetupResetHook?.();
}

type StandaloneBridgeStateModule = typeof import('../standalone-bridge-state');

let standaloneBridgeStatePromise: Promise<StandaloneBridgeStateModule> | null = null;

export function loadStandaloneBridgeState(): Promise<StandaloneBridgeStateModule> {
  if (!standaloneBridgeStatePromise) {
    standaloneBridgeStatePromise = import('../standalone-bridge-state');
  }
  return standaloneBridgeStatePromise;
}

type StandaloneRuntimeModule = typeof import('../standalone-runtime');

let standaloneRuntimePromise: Promise<StandaloneRuntimeModule> | null = null;

export function loadStandaloneRuntime(): Promise<StandaloneRuntimeModule> {
  if (!standaloneRuntimePromise) {
    standaloneRuntimePromise = import('../standalone-runtime');
  }
  return standaloneRuntimePromise;
}

export const LogsApi = {
  async list(category = 'all', query = '', limit = 100): Promise<LogEntry[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<LogEntry[] | null>(
          'LogService.ListLogs',
          { category, query, limit },
          [category, query, limit],
        )) ?? []
      );
    }
    const { standalone } = await loadStandaloneBridgeState();
    return standalone.logs.filter((entry) => {
      if (category && category !== 'all' && entry.category !== category) return false;
      if (query && !`${entry.source} ${entry.message}`.toLowerCase().includes(query.toLowerCase())) {
        return false;
      }
      return true;
    });
  },

  publishLocal(
    category: LogEntry['category'],
    level: LogEntry['level'],
    source: string,
    message: string,
  ): void {
    const scrubbed = standaloneLogBridge
      ? standaloneLogBridge.scrub(message)
      : message.replace(/sk-[A-Za-z0-9_-]{8,}/g, '[REDACTED_SECRET]');
    const entry: LogEntry = {
      id: `log-${Date.now()}-${Math.random().toString(16).slice(2, 6)}`,
      timestamp: new Date().toISOString(),
      category,
      level,
      source,
      message: scrubbed,
    };
    if (standaloneLogBridge) {
      standaloneLogBridge.appendLog(entry);
    } else {
      earlyLocalLogs.push(entry);
      if (earlyLocalLogs.length > 200) {
        earlyLocalLogs.splice(0, earlyLocalLogs.length - 200);
      }
    }
    emitStandalone('logs:entry', entry);
  },

  subscribe(
    handler: (event: string, data: unknown) => void,
    options?: LogSubscribeOptions,
  ): () => void {
    const mode = detectRuntimeMode();
    const allEvents = [
      'logs:entry',
      'settings:updated',
      'settings:preview',
      'settings:hitl_required',
      'setup:updated',
      'vault:updated',
      'i18n:updated',
      'shell:updated',
      'vps:updated',
      'ssh:data',
      'ssh:state',
      'sftp:progress',
      'probe:updated',
      'agent:stream',
      'agent:session',
      'agent:session_updated',
      'agent:hitl',
      'agent:secret_prompt',
      'agent:providers',
      'agent:ui_nav',
      'flow:updated',
      'flow:run',
      'flow:step',
      'flow:step_log',
      'flow:artifact',
      'subscription:updated',
      'subscription:published',
      'probe:telemetry',
      'updater:event',
      'shell:quit_blocked',
      'shell:minimized_to_tray',
      'proxy:status',
      'proxy:traffic',
      'proxy:memory',
      'proxy:log',
      'proxy:connections',
      'proxy:kernel_progress',
      'proxy:tun_privilege_required',
    ] as const;
    const requestedFilter =
      options?.events && options.events.length > 0
        ? new Set(options.events.map((e) => e.trim()).filter(Boolean))
        : null;
    const localeAwareHandler = (ev: string, data: unknown) => {
      if ((ev === 'settings:updated' || ev === 'settings:preview') && data && typeof data === 'object') {
        const uiLoc = (data as { ui?: { locale?: string } }).ui?.locale;
        if (ev === 'settings:updated' && uiLoc) {
          persistLocaleHint(uiLoc);
        }
        if (uiLoc && !isLocaleLoaded(uiLoc)) {
          void ensureLocaleLoaded(uiLoc)
            .catch(() => undefined)
            .finally(() => {
              handler(ev, data);
            });
          return;
        }
      }
      handler(ev, data);
    };
    const sub: FilteredSubscriber = { handler: localeAwareHandler, filter: requestedFilter };
    const topicsToBind: readonly string[] = requestedFilter
      ? Array.from(requestedFilter)
      : allEvents;

    if (mode === 'http') {
      const base = getHttpApiBase();
      const token = getHttpBridgeToken();
      if (activeHttpSse && (activeHttpSse.base !== base || activeHttpSse.token !== token)) {
        activeHttpSse.es.close();
        activeHttpSse = null;
      }
      if (!activeHttpSse) {
        const eventsUrl = token
          ? `${base}/api/events?token=${encodeURIComponent(token)}`
          : `${base}/api/events`;
        const hub: HttpSseHub = {
          base,
          token,
          es: new EventSource(eventsUrl),
          hasConnectedOnce: false,
          lastSseRev: 0,
          subscribers: new Set(),
        };
        hub.es.addEventListener('open', () => {
          if (!hub.hasConnectedOnce) {
            hub.hasConnectedOnce = true;
            return;
          }
          const payload = { reconnectedAt: Date.now() };
          for (const s of [...hub.subscribers]) {
            if (s.filter && !s.filter.has('sse:reconnected')) continue;
            try {
              s.handler('sse:reconnected', payload);
            } catch {
              // isolate subscriber errors so other listeners continue receiving events
            }
          }
        });
        for (const ev of allEvents) {
          hub.es.addEventListener(ev, (e) => {
            const msgEv = e as MessageEvent;
            if (ev === 'settings:updated') {
              const evRev = Number(msgEv.lastEventId || '0');
              const rpcRev = latestHttpRpcSettingsRevByBase.get(hub.base) ?? 0;
              if (Number.isFinite(evRev) && evRev > 0) {
                if (evRev <= Math.max(rpcRev, hub.lastSseRev)) {
                  return;
                }
                hub.lastSseRev = evRev;
              }
            }
            let parsed: unknown;
            try {
              parsed = JSON.parse(msgEv.data);
            } catch {
              parsed = msgEv.data;
            }
            for (const s of [...hub.subscribers]) {
              if (s.filter && !s.filter.has(ev)) continue;
              try {
                s.handler(ev, parsed);
              } catch {
                // isolate subscriber errors so other listeners continue receiving events
              }
            }
          });
        }
        activeHttpSse = hub;
      }
      const hub = activeHttpSse;
      hub.subscribers.add(sub);
      let closed = false;
      return () => {
        if (closed) return;
        closed = true;
        hub.subscribers.delete(sub);
        if (hub.subscribers.size === 0) {
          hub.es.close();
          if (activeHttpSse === hub) {
            activeHttpSse = null;
          }
        }
      };
    }
    if (mode === 'wails') {
      if (!activeWailsHub || activeWailsHub.disposed) {
        activeWailsHub = {
          subscribers: new Set(),
          boundTopics: new Map(),
          runtimePromise: null,
          runtime: null,
          disposed: false,
        };
      }
      const hub = activeWailsHub;
      hub.subscribers.add(sub);

      const bindTopics = (rt: typeof import('@wailsio/runtime')) => {
        if (hub.disposed) return;
        for (const ev of topicsToBind) {
          if (ev === 'sse:reconnected' || hub.boundTopics.has(ev)) continue;
          const u = rt.Events.On(ev, (eventObj: { data: unknown }) => {
            if (hub.disposed) return;
            const payload = eventObj?.data;
            for (const s of [...hub.subscribers]) {
              if (s.filter && !s.filter.has(ev)) continue;
              try {
                s.handler(ev, payload);
              } catch {
                // isolate subscriber errors so other listeners continue receiving events
              }
            }
          });
          if (typeof u === 'function') {
            hub.boundTopics.set(ev, u);
          }
        }
      };

      if (hub.runtime) {
        bindTopics(hub.runtime);
      } else {
        if (!hub.runtimePromise) {
          hub.runtimePromise = import('@wailsio/runtime');
        }
        void hub.runtimePromise
          .then((rt) => {
            hub.runtime = rt;
            bindTopics(rt);
          })
          .catch(() => {
            // ignore outside Wails runtime
          });
      }

      let closed = false;
      return () => {
        if (closed) return;
        closed = true;
        hub.subscribers.delete(sub);
        if (hub.subscribers.size === 0) {
          hub.disposed = true;
          for (const unsub of hub.boundTopics.values()) {
            try {
              unsub();
            } catch {
              // ignore cleanup errors
            }
          }
          hub.boundTopics.clear();
          if (activeWailsHub === hub) {
            activeWailsHub = null;
          }
        }
      };
    }
    const standaloneWrapper = requestedFilter
      ? (ev: string, data: unknown) => {
          if (requestedFilter.has(ev)) localeAwareHandler(ev, data);
        }
      : localeAwareHandler;
    standaloneListeners.add(standaloneWrapper);
    return () => {
      standaloneListeners.delete(standaloneWrapper);
    };
  },
};

export const CLOUDFLARE_PREFILLED_TOKEN_URL =
  'https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=%5B%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%2C%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_scripts%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_routes%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22d1%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22account_settings%22%2C%22type%22%3A%22read%22%7D%5D&accountId=%2A&zoneId=all&name=RouteHelm';

export async function openExternalURL(url: string): Promise<void> {
  const clean = (url || '').trim();
  if (!/^https?:\/\//i.test(clean)) return;
  if (detectRuntimeMode() === 'wails') {
    try {
      const rt = await import('@wailsio/runtime');
      if (rt?.Browser && typeof rt.Browser.OpenURL === 'function') {
        await rt.Browser.OpenURL(clean);
        return;
      }
    } catch {
      // fall through to window.open fallback
    }
  }
  if (typeof window !== 'undefined' && typeof window.open === 'function') {
    window.open(clean, '_blank', 'noopener,noreferrer');
  }
}

export function subscribeEvent<T = unknown>(
  eventName: string,
  cb: (payload: T) => void,
): () => void {
  return LogsApi.subscribe(
    (ev, data) => {
      if (ev === eventName) {
        cb(data as T);
      }
    },
    { events: [eventName] },
  );
}
