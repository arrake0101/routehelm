import type { FitAddon } from '@xterm/addon-fit';
import type { Terminal } from '@xterm/xterm';
import { SshApi } from '@/lib/bridge/host';
import type { SshStreamChunk } from '@/lib/bridge/types';

export type PtyConnectionState = 'idle' | 'connecting' | 'connected' | 'disconnected' | 'auth_failed';

export interface TerminalEngineModules {
  Terminal: typeof Terminal;
  FitAddon: typeof FitAddon;
}

export interface HostTerminalEntry {
  hostId: string;
  sessionId: string;
  connectToken: number;
  state: PtyConnectionState;
  error?: string;
  term: Terminal | null;
  fitAddon: FitAddon | null;
  visualInitPromise: Promise<void> | null;
  innerEl: HTMLDivElement;
  fallbackPre: HTMLPreElement | null;
  ws: WebSocket | null;
  rawTail: string;
  lastSeq: number;
  lastCols: number;
  lastRows: number;
  pendingInput: string;
  inputDrainPromise: Promise<void> | null;
  listeners: Set<(state: PtyConnectionState, error?: string) => void>;
}

const pool = new Map<string, HostTerminalEntry>();
const MAX_RETIRED_SESSION_IDS = 512;
const retiredSessionIds = new Set<string>();
const RAW_TAIL_LIMIT = 32768;
const DISCONNECT_TAIL_LIMIT = 4096;
const MAX_PENDING_WRITE_CHARS = 256 * 1024;

interface TerminalRuntimeBuffers {
  rawTailChunks: string[];
  rawTailHead: number;
  rawTailChars: number;
  rawTailCache: string | null;
  pendingWriteChunks: string[];
  pendingWriteHead: number;
  pendingWriteChars: number;
  writeRafId: number | null;
  resizeRafId: number | null;
  writeDirtyWhileHidden: boolean;
  resizeDirtyWhileHidden: boolean;
}

const entryBuffers = new WeakMap<HostTerminalEntry, TerminalRuntimeBuffers>();
let visibilityListenerBound = false;

function getEntryBuffers(entry: HostTerminalEntry): TerminalRuntimeBuffers {
  let buf = entryBuffers.get(entry);
  if (!buf) {
    buf = {
      rawTailChunks: [],
      rawTailHead: 0,
      rawTailChars: 0,
      rawTailCache: '',
      pendingWriteChunks: [],
      pendingWriteHead: 0,
      pendingWriteChars: 0,
      writeRafId: null,
      resizeRafId: null,
      writeDirtyWhileHidden: false,
      resizeDirtyWhileHidden: false,
    };
    entryBuffers.set(entry, buf);
  }
  return buf;
}

function appendPendingWriteChunk(buf: TerminalRuntimeBuffers, text: string): void {
  if (!text) return;
  if (text.length >= MAX_PENDING_WRITE_CHARS) {
    const sliced = text.slice(-MAX_PENDING_WRITE_CHARS);
    buf.pendingWriteChunks = [sliced];
    buf.pendingWriteHead = 0;
    buf.pendingWriteChars = sliced.length;
    return;
  }
  buf.pendingWriteChunks.push(text);
  buf.pendingWriteChars += text.length;
  while (
    buf.pendingWriteChars > MAX_PENDING_WRITE_CHARS &&
    buf.pendingWriteHead < buf.pendingWriteChunks.length
  ) {
    const excess = buf.pendingWriteChars - MAX_PENDING_WRITE_CHARS;
    const headChunk = buf.pendingWriteChunks[buf.pendingWriteHead];
    if (headChunk.length <= excess) {
      buf.pendingWriteChars -= headChunk.length;
      buf.pendingWriteHead += 1;
    } else {
      buf.pendingWriteChunks[buf.pendingWriteHead] = headChunk.slice(excess);
      buf.pendingWriteChars -= excess;
    }
  }
  if (buf.pendingWriteHead >= 64) {
    buf.pendingWriteChunks = buf.pendingWriteChunks.slice(buf.pendingWriteHead);
    buf.pendingWriteHead = 0;
  }
}

