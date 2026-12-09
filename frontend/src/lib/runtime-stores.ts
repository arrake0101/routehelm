import { useCallback, useSyncExternalStore } from 'react';
import type { HostRecord, LogEntry } from './bridge';
import type { ProxyRuntimeStatus, ProxyTrafficSample } from './proxy-types';
import type {
  CFPanelServerDTO,
  HostTelemetryFrame,
  MonitorSnapshotDTO,
  ProbeHubStatus,
  ProbeTelemetryEvent,
  TelemetrySparklinePoint,
} from './probe-types';

type Listener = () => void;

const MAX_LOG_ENTRIES = 200;
const MAX_SPARKLINE_POINTS = 1440;
const EMPTY_TELEMETRY_MAP: Record<string, HostTelemetryFrame> = {};
const EMPTY_LOGS: LogEntry[] = [];
const EMPTY_HOSTS: HostRecord[] = [];
const EMPTY_PANEL_SERVERS: CFPanelServerDTO[] = [];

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
let proxyStatusDirtyWhileHidden = false;
let proxyActiveDirtyWhileHidden = false;
let hostsDirtyWhileHidden = false;
let panelServersDirtyWhileHidden = false;
let monitorMetaDirtyWhileHidden = false;
const probeStagesDirtyWhileHidden = new Set<string>();

function syncWindowHiddenAttribute(): void {
  if (typeof document === 'undefined' || !document.documentElement) return;
  if (document.hidden) {
    document.documentElement.setAttribute('data-window-hidden', 'true');
  } else {
    document.documentElement.removeAttribute('data-window-hidden');
  }
}

function ensureVisibilityListener(): void {
  if (visibilityBound || typeof document === 'undefined' || typeof document.addEventListener !== 'function') {
    return;
  }
  visibilityBound = true;
  syncWindowHiddenAttribute();
  document.addEventListener('visibilitychange', () => {
    syncWindowHiddenAttribute();
    if (!document.hidden) {
      flushHiddenRuntimeStores();
    }
  });
}

