import { useCallback, useSyncExternalStore } from 'react';
import type { LogEntry } from './bridge';
import type {
  HostTelemetryFrame,
  ProbeHubStatus,
  ProbeTelemetryEvent,
  TelemetrySparklinePoint,
} from './probe-types';

type Listener = () => void;

const MAX_LOG_ENTRIES = 200;
const MAX_SPARKLINE_POINTS = 1440;
const EMPTY_TELEMETRY_MAP: Record<string, HostTelemetryFrame> = {};
const EMPTY_LOGS: LogEntry[] = [];

const noopSubscribe = (): (() => void) => () => {};

function isDocumentHidden(): boolean {
  return typeof document !== 'undefined' && Boolean(document.hidden);
}

// --- Shared visibility suspension for desktop tray-idle zero-CPU ---
let visibilityBound = false;
let logsDirtyWhileHidden = false;
let telemetryAllDirtyWhileHidden = false;
const telemetryHostsDirtyWhileHidden = new Set<string>();
let hubStatusDirtyWhileHidden = false;
let proxyTrafficDirtyWhileHidden = false;

function ensureVisibilityListener(): void {
  if (visibilityBound || typeof document === 'undefined' || typeof document.addEventListener !== 'function') {
    return;
  }
  visibilityBound = true;
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden) {
      flushHiddenRuntimeStores();
    }
  });
}

// --- 1. Live Logs External Store ---
let logsSnapshot: LogEntry[] = EMPTY_LOGS;
const logsListeners = new Set<Listener>();

function emitLogs(): void {
  if (isDocumentHidden()) {
    logsDirtyWhileHidden = true;
    return;
  }
  logsDirtyWhileHidden = false;
  for (const fn of logsListeners) {
    fn();
  }
}

export function getLogsSnapshot(): LogEntry[] {
  return logsSnapshot;
}

export function subscribeLogs(listener: Listener): () => void {
  ensureVisibilityListener();
  logsListeners.add(listener);
  return () => {
    logsListeners.delete(listener);
  };
}

export function setInitialLogs(entries: LogEntry[]): void {
  const next = entries.length > MAX_LOG_ENTRIES ? entries.slice(-MAX_LOG_ENTRIES) : [...entries];
  logsSnapshot = next;
  emitLogs();
}

export function pushLogEntries(batch: LogEntry[]): void {
  if (batch.length === 0) return;
  const merged =
    logsSnapshot.length + batch.length <= MAX_LOG_ENTRIES
      ? [...logsSnapshot, ...batch]
      : [...logsSnapshot, ...batch].slice(-MAX_LOG_ENTRIES);
  logsSnapshot = merged;
  emitLogs();
}

export function useLiveLogs(override?: LogEntry[]): LogEntry[] {
  const subscribed = useSyncExternalStore(
    override !== undefined ? noopSubscribe : subscribeLogs,
    getLogsSnapshot,
    getLogsSnapshot,
  );
  return override !== undefined ? override : subscribed;
}

// --- 2. Probe Hub Status External Store (with structural equality guard) ---
let hubStatusSnapshot: ProbeHubStatus | null = null;
const hubStatusListeners = new Set<Listener>();

export function isSameProbeHubStatus(
  a: ProbeHubStatus | null,
  b: ProbeHubStatus | null,
): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return (
    a.configuredMode === b.configuredMode &&
    a.activeBackend === b.activeBackend &&
    a.activeEndpoint === b.activeEndpoint &&
    a.connectionState === b.connectionState &&
    a.lastPushAt === b.lastPushAt &&
    a.onlineHosts === b.onlineHosts &&
    a.totalHosts === b.totalHosts &&
    a.lastError === b.lastError &&
    a.wsReconnectCount === b.wsReconnectCount &&
    (a.panelUrl ?? '') === (b.panelUrl ?? '') &&
    Boolean(a.hasApiSecret) === Boolean(b.hasApiSecret) &&
    Boolean(a.hasDeployToken) === Boolean(b.hasDeployToken) &&
    (a.protocol ?? '') === (b.protocol ?? '')
  );
}

function emitHubStatus(): void {
  if (isDocumentHidden()) {
    hubStatusDirtyWhileHidden = true;
    return;
  }
  hubStatusDirtyWhileHidden = false;
  for (const fn of hubStatusListeners) {
    fn();
  }
}

export function getProbeHubStatusSnapshot(): ProbeHubStatus | null {
  return hubStatusSnapshot;
}

export function subscribeProbeHubStatus(listener: Listener): () => void {
  ensureVisibilityListener();
  hubStatusListeners.add(listener);
  return () => {
    hubStatusListeners.delete(listener);
  };
}