function appendRawTailChunk(buf: TerminalRuntimeBuffers, text: string): void {
  if (!text) return;
  if (text.length >= RAW_TAIL_LIMIT) {
    const sliced = text.slice(-RAW_TAIL_LIMIT);
    buf.rawTailChunks = [sliced];
    buf.rawTailHead = 0;
    buf.rawTailChars = sliced.length;
    buf.rawTailCache = sliced;
    return;
  }
  buf.rawTailChunks.push(text);
  buf.rawTailChars += text.length;
  buf.rawTailCache = null;
  while (
    buf.rawTailChars > RAW_TAIL_LIMIT * 2 &&
    buf.rawTailChunks.length - buf.rawTailHead > 1
  ) {
    const headLen = buf.rawTailChunks[buf.rawTailHead].length;
    if (buf.rawTailChars - headLen < RAW_TAIL_LIMIT) break;
    buf.rawTailChars -= headLen;
    buf.rawTailHead += 1;
  }
  if (buf.rawTailHead >= 64) {
    buf.rawTailChunks = buf.rawTailChunks.slice(buf.rawTailHead);
    buf.rawTailHead = 0;
  }
}

function materializeRawTail(buf: TerminalRuntimeBuffers): string {
  if (buf.rawTailCache !== null) {
    return buf.rawTailCache;
  }
  const activeChunks =
    buf.rawTailHead === 0 ? buf.rawTailChunks : buf.rawTailChunks.slice(buf.rawTailHead);
  let joined = activeChunks.length === 1 ? activeChunks[0] : activeChunks.join('');
  if (joined.length > RAW_TAIL_LIMIT) {
    joined = joined.slice(-RAW_TAIL_LIMIT);
  }
  buf.rawTailChunks = joined ? [joined] : [];
  buf.rawTailHead = 0;
  buf.rawTailChars = joined.length;
  buf.rawTailCache = joined;
  return joined;
}

function setRawTailValue(buf: TerminalRuntimeBuffers, value: string): void {
  const clean = typeof value === 'string' ? value : '';
  buf.rawTailChunks = clean ? [clean] : [];
  buf.rawTailHead = 0;
  buf.rawTailChars = clean.length;
  buf.rawTailCache = clean;
}

function cancelRafHandle(id: number | null): void {
  if (
    id !== null &&
    typeof window !== 'undefined' &&
    typeof window.cancelAnimationFrame === 'function'
  ) {
    window.cancelAnimationFrame(id);
  }
}

function ensurePoolVisibilityListener(): void {
  if (
    visibilityListenerBound ||
    typeof document === 'undefined' ||
    typeof document.addEventListener !== 'function'
  ) {
    return;
  }
  visibilityListenerBound = true;
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) return;
    for (const entry of pool.values()) {
      const buf = entryBuffers.get(entry);
      if (!buf) continue;
      if (buf.writeDirtyWhileHidden || buf.pendingWriteChars > 0) {
        flushPendingWrites(entry);
      }
      if (buf.resizeDirtyWhileHidden) {
        buf.resizeDirtyWhileHidden = false;
        syncTerminalSize(entry);
      }
    }
  });
}

function flushPendingWrites(entry: HostTerminalEntry): void {
  const buf = entryBuffers.get(entry);
  if (!buf) return;
  cancelRafHandle(buf.writeRafId);
  buf.writeRafId = null;
  buf.writeDirtyWhileHidden = false;
  if (buf.pendingWriteChars === 0 || buf.pendingWriteHead >= buf.pendingWriteChunks.length) {
    buf.pendingWriteChunks.length = 0;
    buf.pendingWriteHead = 0;
    buf.pendingWriteChars = 0;
    return;
  }
  const active =
    buf.pendingWriteHead === 0
      ? buf.pendingWriteChunks
      : buf.pendingWriteChunks.slice(buf.pendingWriteHead);
  const combined = active.length === 1 ? active[0] : active.join('');
  buf.pendingWriteChunks.length = 0;
  buf.pendingWriteHead = 0;
  buf.pendingWriteChars = 0;
  if (entry.term) {
    entry.term.write(combined);
  } else if (entry.fallbackPre) {
    entry.fallbackPre.textContent = materializeRawTail(buf);
  }
}