if (typeof document !== 'undefined') {
  ensureVisibilityListener();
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
const hostLastSeq = new Map<string, number>();
let lastTrackedHubEndpoint = '';
const telemetryAllListeners = new Set<Listener>();
const telemetryHostListeners = new Map<string, Set<Listener>>();

function parseReportedAtMs(raw: string | undefined): number {
  if (!raw) return 0;
  const ms = Date.parse(raw);
  return Number.isFinite(ms) ? ms : 0;
}

function mergeIncomingTelemetryFrame(
  prev: HostTelemetryFrame | undefined,
  incoming: HostTelemetryFrame,
  eventType: ProbeTelemetryEvent['eventType'] | 'snapshot_init' | 'telemetry_delta',
  incomingSeq: number,
): { frame: HostTelemetryFrame; changed: boolean } {
  const isSnapshotInit = eventType === 'snapshot_init';
  const isHistoryBackfill = eventType === 'history_backfill';
  const mergedSparkline = mergeSparklinePoints(
    prev?.sparkline,
    incoming.sparkline,
    isSnapshotInit,
  );

  // Historical backfill must NEVER regress live scalars when a live frame already exists.
  if (isHistoryBackfill && prev) {
    if (mergedSparkline === prev.sparkline) {
      return { frame: prev, changed: false };
    }
    return { frame: { ...prev, sparkline: mergedSparkline }, changed: true };
  }

  const prevSeq = hostLastSeq.get(incoming.hostId) ?? 0;
  let keepPrevScalars = false;
  if (prev) {
    if (incomingSeq > 0 && prevSeq > 0 && incomingSeq < prevSeq) {
      keepPrevScalars = true;
    } else if (incomingSeq === 0 && prev.online && incoming.online) {
      const prevMs = parseReportedAtMs(prev.reportedAt);
      const incMs = parseReportedAtMs(incoming.reportedAt);
      if (prevMs > 0 && incMs > 0 && incMs < prevMs) {
        keepPrevScalars = true;
      }
    }
  }

  if (incomingSeq > prevSeq) {
    hostLastSeq.set(incoming.hostId, incomingSeq);
  }

  if (keepPrevScalars && prev) {
    if (mergedSparkline === prev.sparkline) {
      return { frame: prev, changed: false };
    }
    return { frame: { ...prev, sparkline: mergedSparkline }, changed: true };
  }

  const mergedFrame =
    mergedSparkline === incoming.sparkline
      ? incoming
      : { ...incoming, sparkline: mergedSparkline };
  return { frame: mergedFrame, changed: true };
}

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

export function setInitialTelemetry(frames: HostTelemetryFrame[], seq = 0): void {
  if (!Array.isArray(frames) || frames.length === 0) return;
  const next: Record<string, HostTelemetryFrame> = { ...telemetrySnapshot };
  const changed: string[] = [];
  const validSeq = typeof seq === 'number' && Number.isFinite(seq) && seq > 0 ? seq : 0;
  for (const frame of frames) {
    if (!frame?.hostId || isBogusTelemetryHostId(frame.hostId)) continue;
    // Do not overwrite fresher live SSE frames with stale initial fetch
    if (!next[frame.hostId]) {
      next[frame.hostId] = frame;
      if (validSeq > 0) {
        hostLastSeq.set(frame.hostId, validSeq);
      }
      changed.push(frame.hostId);
    }
  }
  if (changed.length === 0) return;
  telemetrySnapshot = next;
  emitTelemetry(changed);
}

export function applyTelemetryEvent(parsed: ProbeTelemetryEvent): void {
  applyTelemetryEventsBatch([parsed]);
}

export function applyTelemetryFramesBatch(
  frames: Iterable<HostTelemetryFrame>,
  isSnapshotInit = false,
): void {
  const next: Record<string, HostTelemetryFrame> = { ...telemetrySnapshot };
  const changed: string[] = [];
  const eventType = isSnapshotInit ? 'snapshot_init' : 'telemetry_delta';
  for (const incoming of frames) {
    if (!incoming?.hostId || isBogusTelemetryHostId(incoming.hostId)) continue;
    const prev = next[incoming.hostId];
    const res = mergeIncomingTelemetryFrame(prev, incoming, eventType, 0);
    if (res.changed) {
      next[incoming.hostId] = res.frame;
      changed.push(incoming.hostId);
    }
  }
  if (changed.length === 0) return;
  telemetrySnapshot = next;
  emitTelemetry(changed);
}

/**
 * Coalesce multiple ProbeTelemetryEvents received in a single animation frame while
 * preserving exact event ordering (snapshot_init -> telemetry_delta -> host_offline -> status_change),
 * guarding against stale out-of-order sequences/backfills, atomically applying prunedHostIds,
 * updating cached panelServers, and emitting at most one notification per affected host.
 */
export function applyTelemetryEventsBatch(events: ProbeTelemetryEvent[]): void {
  if (!Array.isArray(events) || events.length === 0) return;
  let lastStatus: ProbeHubStatus | null = null;
  let lastPanelServers: CFPanelServerDTO[] | null = null;
  let lastPanelServersUpdatedAt = '';
  let maxEventSeq = 0;
  let next: Record<string, HostTelemetryFrame> | null = null;
  const changed = new Set<string>();

  for (const parsed of events) {
    if (!parsed) continue;
    const evSeq =
      typeof parsed.seq === 'number' && Number.isFinite(parsed.seq) && parsed.seq > 0
        ? parsed.seq
        : 0;
    if (evSeq > maxEventSeq) {
      maxEventSeq = evSeq;
    }
    if (parsed.status) {
      lastStatus = parsed.status;
    }
    if (Array.isArray(parsed.panelServers)) {
      lastPanelServers = parsed.panelServers;
      if (parsed.panelServersUpdatedAt) {
        lastPanelServersUpdatedAt = parsed.panelServersUpdatedAt;
      }
    }

    const prunedIds = Array.isArray(parsed.prunedHostIds) ? parsed.prunedHostIds : [];
    const frames = Array.isArray(parsed.frames) ? parsed.frames : [];
    if (prunedIds.length === 0 && frames.length === 0) continue;

    if (!next) {
      next = { ...telemetrySnapshot };
    }
    for (const pid of prunedIds) {
      if (!pid) continue;
      if (Object.prototype.hasOwnProperty.call(next, pid)) {
        delete next[pid];
        hostLastSeq.delete(pid);
        changed.add(pid);
      }
    }
    for (const incoming of frames) {
      if (!incoming?.hostId || isBogusTelemetryHostId(incoming.hostId)) continue;
      const prev = next[incoming.hostId];
      const res = mergeIncomingTelemetryFrame(prev, incoming, parsed.eventType, evSeq);
      if (res.changed) {
        next[incoming.hostId] = res.frame;
        changed.add(incoming.hostId);
      }
    }
  }

  if (lastStatus) {
    const nextEP = (lastStatus.activeEndpoint || '').trim();
    if (lastTrackedHubEndpoint && nextEP !== lastTrackedHubEndpoint && lastPanelServers === null) {
      setPanelServersSnapshot(EMPTY_PANEL_SERVERS);
    }
    if (nextEP || lastStatus.activeBackend === 'none') {
      lastTrackedHubEndpoint = nextEP;
    }
    setProbeHubStatus(lastStatus);
  }
  if (lastPanelServers !== null) {
    setPanelServersSnapshot(lastPanelServers);
    setMonitorMeta({
      panelServersUpdatedAt: lastPanelServersUpdatedAt || monitorMetaSnapshot.panelServersUpdatedAt,
      panelServersStale: false,
      syncing: lastStatus?.connectionState === 'connecting',
      lastSnapshotSeq: Math.max(monitorMetaSnapshot.lastSnapshotSeq, maxEventSeq),
      hydrated: true,
    });
  } else if (lastStatus) {
    const nextSyncing = lastStatus.connectionState === 'connecting';
    if (
      monitorMetaSnapshot.syncing !== nextSyncing ||
      maxEventSeq > monitorMetaSnapshot.lastSnapshotSeq
    ) {
      setMonitorMeta({
        syncing: nextSyncing,
        lastSnapshotSeq: Math.max(monitorMetaSnapshot.lastSnapshotSeq, maxEventSeq),
      });
    }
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

// --- 5. Hosts Snapshot External Store (survives tab switches for instant 0ms first paint) ---
let hostsSnapshot: HostRecord[] = EMPTY_HOSTS;
let hostsLoaded = false;
const hostsListeners = new Set<Listener>();

function emitHosts(): void {
  if (isDocumentHidden()) {
    hostsDirtyWhileHidden = true;
    return;
  }
  hostsDirtyWhileHidden = false;
  for (const fn of hostsListeners) {
    fn();
  }
}

export function getHostsSnapshot(): HostRecord[] {
  return hostsSnapshot;
}

export function hasHostsSnapshotLoaded(): boolean {
  return hostsLoaded;
}

export function subscribeHosts(listener: Listener): () => void {
  ensureVisibilityListener();
  hostsListeners.add(listener);
  return () => {
    hostsListeners.delete(listener);
  };
}

export function setHostsSnapshot(hosts: HostRecord[]): void {
  hostsSnapshot = Array.isArray(hosts) ? hosts : EMPTY_HOSTS;
  hostsLoaded = true;
  emitHosts();
}

export function useHostsSnapshot(override?: HostRecord[]): HostRecord[] {
  const subscribed = useSyncExternalStore(
    override !== undefined ? noopSubscribe : subscribeHosts,
    getHostsSnapshot,
    getHostsSnapshot,
  );
  return override !== undefined ? override : subscribed;
}

// --- 6. Panel Servers & Monitor Meta External Store (zero-stall Monitor Wall SWR) ---
export interface MonitorStoreMeta {
  panelServersUpdatedAt: string;
  panelServersStale: boolean;
  syncing: boolean;
  activeThemeName: string;
  activeThemeUrl: string;
  siteTitle: string;
  lastSnapshotSeq: number;
  hydrated: boolean;
}

const INITIAL_MONITOR_META: MonitorStoreMeta = {
  panelServersUpdatedAt: '',
  panelServersStale: false,
  syncing: false,
  activeThemeName: '',
  activeThemeUrl: '',
  siteTitle: '',
  lastSnapshotSeq: 0,
  hydrated: false,
};

let panelServersSnapshot: CFPanelServerDTO[] = EMPTY_PANEL_SERVERS;
const panelServersListeners = new Set<Listener>();

let monitorMetaSnapshot: MonitorStoreMeta = { ...INITIAL_MONITOR_META };
const monitorMetaListeners = new Set<Listener>();

function emitPanelServers(): void {
  if (isDocumentHidden()) {
    panelServersDirtyWhileHidden = true;
    return;
  }
  panelServersDirtyWhileHidden = false;
  for (const fn of panelServersListeners) {
    fn();
  }
}

function emitMonitorMeta(): void {
  if (isDocumentHidden()) {
    monitorMetaDirtyWhileHidden = true;
    return;
  }
  monitorMetaDirtyWhileHidden = false;
  for (const fn of monitorMetaListeners) {
    fn();
  }
}

export function getPanelServersSnapshot(): CFPanelServerDTO[] {
  return panelServersSnapshot;
}

export function subscribePanelServers(listener: Listener): () => void {
  ensureVisibilityListener();
  panelServersListeners.add(listener);
  return () => {
    panelServersListeners.delete(listener);
  };
}

export function setPanelServersSnapshot(servers: CFPanelServerDTO[]): void {
  panelServersSnapshot = Array.isArray(servers) ? servers : EMPTY_PANEL_SERVERS;
  emitPanelServers();
}

export function usePanelServers(override?: CFPanelServerDTO[]): CFPanelServerDTO[] {
  const subscribed = useSyncExternalStore(
    override !== undefined ? noopSubscribe : subscribePanelServers,
    getPanelServersSnapshot,
    getPanelServersSnapshot,
  );
  return override !== undefined ? override : subscribed;
}

export function getMonitorMetaSnapshot(): MonitorStoreMeta {
  return monitorMetaSnapshot;
}

export function subscribeMonitorMeta(listener: Listener): () => void {
  ensureVisibilityListener();
  monitorMetaListeners.add(listener);
  return () => {
    monitorMetaListeners.delete(listener);
  };
}

export function setMonitorMeta(patch: Partial<MonitorStoreMeta>): void {
  const next: MonitorStoreMeta = { ...monitorMetaSnapshot, ...patch };
  const uiChanged =
    next.panelServersUpdatedAt !== monitorMetaSnapshot.panelServersUpdatedAt ||
    next.panelServersStale !== monitorMetaSnapshot.panelServersStale ||
    next.syncing !== monitorMetaSnapshot.syncing ||
    next.activeThemeName !== monitorMetaSnapshot.activeThemeName ||
    next.activeThemeUrl !== monitorMetaSnapshot.activeThemeUrl ||
    next.siteTitle !== monitorMetaSnapshot.siteTitle ||
    next.hydrated !== monitorMetaSnapshot.hydrated;
  if (!uiChanged) {
    if (next.lastSnapshotSeq !== monitorMetaSnapshot.lastSnapshotSeq) {
      monitorMetaSnapshot.lastSnapshotSeq = next.lastSnapshotSeq;
    }
    return;
  }
  monitorMetaSnapshot = next;
  emitMonitorMeta();
}

export function useMonitorMeta(override?: MonitorStoreMeta): MonitorStoreMeta {
  const subscribed = useSyncExternalStore(
    override !== undefined ? noopSubscribe : subscribeMonitorMeta,
    getMonitorMetaSnapshot,
    getMonitorMetaSnapshot,
  );
  return override !== undefined ? override : subscribed;
}

/**
 * Atomically hydrate all Monitor Wall stores from a local GetMonitorSnapshot / RefreshMonitor RPC
 * without ever regressing fresher live WebSocket telemetry frames.
 */
export function applyMonitorSnapshot(snap: MonitorSnapshotDTO): void {
  if (!snap) return;
  const nextEP = (snap.status?.activeEndpoint || '').trim();
  const endpointChanged =
    Boolean(lastTrackedHubEndpoint) &&
    nextEP !== lastTrackedHubEndpoint &&
    (Boolean(nextEP) || snap.status?.activeBackend === 'none');
  if (nextEP || snap.status?.activeBackend === 'none') {
    lastTrackedHubEndpoint = nextEP;
  }

  if (snap.status) {
    setProbeHubStatus(snap.status);
  }

  const snapSeq =
    typeof snap.seq === 'number' && Number.isFinite(snap.seq) && snap.seq > 0 ? snap.seq : 0;
  const frames = Array.isArray(snap.frames) ? snap.frames : [];
  if (endpointChanged) {
    const prevIds = Object.keys(telemetrySnapshot);
    const replaced: Record<string, HostTelemetryFrame> = {};
    const changed = new Set<string>(prevIds);
    hostLastSeq.clear();
    for (const f of frames) {
      if (!f?.hostId || isBogusTelemetryHostId(f.hostId)) continue;
      replaced[f.hostId] = f;
      if (snapSeq > 0) {
        hostLastSeq.set(f.hostId, snapSeq);
      }
      changed.add(f.hostId);
    }
    telemetrySnapshot = replaced;
    if (changed.size > 0) {
      emitTelemetry(changed);
    }
  } else if (frames.length > 0) {
    const next: Record<string, HostTelemetryFrame> = { ...telemetrySnapshot };
    const changed: string[] = [];
    for (const incoming of frames) {
      if (!incoming?.hostId || isBogusTelemetryHostId(incoming.hostId)) continue;
      const prev = next[incoming.hostId];
      const res = mergeIncomingTelemetryFrame(prev, incoming, 'snapshot_init', snapSeq);
      if (res.changed) {
        next[incoming.hostId] = res.frame;
        changed.push(incoming.hostId);
      }
    }
    if (changed.length > 0) {
      telemetrySnapshot = next;
      emitTelemetry(changed);
    }
  }

  if (Array.isArray(snap.panelServers)) {
    // Only overwrite non-empty live panel servers with an empty list if the endpoint changed or hub was disabled.
    if (
      snap.panelServers.length > 0 ||
      panelServersSnapshot.length === 0 ||
      endpointChanged ||
      snap.status?.activeBackend === 'none'
    ) {
      setPanelServersSnapshot(snap.panelServers);
    }
  }

  setMonitorMeta({
    panelServersUpdatedAt:
      snap.panelServersUpdatedAt || (endpointChanged ? '' : monitorMetaSnapshot.panelServersUpdatedAt),
    panelServersStale: Boolean(snap.panelServersStale),
    syncing: Boolean(snap.syncing),
    activeThemeName:
      snap.activeThemeName !== undefined
        ? snap.activeThemeName
        : endpointChanged
          ? ''
          : monitorMetaSnapshot.activeThemeName,
    activeThemeUrl:
      snap.activeThemeUrl !== undefined
        ? snap.activeThemeUrl
        : endpointChanged
          ? ''
          : monitorMetaSnapshot.activeThemeUrl,
    siteTitle:
      snap.siteTitle !== undefined
        ? snap.siteTitle
        : endpointChanged
          ? ''
          : monitorMetaSnapshot.siteTitle,
    lastSnapshotSeq: Math.max(monitorMetaSnapshot.lastSnapshotSeq, snapSeq),
    hydrated: true,
  });
}

// --- 7. Host Probe Progressive Stage External Store (per-host granularity, monotonic probeSeq guard) ---
export type HostProbeStage = 'started' | 'direct_and_facts' | 'ip_quality' | 'done';

export interface HostProbeStageState {
  stage: HostProbeStage;
  probing: boolean;
  probeSeq: number;
  updatedAt: number;
}

const probeStageByHost = new Map<string, HostProbeStageState>();
const probeStageHostListeners = new Map<string, Set<Listener>>();

function emitHostProbeStage(hostId: string): void {
  if (isDocumentHidden()) {
    probeStagesDirtyWhileHidden.add(hostId);
    return;
  }
  const set = probeStageHostListeners.get(hostId);
  if (!set) return;
  for (const fn of set) {
    fn();
  }
}

export function getHostProbeStage(hostId: string): HostProbeStageState | null {
  if (!hostId) return null;
  return probeStageByHost.get(hostId) ?? null;
}

export function subscribeHostProbeStage(hostId: string, listener: Listener): () => void {
  if (!hostId) return () => {};
  ensureVisibilityListener();
  let set = probeStageHostListeners.get(hostId);
  if (!set) {
    set = new Set();
    probeStageHostListeners.set(hostId, set);
  }
  set.add(listener);
  return () => {
    set?.delete(listener);
    if (set && set.size === 0) {
      probeStageHostListeners.delete(hostId);
    }
  };
}

export function setHostProbeStage(hostId: string, state: HostProbeStageState): void {
  if (!hostId) return;
  const prev = probeStageByHost.get(hostId);
  if (prev && prev.probeSeq > 0 && state.probeSeq > 0 && state.probeSeq < prev.probeSeq) {
    return;
  }
  if (
    prev &&
    prev.stage === state.stage &&
    prev.probing === state.probing &&
    prev.probeSeq === state.probeSeq &&
    prev.updatedAt === state.updatedAt
  ) {
    return;
  }
  probeStageByHost.set(hostId, state);
  emitHostProbeStage(hostId);
}

export function clearHostProbeStage(hostId: string): void {
  if (!hostId || !probeStageByHost.has(hostId)) return;
  probeStageByHost.delete(hostId);
  emitHostProbeStage(hostId);
}

export function useHostProbeStage(hostId: string): HostProbeStageState | null {
  const subscribe = useCallback(
    (cb: Listener) => subscribeHostProbeStage(hostId, cb),
    [hostId],
  );
  const getSnap = useCallback(() => getHostProbeStage(hostId), [hostId]);
  return useSyncExternalStore(subscribe, getSnap, getSnap);
}

// --- 8. Local Proxy Runtime Status External Store (eliminates 1 Hz root App re-renders) ---
let proxyStatusSnapshot: ProxyRuntimeStatus | null = null;
let proxyActiveSnapshot = false;
const proxyStatusListeners = new Set<Listener>();
const proxyActiveListeners = new Set<Listener>();

function emitProxyStatus(activeChanged: boolean): void {
  if (isDocumentHidden()) {
    proxyStatusDirtyWhileHidden = true;
    if (activeChanged) {
      proxyActiveDirtyWhileHidden = true;
    }
    return;
  }
  proxyStatusDirtyWhileHidden = false;
  for (const fn of proxyStatusListeners) {
    fn();
  }
  if (activeChanged) {
    proxyActiveDirtyWhileHidden = false;
    for (const fn of proxyActiveListeners) {
      fn();
    }
  }
}

export function getProxyStatusSnapshot(): ProxyRuntimeStatus | null {
  return proxyStatusSnapshot;
}

export function getHasProxyActiveSnapshot(): boolean {
  return proxyActiveSnapshot;
}

export function subscribeProxyStatus(listener: Listener): () => void {
  ensureVisibilityListener();
  proxyStatusListeners.add(listener);
  return () => {
    proxyStatusListeners.delete(listener);
  };
}

export function subscribeHasProxyActive(listener: Listener): () => void {
  ensureVisibilityListener();
  proxyActiveListeners.add(listener);
  return () => {
    proxyActiveListeners.delete(listener);
  };
}

export function setProxyStatus(next: ProxyRuntimeStatus | null): void {
  if (next === proxyStatusSnapshot) return;
  const nextActive = Boolean(next?.running);
  const activeChanged = nextActive !== proxyActiveSnapshot;
  proxyStatusSnapshot = next;
  proxyActiveSnapshot = nextActive;
  emitProxyStatus(activeChanged);
}

export function applyProxyTrafficSample(sample: ProxyTrafficSample): void {
  if (!proxyStatusSnapshot) return;
  const nextUpTotal = sample.upTotalBytes ?? proxyStatusSnapshot.upTotalBytes;
  const nextDownTotal = sample.downTotalBytes ?? proxyStatusSnapshot.downTotalBytes;
  if (
    proxyStatusSnapshot.upRateBps === sample.upRateBps &&
    proxyStatusSnapshot.downRateBps === sample.downRateBps &&
    proxyStatusSnapshot.upTotalBytes === nextUpTotal &&
    proxyStatusSnapshot.downTotalBytes === nextDownTotal
  ) {
    return;
  }
  proxyStatusSnapshot = {
    ...proxyStatusSnapshot,
    upRateBps: sample.upRateBps,
    downRateBps: sample.downRateBps,
    upTotalBytes: nextUpTotal,
    downTotalBytes: nextDownTotal,
  };
  emitProxyStatus(false);
}

export function useProxyStatus(
  override?: ProxyRuntimeStatus | null,
): ProxyRuntimeStatus | null {
  const subscribed = useSyncExternalStore(
    override !== undefined ? noopSubscribe : subscribeProxyStatus,
    getProxyStatusSnapshot,
    getProxyStatusSnapshot,
  );
  return override !== undefined ? override : subscribed;
}

export function useHasProxyActive(override?: boolean): boolean {
  const subscribed = useSyncExternalStore(
    override !== undefined ? noopSubscribe : subscribeHasProxyActive,
    getHasProxyActiveSnapshot,
    getHasProxyActiveSnapshot,
  );
  return override !== undefined ? override : subscribed;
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
  if (proxyStatusDirtyWhileHidden) {
    proxyStatusDirtyWhileHidden = false;
    for (const fn of proxyStatusListeners) {
      fn();
    }
  }
  if (proxyActiveDirtyWhileHidden) {
    proxyActiveDirtyWhileHidden = false;
    for (const fn of proxyActiveListeners) {
      fn();
    }
  }
  if (hostsDirtyWhileHidden) {
    hostsDirtyWhileHidden = false;
    for (const fn of hostsListeners) {
      fn();
    }
  }
  if (panelServersDirtyWhileHidden) {
    panelServersDirtyWhileHidden = false;
    for (const fn of panelServersListeners) {
      fn();
    }
  }
  if (monitorMetaDirtyWhileHidden) {
    monitorMetaDirtyWhileHidden = false;
    for (const fn of monitorMetaListeners) {
      fn();
    }
  }
  if (probeStagesDirtyWhileHidden.size > 0) {
    const stagesToFlush = Array.from(probeStagesDirtyWhileHidden);
    probeStagesDirtyWhileHidden.clear();
    for (const hid of stagesToFlush) {
      const set = probeStageHostListeners.get(hid);
      if (!set) continue;
      for (const fn of set) {
        fn();
      }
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
  hostLastSeq.clear();
  lastTrackedHubEndpoint = '';
  proxyTrafficSnapshot = INITIAL_PROXY_TRAFFIC_HISTORY;
  lastProxyTrafficTimestampMs = null;
  proxyStatusSnapshot = null;
  proxyActiveSnapshot = false;
  hostsSnapshot = EMPTY_HOSTS;
  hostsLoaded = false;
  panelServersSnapshot = EMPTY_PANEL_SERVERS;
  monitorMetaSnapshot = { ...INITIAL_MONITOR_META };
  probeStageByHost.clear();
  logsDirtyWhileHidden = false;
  telemetryAllDirtyWhileHidden = false;
  telemetryHostsDirtyWhileHidden.clear();
  hubStatusDirtyWhileHidden = false;
  proxyTrafficDirtyWhileHidden = false;
  proxyStatusDirtyWhileHidden = false;
  proxyActiveDirtyWhileHidden = false;
  hostsDirtyWhileHidden = false;
  panelServersDirtyWhileHidden = false;
  monitorMetaDirtyWhileHidden = false;
  probeStagesDirtyWhileHidden.clear();
  syncWindowHiddenAttribute();
}