export function setProbeHubStatus(next: ProbeHubStatus | null, onlyIfUnset = false): void {
  if (onlyIfUnset && hubStatusSnapshot !== null) return;
  if (isSameProbeHubStatus(hubStatusSnapshot, next)) return;
  hubStatusSnapshot = next;
  emitHubStatus();
}

export function useProbeHubStatus(override?: ProbeHubStatus | null): ProbeHubStatus | null {
  const subscribed = useSyncExternalStore(
    override !== undefined ? noopSubscribe : subscribeProbeHubStatus,
    getProbeHubStatusSnapshot,
    getProbeHubStatusSnapshot,
  );
  return override !== undefined ? override : subscribed;
}

// --- 3. Telemetry By Host External Store (full + per-host granularity + delta sparkline merge) ---
const BOGUS_TELEMETRY_HOST_IDS = new Set([
  'stats',
  'regionstats',
  'sysconfig',
  'latestreportupdates',
]);

export function isBogusTelemetryHostId(hostId: string | undefined | null): boolean {
  if (!hostId) return true;
  const trimmed = hostId.trim().toLowerCase();
  return !trimmed || BOGUS_TELEMETRY_HOST_IDS.has(trimmed);
}

let telemetrySnapshot: Record<string, HostTelemetryFrame> = EMPTY_TELEMETRY_MAP;
const telemetryAllListeners = new Set<Listener>();
const telemetryHostListeners = new Map<string, Set<Listener>>();

function mergePointFields(
  base: TelemetrySparklinePoint,
  overlay: TelemetrySparklinePoint,
): TelemetrySparklinePoint {
  return {
    ts: overlay.ts || base.ts,
    CT: overlay.CT > 0 ? overlay.CT : base.CT,
    CU: overlay.CU > 0 ? overlay.CU : base.CU,
    CM: overlay.CM > 0 ? overlay.CM : base.CM,
    cpuPct:
      typeof overlay.cpuPct === 'number' && Number.isFinite(overlay.cpuPct)
        ? overlay.cpuPct
        : base.cpuPct,
    rxBps:
      typeof overlay.rxBps === 'number' && Number.isFinite(overlay.rxBps) && overlay.rxBps > 0
        ? overlay.rxBps
        : base.rxBps ?? overlay.rxBps,
    txBps:
      typeof overlay.txBps === 'number' && Number.isFinite(overlay.txBps) && overlay.txBps > 0
        ? overlay.txBps
        : base.txBps ?? overlay.txBps,
  };
}

function mergeSparklinePoints(
  prevPoints: TelemetrySparklinePoint[] | undefined,
  incomingPoints: TelemetrySparklinePoint[] | undefined,
  isSnapshotInit: boolean,
): TelemetrySparklinePoint[] {
  const prev = Array.isArray(prevPoints) ? prevPoints : [];
  const next = Array.isArray(incomingPoints) ? incomingPoints : [];
  if (next.length === 0) {
    return prev;
  }
  if (prev.length === 0) {
    return next.length > MAX_SPARKLINE_POINTS ? next.slice(-MAX_SPARKLINE_POINTS) : next;
  }
  if (!isSnapshotInit && next.length <= 2) {
    const merged = prev.slice();
    for (const pt of next) {
      const last = merged[merged.length - 1];
      if (last && pt.ts && last.ts === pt.ts) {
        merged[merged.length - 1] = mergePointFields(last, pt);
      } else if (!last || !pt.ts || !last.ts || pt.ts > last.ts) {
        merged.push(pt);
      } else {
        // Out-of-order or duplicate non-tail timestamp: update matching ts or insert chronologically.
        let replaced = false;
        let insertIdx = merged.length;
        for (let i = merged.length - 1; i >= 0; i -= 1) {
          const curTs = merged[i].ts;
          if (curTs === pt.ts) {
            merged[i] = mergePointFields(merged[i], pt);
            replaced = true;
            break;
          }
          if (curTs && curTs < pt.ts) {
            insertIdx = i + 1;
            break;
          }
          insertIdx = i;
        }
        if (!replaced) {
          merged.splice(insertIdx, 0, pt);
        }
      }
    }
    return merged.length > MAX_SPARKLINE_POINTS
      ? merged.slice(-MAX_SPARKLINE_POINTS)
      : merged;
  }

  // Multi-point snapshot_init or reconcile: preserve fresher live WSS points chronologically
  // so 2-second curves never jump backward or reset when a snapshot arrives.
  const byTs = new Map<string, TelemetrySparklinePoint>();
  const untimestamped: TelemetrySparklinePoint[] = [];
  for (const pt of next) {
    if (pt.ts) {
      const existing = byTs.get(pt.ts);
      byTs.set(pt.ts, existing ? mergePointFields(existing, pt) : pt);
    } else {
      untimestamped.push(pt);
    }
  }
  const nextLastTs = next[next.length - 1]?.ts || '';
  for (const pt of prev) {
    if (!pt.ts) continue;
    const existing = byTs.get(pt.ts);
    if (existing) {
      byTs.set(pt.ts, mergePointFields(existing, pt));
    } else if (!nextLastTs || pt.ts > nextLastTs || !isSnapshotInit) {
      byTs.set(pt.ts, pt);
    }
  }
  const combined = Array.from(byTs.values()).sort((a, b) =>
    a.ts < b.ts ? -1 : a.ts > b.ts ? 1 : 0,
  );
  if (untimestamped.length > 0) {
    combined.push(...untimestamped);
  }
  return combined.length > MAX_SPARKLINE_POINTS
    ? combined.slice(-MAX_SPARKLINE_POINTS)
    : combined;
}