function clearPendingWrites(entry: HostTerminalEntry): void {
  const buf = entryBuffers.get(entry);
  if (!buf) return;
  cancelRafHandle(buf.writeRafId);
  buf.writeRafId = null;
  buf.writeDirtyWhileHidden = false;
  buf.pendingWriteChunks.length = 0;
  buf.pendingWriteHead = 0;
  buf.pendingWriteChars = 0;
}

function cancelPendingResize(entry: HostTerminalEntry): void {
  const buf = entryBuffers.get(entry);
  if (!buf) return;
  cancelRafHandle(buf.resizeRafId);
  buf.resizeRafId = null;
  buf.resizeDirtyWhileHidden = false;
}

function scheduleTerminalResize(entry: HostTerminalEntry): void {
  if (!entry.fitAddon || !entry.term) return;
  ensurePoolVisibilityListener();
  const buf = getEntryBuffers(entry);
  if (typeof document !== 'undefined' && document.hidden) {
    buf.resizeDirtyWhileHidden = true;
    return;
  }
  if (buf.resizeRafId !== null) return;
  if (typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function') {
    buf.resizeRafId = window.requestAnimationFrame(() => {
      buf.resizeRafId = null;
      syncTerminalSize(entry);
    });
  } else {
    syncTerminalSize(entry);
  }
}

/** Flush any rAF-coalesced SSH terminal writes and pending resize fits synchronously. */
export function flushPendingTerminalWork(hostId?: string): void {
  const targets: HostTerminalEntry[] = hostId
    ? (() => {
        const entry = pool.get(hostId);
        return entry ? [entry] : [];
      })()
    : Array.from(pool.values());
  for (const entry of targets) {
    const buf = entryBuffers.get(entry);
    if (!buf) continue;
    if (buf.pendingWriteChunks.length > 0 || buf.writeRafId !== null) {
      flushPendingWrites(entry);
    }
    if (buf.resizeRafId !== null || buf.resizeDirtyWhileHidden) {
      cancelPendingResize(entry);
      syncTerminalSize(entry);
    }
  }
}

let terminalEngineModules: TerminalEngineModules | null = null;
let terminalEnginePromise: Promise<TerminalEngineModules> | null = null;
let broadcastHostIds: string[] = [];

export function isTerminalEngineLoaded(): boolean {
  return terminalEngineModules !== null;
}

export function preloadTerminalEngine(): Promise<TerminalEngineModules> {
  if (terminalEngineModules) {
    return Promise.resolve(terminalEngineModules);
  }
  if (!terminalEnginePromise) {
    terminalEnginePromise = Promise.all([
      import('@xterm/xterm'),
      import('@xterm/addon-fit'),
    ])
      .then(([xtermMod, fitMod]) => {
        const loaded: TerminalEngineModules = {
          Terminal: xtermMod.Terminal,
          FitAddon: fitMod.FitAddon,
        };
        terminalEngineModules = loaded;
        return loaded;
      })
      .catch((err) => {
        terminalEnginePromise = null;
        throw err;
      });
  }
  return terminalEnginePromise;
}

export function setBroadcastHostGroup(hostIds: string[]): void {
  const unique = Array.from(new Set(hostIds.map((id) => id.trim()).filter(Boolean)));
  broadcastHostIds = unique.length >= 2 ? unique : [];
}

export function getBroadcastHostGroup(): string[] {
  return [...broadcastHostIds];
}

function removeHostFromBroadcastGroup(hostId: string): void {
  if (!broadcastHostIds.includes(hostId)) return;
  const next = broadcastHostIds.filter((id) => id !== hostId);
  broadcastHostIds = next.length >= 2 ? next : [];
}

function sendInteractiveInput(originHostId: string, data: string): void {
  if (!data) return;
  if (broadcastHostIds.length >= 2 && broadcastHostIds.includes(originHostId)) {
    sendRawInputToHosts(broadcastHostIds, data);
    return;
  }
  sendRawInput(originHostId, data);
}