function emitTelemetry(changedHostIds: Iterable<string>): void {
  if (isDocumentHidden()) {
    telemetryAllDirtyWhileHidden = true;
    for (const hid of changedHostIds) {
      telemetryHostsDirtyWhileHidden.add(hid);
    }
    return;
  }
  telemetryAllDirtyWhileHidden = false;
  for (const fn of telemetryAllListeners) {
    fn();
  }
  for (const hid of changedHostIds) {
    const set = telemetryHostListeners.get(hid);
    if (!set) continue;
    for (const fn of set) {
      fn();
    }
  }
}

export function getTelemetryByHostSnapshot(): Record<string, HostTelemetryFrame> {
  return telemetrySnapshot;
}

export function getHostTelemetrySnapshot(hostId: string): HostTelemetryFrame | null {
  if (!hostId) return null;
  return telemetrySnapshot[hostId] ?? null;
}

export function subscribeTelemetryByHost(listener: Listener): () => void {
  ensureVisibilityListener();
  telemetryAllListeners.add(listener);
  return () => {
    telemetryAllListeners.delete(listener);
  };
}

export function subscribeHostTelemetry(hostId: string, listener: Listener): () => void {
  if (!hostId) return () => {};
  ensureVisibilityListener();
  let set = telemetryHostListeners.get(hostId);
  if (!set) {
    set = new Set();
    telemetryHostListeners.set(hostId, set);
  }
  set.add(listener);
  return () => {
    set?.delete(listener);
    if (set && set.size === 0) {
      telemetryHostListeners.delete(hostId);
    }
  };
}

export function setInitialTelemetry(frames: HostTelemetryFrame[]): void {
  if (!Array.isArray(frames) || frames.length === 0) return;
  const next: Record<string, HostTelemetryFrame> = { ...telemetrySnapshot };
  const changed: string[] = [];
  for (const frame of frames) {
    if (!frame?.hostId || isBogusTelemetryHostId(frame.hostId)) continue;
    // Do not overwrite fresher live SSE frames with stale initial fetch
    if (!next[frame.hostId]) {
      next[frame.hostId] = frame;
      changed.push(frame.hostId);
    }
  }
  if (changed.length === 0) return;
  telemetrySnapshot = next;
  emitTelemetry(changed);
}

export function applyTelemetryEvent(parsed: ProbeTelemetryEvent): void {
  if (parsed.status) {
    setProbeHubStatus(parsed.status);
  }
  const frames = Array.isArray(parsed.frames) ? parsed.frames : [];
  if (frames.length === 0) return;

  const isSnapshotInit = parsed.eventType === 'snapshot_init';
  const next: Record<string, HostTelemetryFrame> = { ...telemetrySnapshot };
  const changed: string[] = [];

  for (const incoming of frames) {
    if (!incoming?.hostId || isBogusTelemetryHostId(incoming.hostId)) continue;
    const prev = telemetrySnapshot[incoming.hostId];
    const mergedSparkline = mergeSparklinePoints(
      prev?.sparkline,
      incoming.sparkline,
      isSnapshotInit,
    );
    next[incoming.hostId] =
      mergedSparkline === incoming.sparkline
        ? incoming
        : { ...incoming, sparkline: mergedSparkline };
    changed.push(incoming.hostId);
  }

  if (changed.length === 0) return;
  telemetrySnapshot = next;
  emitTelemetry(changed);
}