function retireSessionId(sessionId: string): void {
  if (!sessionId) return;
  if (retiredSessionIds.size >= MAX_RETIRED_SESSION_IDS) {
    const oldest = retiredSessionIds.values().next().value;
    if (oldest !== undefined) {
      retiredSessionIds.delete(oldest);
    }
  }
  retiredSessionIds.add(sessionId);
}

function notifyEntry(entry: HostTerminalEntry) {
  for (const fn of entry.listeners) {
    fn(entry.state, entry.error);
  }
}

function appendTextToEntry(entry: HostTerminalEntry, text: string) {
  if (!text) return;
  const buf = getEntryBuffers(entry);
  appendRawTailChunk(buf, text);
  if (!entry.term && !entry.fallbackPre) {
    return;
  }
  ensurePoolVisibilityListener();
  appendPendingWriteChunk(buf, text);
  if (typeof document !== 'undefined' && document.hidden) {
    buf.writeDirtyWhileHidden = true;
    return;
  }
  if (buf.writeRafId !== null) {
    return;
  }
  if (typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function') {
    buf.writeRafId = window.requestAnimationFrame(() => {
      buf.writeRafId = null;
      flushPendingWrites(entry);
    });
  } else {
    flushPendingWrites(entry);
  }
}

function hasCanvas2dSupport(): boolean {
  try {
    // jsdom lacks real canvas 2d context unless mocked; guard cleanly so Vitest never crashes.
    const testCanvas = document.createElement('canvas');
    const ctx = typeof testCanvas.getContext === 'function' ? testCanvas.getContext('2d') : null;
    return Boolean(ctx);
  } catch {
    return false;
  }
}

function createFallbackVisual(entry: HostTerminalEntry): void {
  if (entry.term || entry.fallbackPre) return;
  const pre = document.createElement('pre');
  pre.className = 'mono m-0 whitespace-pre-wrap break-all text-[12px] text-[var(--rh-term-fg)]';
  pre.textContent = entry.rawTail;
  entry.innerEl.innerHTML = '';
  entry.innerEl.appendChild(pre);
  entry.fallbackPre = pre;
}

async function ensureTerminalVisual(
  entry: HostTerminalEntry,
  fontSize: number,
  scrollback: number,
  mode: 'light' | 'dark',
): Promise<void> {
  if (entry.term || entry.fallbackPre) return;
  if (entry.visualInitPromise) {
    await entry.visualInitPromise;
    return;
  }
  const initPromise = (async () => {
    const bg = mode === 'dark' ? '#080a0d' : '#0b1220';
    const fg = '#e2e8f0';
    try {
      const { Terminal: XtermTerminal, FitAddon: XtermFitAddon } = await preloadTerminalEngine();
      // Abort cleanly if entry was disposed or already initialized while chunk was loading.
      if (pool.get(entry.hostId) !== entry || entry.term || entry.fallbackPre) {
        return;
      }
      const term = new XtermTerminal({
        fontFamily: '"JetBrains Mono", "Cascadia Code", Consolas, monospace',
        fontSize: fontSize || 12,
        scrollback: scrollback || 5000,
        cursorBlink: true,
        theme: {
          background: bg,
          foreground: fg,
          cursor: '#38bdf8',
        },
      });
      const fitAddon = new XtermFitAddon();
      term.loadAddon(fitAddon);
      entry.innerEl.innerHTML = '';
      term.open(entry.innerEl);
      fitAddon.fit();
      term.attachCustomKeyEventHandler((ev) => {
        if (ev.type !== 'keydown') return true;
        const mod = ev.ctrlKey || ev.metaKey;
        if (mod && ev.shiftKey && ev.key.toLowerCase() === 'c') {
          const sel = term.getSelection();
          if (sel && typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
            void navigator.clipboard.writeText(sel).catch(() => {});
          }
          return false;
        }
        if (mod && ev.shiftKey && ev.key.toLowerCase() === 'v') {
          if (typeof navigator !== 'undefined' && navigator.clipboard?.readText) {
            void navigator.clipboard
              .readText()
              .then((txt) => {
                if (txt) sendInteractiveInput(entry.hostId, txt);
              })
              .catch(() => {});
          }
          return false;
        }
        return true;
      });
      term.onData((data) => {
        sendInteractiveInput(entry.hostId, data);
      });
      if (entry.rawTail) {
        term.write(entry.rawTail);
      }
      entry.term = term;
      entry.fitAddon = fitAddon;
    } catch {
      if (pool.get(entry.hostId) === entry) {
        createFallbackVisual(entry);
      }
    }
  })().finally(() => {
    if (entry.visualInitPromise === initPromise) {
      entry.visualInitPromise = null;
    }
  });
  entry.visualInitPromise = initPromise;
  await initPromise;
}

export function getOrCreateEntry(hostId: string): HostTerminalEntry {
  let entry = pool.get(hostId);
  if (!entry) {
    const innerEl = document.createElement('div');
    innerEl.className = 'h-full w-full min-h-[260px]';
    const rawEntry: HostTerminalEntry = {
      hostId,
      sessionId: '',
      connectToken: 0,
      state: 'idle',
      term: null,
      fitAddon: null,
      visualInitPromise: null,
      innerEl,
      fallbackPre: null,
      ws: null,
      rawTail: '',
      lastSeq: 0,
      lastCols: 0,
      lastRows: 0,
      pendingInput: '',
      inputDrainPromise: null,
      listeners: new Set(),
    };
    const buf = getEntryBuffers(rawEntry);
    Object.defineProperty(rawEntry, 'rawTail', {
      configurable: true,
      enumerable: true,
      get() {
        return materializeRawTail(buf);
      },
      set(val: string) {
        setRawTailValue(buf, val);
      },
    });
    entry = rawEntry;
    pool.set(hostId, entry);
  }
  return entry;
}

export function hasHostTerminalEntry(hostId: string): boolean {
  return pool.has(hostId);
}

export function getHostTerminalSnapshot(hostId: string): {
  state: PtyConnectionState;
  error?: string;
  hasActiveSession: boolean;
} {
  const entry = pool.get(hostId);
  if (!entry) {
    return { state: 'idle', error: undefined, hasActiveSession: false };
  }
  const hasActiveSession =
    entry.state === 'connecting' || (entry.state === 'connected' && Boolean(entry.sessionId));
  return {
    state: entry.state,
    error: entry.error,
    hasActiveSession,
  };
}