export function applyTelemetryFramesBatch(
  frames: Iterable<HostTelemetryFrame>,
  isSnapshotInit = false,
): void {
  const next: Record<string, HostTelemetryFrame> = { ...telemetrySnapshot };
  const changed: string[] = [];
  for (const incoming of frames) {
    if (!incoming?.hostId || isBogusTelemetryHostId(incoming.hostId)) continue;
    const prev = next[incoming.hostId];
    const mergedSparkline = mergeSparklinePoints(
      prev?.sparkline,
      incoming.sparkline,
      isSnapshotInit,
    );
    next[incoming.hostId] =
      mergedSparkline === incoming.sparkline
        ? incoming
        : { ...incoming, sparkline: mergedSparkline };
    changed.push(incoming.hostId);
  }
  if (changed.length === 0) return;
  telemetrySnapshot = next;
  emitTelemetry(changed);
}

/**
 * Coalesce multiple ProbeTelemetryEvents received in a single animation frame while
 * preserving exact event ordering (snapshot_init -> telemetry_delta -> host_offline -> status_change)
 * and emitting at most one notification per affected host.
 */
export function applyTelemetryEventsBatch(events: ProbeTelemetryEvent[]): void {
  if (!Array.isArray(events) || events.length === 0) return;
  let lastStatus: ProbeHubStatus | null = null;
  let next: Record<string, HostTelemetryFrame> | null = null;
  const changed = new Set<string>();

  for (const parsed of events) {
    if (!parsed) continue;
    if (parsed.status) {
      lastStatus = parsed.status;
    }
    const frames = Array.isArray(parsed.frames) ? parsed.frames : [];
    if (frames.length === 0) continue;
    const isSnapshotInit = parsed.eventType === 'snapshot_init';
    if (!next) {
      next = { ...telemetrySnapshot };
    }
    for (const incoming of frames) {
      if (!incoming?.hostId || isBogusTelemetryHostId(incoming.hostId)) continue;
      const prev = next[incoming.hostId];
      const mergedSparkline = mergeSparklinePoints(
        prev?.sparkline,
        incoming.sparkline,
        isSnapshotInit,
      );
      next[incoming.hostId] =
        mergedSparkline === incoming.sparkline
          ? incoming
          : { ...incoming, sparkline: mergedSparkline };
      changed.add(incoming.hostId);
    }
  }

  if (lastStatus) {
    setProbeHubStatus(lastStatus);
  }
  if (next && changed.size > 0) {
    telemetrySnapshot = next;
    emitTelemetry(changed);
  }
}

export function useTelemetryByHost(
  override?: Record<string, HostTelemetryFrame>,
): Record<string, HostTelemetryFrame> {
  const subscribed = useSyncExternalStore(
    override !== undefined ? noopSubscribe : subscribeTelemetryByHost,
    getTelemetryByHostSnapshot,
    getTelemetryByHostSnapshot,
  );
  return override !== undefined ? override : subscribed;
}

export function useHostTelemetry(
  hostId: string,
  override?: HostTelemetryFrame | null,
): HostTelemetryFrame | null {
  const subscribe = useCallback(
    (cb: Listener) =>
      override !== undefined ? () => {} : subscribeHostTelemetry(hostId, cb),
    [hostId, override],
  );
  const getSnap = useCallback(
    () => (override !== undefined ? override : getHostTelemetrySnapshot(hostId)),
    [hostId, override],
  );
  return useSyncExternalStore(subscribe, getSnap, getSnap);
}

// --- 4. Local Proxy Traffic Sparkline Ring Buffer (survives ProxyWorkbench unmount) ---
export interface ProxyTrafficHistorySnapshot {
  upHistory: number[];
  downHistory: number[];
  initialized: boolean;
}

const PROXY_HISTORY_LIMIT = 60;
const INITIAL_PROXY_TRAFFIC_HISTORY: ProxyTrafficHistorySnapshot = {
  upHistory: [0, 0],
  downHistory: [0, 0],
  initialized: false,
};

let proxyTrafficSnapshot: ProxyTrafficHistorySnapshot = INITIAL_PROXY_TRAFFIC_HISTORY;
let lastProxyTrafficTimestampMs: number | null = null;
const proxyTrafficListeners = new Set<Listener>();

function seedProxyHistory(currentBps: number): number[] {
  const base = Math.max(0, currentBps);
  if (base === 0) return [0, 0, 0, 0, 0, 0, 0, 0];
  return [0.22, 0.35, 0.28, 0.85, 0.32, 0.48, 0.4, 0.62, 0.55, 0.72, 0.64, 1.0].map((m) =>
    Math.round(base * m),
  );
}

function emitProxyTraffic(): void {
  if (isDocumentHidden()) {
    proxyTrafficDirtyWhileHidden = true;
    return;
  }
  proxyTrafficDirtyWhileHidden = false;
  for (const fn of proxyTrafficListeners) {
    fn();
  }
}