export async function attachHostTerminal(
  hostId: string,
  mountEl: HTMLElement,
  opts: {
    fontSize: number;
    scrollback: number;
    mode: 'light' | 'dark';
    forceReconnect?: boolean;
    onState?: (state: PtyConnectionState, error?: string) => void;
    onEngineLoading?: (loading: boolean) => void;
  },
): Promise<() => void> {
  const entry = getOrCreateEntry(hostId);
  if (opts.onState) {
    entry.listeners.add(opts.onState);
  }

  mountEl.innerHTML = '';
  mountEl.appendChild(entry.innerEl);

  if (!entry.term && !entry.fallbackPre) {
    if (hasCanvas2dSupport()) {
      const needsLoad = !isTerminalEngineLoaded();
      if (needsLoad) opts.onEngineLoading?.(true);
      try {
        await ensureTerminalVisual(entry, opts.fontSize, opts.scrollback, opts.mode);
      } finally {
        if (needsLoad) opts.onEngineLoading?.(false);
      }
      if (pool.get(hostId) !== entry) {
        return () => {
          if (opts.onState) {
            entry.listeners.delete(opts.onState);
          }
        };
      }
    } else {
      createFallbackVisual(entry);
    }
  } else if (entry.fitAddon) {
    try {
      entry.fitAddon.fit();
    } catch {
      // ignore initial layout measurement errors
    }
  }

  const cols = entry.term?.cols || 100;
  const rows = entry.term?.rows || 30;

  const shouldConnect =
    entry.state === 'idle' ||
    (entry.state === 'connected' && !entry.sessionId) ||
    (Boolean(opts.forceReconnect) && entry.state !== 'connecting' && entry.state !== 'connected');

  if (shouldConnect) {
    const token = ++entry.connectToken;
    if (entry.sessionId) {
      retireSessionId(entry.sessionId);
    }
    if (entry.ws) {
      try {
        entry.ws.close();
      } catch {
        // ignore
      }
      entry.ws = null;
    }
    entry.sessionId = '';
    entry.pendingInput = '';
    entry.inputDrainPromise = null;
    entry.lastSeq = 0;
    entry.state = 'connecting';
    entry.error = undefined;
    notifyEntry(entry);

    try {
      const snap = await SshApi.openOrAttach(hostId, cols, rows);
      if (pool.get(hostId) !== entry || entry.connectToken !== token) {
        if (snap.sessionId && (pool.get(hostId) !== entry || entry.sessionId !== snap.sessionId)) {
          retireSessionId(snap.sessionId);
          void SshApi.closeSession(snap.sessionId).catch(() => {});
        }
        return () => {
          if (opts.onState) {
            entry.listeners.delete(opts.onState);
          }
        };
      }
      entry.sessionId = snap.sessionId;
      entry.state = (snap.state as PtyConnectionState) || 'connected';
      entry.error = snap.error;
      entry.lastCols = snap.cols || cols;
      entry.lastRows = snap.rows || rows;
      if (
        snap.scrollback &&
        (entry.rawTail === '' || (opts.forceReconnect && !entry.rawTail.endsWith(snap.scrollback)))
      ) {
        appendTextToEntry(entry, snap.scrollback);
      }
      if (snap.seq && snap.seq > entry.lastSeq) {
        entry.lastSeq = snap.seq;
      }
      if (snap.sessionId && entry.state === 'connected') {
        const ws = SshApi.openWebSocket(snap.sessionId);
        if (ws) {
          entry.ws = ws;
          ws.onmessage = (ev) => {
            if (entry.ws !== ws) return;
            try {
              const chunk = JSON.parse(String(ev.data)) as SshStreamChunk;
              handleSshDataFromWsOrEvent(chunk, true);
            } catch {
              // ignore malformed frame
            }
          };
          ws.onclose = () => {
            if (entry.ws === ws) entry.ws = null;
          };
        }
      }
      notifyEntry(entry);
    } catch (err) {
      if (pool.get(hostId) !== entry || entry.connectToken !== token) {
        return () => {
          if (opts.onState) {
            entry.listeners.delete(opts.onState);
          }
        };
      }
      const msg = err instanceof Error ? err.message : String(err);
      entry.sessionId = '';
      entry.pendingInput = '';
      entry.inputDrainPromise = null;
      entry.state = /auth/i.test(msg) ? 'auth_failed' : 'disconnected';
      entry.error = msg;
      notifyEntry(entry);
    }
  } else {
    notifyEntry(entry);
  }

  let ro: ResizeObserver | null = null;
  if (typeof ResizeObserver !== 'undefined') {
    ro = new ResizeObserver(() => {
      scheduleTerminalResize(entry);
    });
    ro.observe(mountEl);
  }

  return () => {
    if (opts.onState) {
      entry.listeners.delete(opts.onState);
    }
    ro?.disconnect();
    flushPendingWrites(entry);
    cancelPendingResize(entry);
  };
}

export function handleSshChunk(chunk: SshStreamChunk): void {
  handleSshDataFromWsOrEvent(chunk, false);
}

export function handleSshDataFromWsOrEvent(chunk: SshStreamChunk, fromWs = false): void {
  if (!chunk || !chunk.hostId) return;
  if (chunk.sessionId && retiredSessionIds.has(chunk.sessionId)) return;

  const entry = pool.get(chunk.hostId);
  if (!entry || !entry.sessionId) return;

  if (chunk.sessionId) {
    if (chunk.sessionId !== entry.sessionId) {
      return;
    }
  } else if (!fromWs) {
    return;
  }

  if (chunk.type === 'data' && chunk.data) {
    if (!fromWs && entry.ws && entry.ws.readyState === WebSocket.OPEN) {
      // WebSocket owns live stream when open; ignore duplicate SSE data
      return;
    }
    if (chunk.seq && chunk.seq > 0) {
      if (chunk.seq <= entry.lastSeq) {
        return;
      }
      entry.lastSeq = chunk.seq;
      appendTextToEntry(entry, chunk.data);
    } else if (
      entry.lastSeq > 0 &&
      (entry.rawTail === chunk.data || entry.rawTail.endsWith(chunk.data))
    ) {
      return;
    } else {
      appendTextToEntry(entry, chunk.data);
    }
  } else if (chunk.type === 'state' && chunk.state) {
    if (!chunk.sessionId && entry.state === 'connected') {
      return;
    }
    const nextState = chunk.state as PtyConnectionState;
    const nextErr = chunk.error;
    const changed = entry.state !== nextState || entry.error !== nextErr;
    entry.state = nextState;
    entry.error = nextErr;
    if (nextState === 'disconnected' || nextState === 'auth_failed') {
      retireSessionId(entry.sessionId);
      entry.sessionId = '';
      entry.pendingInput = '';
      entry.inputDrainPromise = null;
      if (entry.ws) {
        try {
          entry.ws.close();
        } catch {
          // ignore
        }
        entry.ws = null;
      }
    }
    if (changed) {
      notifyEntry(entry);
    }
  }
}

export function resetHostTerminal(hostId: string): void {
  removeHostFromBroadcastGroup(hostId);
  const entry = pool.get(hostId);
  if (!entry) return;
  clearPendingWrites(entry);
  cancelPendingResize(entry);
  entry.connectToken += 1;
  entry.visualInitPromise = null;
  if (entry.sessionId) {
    retireSessionId(entry.sessionId);
  }
  entry.state = 'disconnected';
  entry.sessionId = '';
  entry.pendingInput = '';
  entry.inputDrainPromise = null;
  entry.listeners.clear();
  if (entry.ws) {
    try {
      entry.ws.close();
    } catch {
      // ignore
    }
    entry.ws = null;
  }
  if (entry.term) {
    try {
      entry.term.dispose();
    } catch {
      // ignore
    }
  }
  pool.delete(hostId);
}

export function sendRawInput(hostId: string, data: string): void {
  if (!data) return;
  const entry = pool.get(hostId);
  if (!entry || !entry.sessionId || entry.state !== 'connected') return;

  // Fast path only when WS is OPEN and no prior HTTP fallback drain is in flight.
  if (entry.ws && entry.ws.readyState === WebSocket.OPEN && !entry.inputDrainPromise) {
    try {
      entry.ws.send(JSON.stringify({ type: 'input', data }));
      return;
    } catch {
      if (entry.ws) {
        try {
          entry.ws.close();
        } catch {
          // ignore
        }
        entry.ws = null;
      }
    }
  }

  entry.pendingInput += data;
  if (entry.inputDrainPromise) return;

  const targetSessionId = entry.sessionId;
  let drainPromise: Promise<void> | null = null;
  drainPromise = (async () => {
    try {
      while (entry.pendingInput.length > 0) {
        if (entry.sessionId !== targetSessionId || entry.state !== 'connected') {
          break;
        }
        const chunk = entry.pendingInput;
        entry.pendingInput = '';
        if (entry.ws && entry.ws.readyState === WebSocket.OPEN) {
          try {
            entry.ws.send(JSON.stringify({ type: 'input', data: chunk }));
            continue;
          } catch {
            if (entry.ws) {
              try {
                entry.ws.close();
              } catch {
                // ignore
              }
              entry.ws = null;
            }
          }
        }
        await SshApi.sendInput(targetSessionId, chunk);
      }
    } catch {
      // Swallow stale/disconnected sendInput rejections to prevent uncaught pageerror.
    } finally {
      if (entry.sessionId === targetSessionId) {
        entry.pendingInput = '';
      }
      if (entry.inputDrainPromise === drainPromise) {
        entry.inputDrainPromise = null;
      }
    }
  })();
  entry.inputDrainPromise = drainPromise;
}