export function getProxyTrafficHistorySnapshot(): ProxyTrafficHistorySnapshot {
  return proxyTrafficSnapshot;
}

export function subscribeProxyTrafficHistory(listener: Listener): () => void {
  ensureVisibilityListener();
  proxyTrafficListeners.add(listener);
  return () => {
    proxyTrafficListeners.delete(listener);
  };
}

export function recordProxyStatusTraffic(upRateBps: number, downRateBps: number): void {
  const up = Math.max(0, Number.isFinite(upRateBps) ? upRateBps : 0);
  const down = Math.max(0, Number.isFinite(downRateBps) ? downRateBps : 0);
  if (!proxyTrafficSnapshot.initialized) {
    if (up === 0 && down === 0) {
      return;
    }
    proxyTrafficSnapshot = {
      upHistory: up > 0 ? seedProxyHistory(up) : [0, 0],
      downHistory: down > 0 ? seedProxyHistory(down) : [0, 0],
      initialized: true,
    };
    emitProxyTraffic();
    return;
  }
  proxyTrafficSnapshot = {
    upHistory: [...proxyTrafficSnapshot.upHistory.slice(-(PROXY_HISTORY_LIMIT - 1)), up],
    downHistory: [...proxyTrafficSnapshot.downHistory.slice(-(PROXY_HISTORY_LIMIT - 1)), down],
    initialized: true,
  };
  emitProxyTraffic();
}

export function pushProxyTrafficSample(
  upRateBps: number,
  downRateBps: number,
  timestampMs?: number,
): void {
  if (typeof timestampMs === 'number' && timestampMs > 0) {
    if (lastProxyTrafficTimestampMs === timestampMs) {
      return;
    }
    lastProxyTrafficTimestampMs = timestampMs;
  }
  const up = Math.max(0, Number.isFinite(upRateBps) ? upRateBps : 0);
  const down = Math.max(0, Number.isFinite(downRateBps) ? downRateBps : 0);
  proxyTrafficSnapshot = {
    upHistory: [...proxyTrafficSnapshot.upHistory.slice(-(PROXY_HISTORY_LIMIT - 1)), up],
    downHistory: [...proxyTrafficSnapshot.downHistory.slice(-(PROXY_HISTORY_LIMIT - 1)), down],
    initialized: true,
  };
  emitProxyTraffic();
}

export function useProxyTrafficHistory(): ProxyTrafficHistorySnapshot {
  return useSyncExternalStore(
    subscribeProxyTrafficHistory,
    getProxyTrafficHistorySnapshot,
    getProxyTrafficHistorySnapshot,
  );
}

/** Flush any updates coalesced while document.hidden === true. */
export function flushHiddenRuntimeStores(): void {
  if (logsDirtyWhileHidden) {
    logsDirtyWhileHidden = false;
    for (const fn of logsListeners) {
      fn();
    }
  }
  if (hubStatusDirtyWhileHidden) {
    hubStatusDirtyWhileHidden = false;
    for (const fn of hubStatusListeners) {
      fn();
    }
  }
  if (proxyTrafficDirtyWhileHidden) {
    proxyTrafficDirtyWhileHidden = false;
    for (const fn of proxyTrafficListeners) {
      fn();
    }
  }
  if (telemetryAllDirtyWhileHidden || telemetryHostsDirtyWhileHidden.size > 0) {
    telemetryAllDirtyWhileHidden = false;
    const hostsToFlush = Array.from(telemetryHostsDirtyWhileHidden);
    telemetryHostsDirtyWhileHidden.clear();
    for (const fn of telemetryAllListeners) {
      fn();
    }
    for (const hid of hostsToFlush) {
      const set = telemetryHostListeners.get(hid);
      if (!set) continue;
      for (const fn of set) {
        fn();
      }
    }
  }
}

/** Reset all external runtime stores (used by tests to avoid cross-test bleed). */
export function resetRuntimeStores(): void {
  logsSnapshot = EMPTY_LOGS;
  hubStatusSnapshot = null;
  telemetrySnapshot = EMPTY_TELEMETRY_MAP;
  proxyTrafficSnapshot = INITIAL_PROXY_TRAFFIC_HISTORY;
  lastProxyTrafficTimestampMs = null;
  logsDirtyWhileHidden = false;
  telemetryAllDirtyWhileHidden = false;
  telemetryHostsDirtyWhileHidden.clear();
  hubStatusDirtyWhileHidden = false;
  proxyTrafficDirtyWhileHidden = false;
}