export function sendRawInputToHosts(hostIds: string[], data: string): void {
  if (!data) return;
  const unique = Array.from(new Set(hostIds.map((id) => id.trim()).filter(Boolean)));
  for (const id of unique) {
    sendRawInput(id, data);
  }
}

export async function disconnectHostTerminal(hostId: string): Promise<void> {
  removeHostFromBroadcastGroup(hostId);
  const entry = pool.get(hostId);
  if (!entry) return;
  clearPendingWrites(entry);
  cancelPendingResize(entry);
  entry.connectToken += 1;
  const sid = entry.sessionId;
  if (sid) {
    retireSessionId(sid);
  }
  entry.sessionId = '';
  entry.pendingInput = '';
  entry.inputDrainPromise = null;
  entry.state = 'disconnected';
  entry.error = undefined;
  if (entry.ws) {
    try {
      entry.ws.close();
    } catch {
      // ignore
    }
    entry.ws = null;
  }
  // Reclaim xterm scrollback buffer & canvas DOM (~5-15 MB/host) on explicit disconnect while preserving a 4 KB tail for quick AI handoff.
  if (entry.term) {
    try {
      entry.term.dispose();
    } catch {
      // ignore dispose errors
    }
    entry.term = null;
  }
  entry.fitAddon = null;
  entry.fallbackPre = null;
  entry.visualInitPromise = null;
  entry.innerEl.innerHTML = '';
  entry.rawTail = entry.rawTail.slice(-DISCONNECT_TAIL_LIMIT);
  notifyEntry(entry);
  if (sid) {
    try {
      await SshApi.closeSession(sid);
    } catch {
      // ignore stale close
    }
  }
}

export function getSelectionOrTail(hostId: string, maxLines = 30): { text: string; lineCount: number } {
  const entry = pool.get(hostId);
  if (!entry) return { text: '', lineCount: 0 };
  const selected = entry.term?.getSelection()?.trim() ?? '';
  if (selected) {
    return { text: selected, lineCount: selected.split(/\r?\n/).length };
  }
  const lines = entry.rawTail.split(/\r?\n/).filter((l) => l.trim().length > 0);
  const tail = lines.slice(-maxLines).join('\n');
  return { text: tail, lineCount: Math.min(lines.length, maxLines) };
}

function syncTerminalSize(entry: HostTerminalEntry): void {
  if (!entry.fitAddon || !entry.term) return;
  try {
    entry.fitAddon.fit();
    const nextCols = entry.term.cols;
    const nextRows = entry.term.rows;
    if (
      entry.sessionId &&
      entry.state === 'connected' &&
      nextCols > 0 &&
      nextRows > 0 &&
      (nextCols !== entry.lastCols || nextRows !== entry.lastRows)
    ) {
      entry.lastCols = nextCols;
      entry.lastRows = nextRows;
      if (entry.ws && entry.ws.readyState === WebSocket.OPEN) {
        entry.ws.send(JSON.stringify({ type: 'resize', cols: nextCols, rows: nextRows }));
      } else {
        void SshApi.resize(entry.sessionId, nextCols, nextRows).catch(() => {});
      }
    }
  } catch {
    // ignore hidden container fit errors
  }
}

export function fitHostTerminal(hostId: string): void {
  const entry = pool.get(hostId);
  if (!entry) return;
  cancelPendingResize(entry);
  syncTerminalSize(entry);
}

export function updateAllTerminalsTheme(mode: 'light' | 'dark', fontSize: number): void {
  const bg = mode === 'dark' ? '#080a0d' : '#0b1220';
  const nextFontSize = fontSize || 12;
  for (const entry of pool.values()) {
    if (entry.term) {
      const sizeChanged = entry.term.options.fontSize !== nextFontSize;
      entry.term.options.fontSize = nextFontSize;
      entry.term.options.theme = { background: bg, foreground: '#e2e8f0', cursor: '#38bdf8' };
      if (sizeChanged) {
        syncTerminalSize(entry);
      }
    }
  }
}
