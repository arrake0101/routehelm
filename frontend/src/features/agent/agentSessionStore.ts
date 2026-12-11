import * as React from 'react';
import { createContext, useContext, useRef, useSyncExternalStore } from 'react';
import type {
  AgentContextRef,
  AgentSession,
  UIMessage,
} from '@/lib/agent-types';
import type { HostRecord } from '@/lib/bridge';
import type { AgentQueuedPrompt } from './AgentComposer';
import { NEW_CHAT_QUEUE_KEY } from './agentDrawerHelpers';

export type SessionDateGroupKind =
  | 'pinned'
  | 'recent'
  | 'today'
  | 'yesterday'
  | 'date'
  | 'unknown';

export interface SessionDateGroup {
  id: string;
  kind: SessionDateGroupKind;
  dateKey?: string;
  items: AgentSession[];
}

export interface GroupAgentSessionsOptions {
  includeRecent?: boolean;
  includeEmptyPinned?: boolean;
  recentLimit?: number;
}

export const RECENT_SESSION_LIMIT = 3;

export interface TruncatedNoticeState {
  sessionId: string;
  stopReason: string;
}

export interface AgentRescueContext {
  flowSlug: string;
  flowRunId?: string;
  flowStepId?: string;
}

export interface SessionScrollSnapshot {
  scrollTop: number;
  isAtBottom: boolean;
}

export const DRAWER_WIDTH_STORAGE_KEY = 'routehelm.agent.drawerWidthPx';
export const SIDEBAR_COLLAPSED_STORAGE_KEY = 'routehelm.agent.workspaceSidebarCollapsed';
export const COLLAPSED_DATE_GROUPS_STORAGE_KEY = 'routehelm.agent.collapsedDateGroups';
/**
 * Last model the user explicitly picked. Persisted separately from session
 * state because it must survive an app restart: the composer would otherwise
 * open on the routing default every launch and silently discard the user's
 * choice. Only a *manual* selection is stored — falling back to the routing
 * default must not overwrite it.
 */
export const MODEL_SELECTION_STORAGE_KEY = 'routehelm.agent.modelSelection';
export const DEFAULT_DRAWER_WIDTH_PX = 420;
export const MIN_DRAWER_WIDTH_PX = 340;
export const MAX_DRAWER_WIDTH_PX = 680;
const MAX_CACHED_SESSIONS = 24;

export function clampDrawerWidth(px: number): number {
  if (!Number.isFinite(px)) return DEFAULT_DRAWER_WIDTH_PX;
  return Math.max(MIN_DRAWER_WIDTH_PX, Math.min(MAX_DRAWER_WIDTH_PX, Math.round(px)));
}

export function readStoredDrawerWidth(): number {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return DEFAULT_DRAWER_WIDTH_PX;
    const raw = window.localStorage.getItem(DRAWER_WIDTH_STORAGE_KEY);
    if (!raw) return DEFAULT_DRAWER_WIDTH_PX;
    const parsed = Number(raw);
    return Number.isFinite(parsed) && parsed > 0 ? clampDrawerWidth(parsed) : DEFAULT_DRAWER_WIDTH_PX;
  } catch {
    return DEFAULT_DRAWER_WIDTH_PX;
  }
}

export function writeStoredDrawerWidth(px: number): void {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      window.localStorage.setItem(DRAWER_WIDTH_STORAGE_KEY, String(clampDrawerWidth(px)));
    }
  } catch {
  }
}

export function readStoredSidebarCollapsed(): boolean {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return false;
    return window.localStorage.getItem(SIDEBAR_COLLAPSED_STORAGE_KEY) === '1';
  } catch {
    return false;
  }
}

export function writeStoredSidebarCollapsed(collapsed: boolean): void {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      window.localStorage.setItem(SIDEBAR_COLLAPSED_STORAGE_KEY, collapsed ? '1' : '0');
    }
  } catch {
  }
}

export interface StoredModelSelection {
  providerId: string;
  modelId: string;
}

/**
 * Read the persisted manual model selection.
 *
 * Returns null when nothing was ever stored, or when the stored value is not a
 * well-formed {providerId, modelId} pair — a malformed entry must not wedge the
 * composer on a model that cannot resolve.
 */
export function readStoredModelSelection(): StoredModelSelection | null {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return null;
    const raw = window.localStorage.getItem(MODEL_SELECTION_STORAGE_KEY);
    if (!raw) return null;
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null;
    const rec = parsed as Record<string, unknown>;
    const providerId = typeof rec.providerId === 'string' ? rec.providerId.trim() : '';
    const modelId = typeof rec.modelId === 'string' ? rec.modelId.trim() : '';
    if (!providerId || !modelId) return null;
    return { providerId, modelId };
  } catch {
    return null;
  }
}

export function writeStoredModelSelection(selection: StoredModelSelection | null): void {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return;
    if (!selection || !selection.providerId || !selection.modelId) {
      window.localStorage.removeItem(MODEL_SELECTION_STORAGE_KEY);
      return;
    }
    window.localStorage.setItem(
      MODEL_SELECTION_STORAGE_KEY,
      JSON.stringify({ providerId: selection.providerId, modelId: selection.modelId }),
    );
  } catch {
  }
}

export function readStoredCollapsedDateGroups(): Record<string, boolean> {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return {};
    const raw = window.localStorage.getItem(COLLAPSED_DATE_GROUPS_STORAGE_KEY);
    if (!raw) return {};
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const result: Record<string, boolean> = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (k && v === true) {
        result[k] = true;
      }
    }
    return result;
  } catch {
    return {};
  }
}

export function writeStoredCollapsedDateGroups(map: Record<string, boolean>): void {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      const compacted: Record<string, boolean> = {};
      for (const [k, v] of Object.entries(map)) {
        if (k && v) {
          compacted[k] = true;
        }
      }
      window.localStorage.setItem(COLLAPSED_DATE_GROUPS_STORAGE_KEY, JSON.stringify(compacted));
    }
  } catch {
  }
}

export function isImeComposingKeyEvent(
  e: React.KeyboardEvent | KeyboardEvent,
): boolean {
  const native = (e as React.KeyboardEvent).nativeEvent as KeyboardEvent | undefined;
  return Boolean(
    native?.isComposing ||
      (e as KeyboardEvent).isComposing ||
      e.keyCode === 229 ||
      native?.keyCode === 229,
  );
}

function pad2(n: number): string {
  return String(n).padStart(2, '0');
}

export function formatLocalDateKey(d: Date): string {
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
}

function parseSessionDate(s: AgentSession): Date | null {
  const ts = s.updatedAt || s.createdAt;
  if (!ts) return null;
  const parsed = new Date(ts);
  return Number.isNaN(parsed.getTime()) ? null : parsed;
}

export function groupAgentSessions(
  sessions: AgentSession[],
  now: Date = new Date(),
  options: GroupAgentSessionsOptions = {},
): SessionDateGroup[] {
  if (sessions.length === 0) return [];

  const includeRecent = options.includeRecent ?? true;
  const includeEmptyPinned = options.includeEmptyPinned ?? true;
  const recentLimit = Math.max(0, Math.floor(options.recentLimit ?? RECENT_SESSION_LIMIT));

  const pinned: AgentSession[] = [];
  const nonPinned: AgentSession[] = [];
  const today: AgentSession[] = [];
  const yesterday: AgentSession[] = [];
  const byDate = new Map<string, AgentSession[]>();
  const unknown: AgentSession[] = [];

  const todayDateKey = formatLocalDateKey(now);
  const yesterdayDateKey = formatLocalDateKey(
    new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1),
  );

  const sorted = [...sessions].sort((a, b) => {
    const da = parseSessionDate(a);
    const db = parseSessionDate(b);
    if (da && db) {
      const diff = db.getTime() - da.getTime();
      if (diff !== 0) return diff;
    } else if (db) {
      return 1;
    } else if (da) {
      return -1;
    }
    return (b.updatedAt || b.createdAt || '').localeCompare(a.updatedAt || a.createdAt || '');
  });

  for (const s of sorted) {
    if (s.pinned) {
      pinned.push(s);
      continue;
    }
    nonPinned.push(s);
    const parsed = parseSessionDate(s);
    if (!parsed) {
      unknown.push(s);
      continue;
    }
    const dateKey = formatLocalDateKey(parsed);
    if (dateKey >= todayDateKey) {
      today.push(s);
    } else if (dateKey === yesterdayDateKey) {
      yesterday.push(s);
    } else {
      const bucket = byDate.get(dateKey);
      if (bucket) {
        bucket.push(s);
      } else {
        byDate.set(dateKey, [s]);
      }
    }
  }

  const groups: SessionDateGroup[] = [];
  if (pinned.length > 0 || includeEmptyPinned) {
    groups.push({ id: 'pinned', kind: 'pinned', items: pinned });
  }
  if (includeRecent && recentLimit > 0 && nonPinned.length > 0) {
    groups.push({
      id: 'recent',
      kind: 'recent',
      items: nonPinned.slice(0, recentLimit),
    });
  }
  if (today.length > 0) {
    groups.push({ id: todayDateKey, kind: 'today', dateKey: todayDateKey, items: today });
  }
  if (yesterday.length > 0) {
    groups.push({
      id: yesterdayDateKey,
      kind: 'yesterday',
      dateKey: yesterdayDateKey,
      items: yesterday,
    });
  }
  const sortedDates = Array.from(byDate.entries()).sort((a, b) =>
    b[0] > a[0] ? 1 : b[0] < a[0] ? -1 : 0,
  );
  for (const [dateKey, items] of sortedDates) {
    groups.push({ id: dateKey, kind: 'date', dateKey, items });
  }
  if (unknown.length > 0) {
    groups.push({ id: 'unknown', kind: 'unknown', items: unknown });
  }
  return groups;
}

export function formatSessionLocalTime(
  iso: string | undefined,
  now: Date = new Date(),
): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const hhmm = `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
  if (formatLocalDateKey(d) === formatLocalDateKey(now)) {
    return hhmm;
  }
  if (d.getFullYear() === now.getFullYear()) {
    return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${hhmm}`;
  }
  return `${formatLocalDateKey(d)} ${hhmm}`;
}

export function formatSessionTimeInGroup(
  iso: string | undefined,
  groupKind: SessionDateGroupKind,
  now: Date = new Date(),
): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  if (groupKind === 'today' || groupKind === 'yesterday' || groupKind === 'date') {
    return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
  }
  return formatSessionLocalTime(iso, now);
}

export interface AgentSessionStoreState {
  activeSessionId: string;
  loadingSessionId: string;
  messagesBySession: Record<string, UIMessage[]>;
  messagesOrder: string[];
  runningRunsBySession: Record<string, string>;
  allSessions: AgentSession[];
  historySessions: AgentSession[];
  hosts: HostRecord[];
  hostsLoaded: boolean;
  queuesBySession: Record<string, AgentQueuedPrompt[]>;
  pausedQueueSessions: Record<string, boolean>;
  draft: string;
  contextRefs: AgentContextRef[];
  dismissedFocusedHostIds: string[];
  selectedProviderId: string;
  selectedModelId: string;
  hasManualModelOverride: boolean;
  truncatedNoticeBySession: Record<string, TruncatedNoticeState>;
  streamErrorBySession: Record<string, string>;
  rescueContext: AgentRescueContext | null;
  scrollStateBySession: Record<string, SessionScrollSnapshot>;
  drawerWidthPx: number;
  workspaceSidebarCollapsed: boolean;
  collapsedDateGroups: Record<string, boolean>;
  unreadCronCount: number;
}

function createInitialState(): AgentSessionStoreState {
  return {
    activeSessionId: '',
    loadingSessionId: '',
    messagesBySession: {},
    messagesOrder: [],
    runningRunsBySession: {},
    allSessions: [],
    historySessions: [],
    hosts: [],
    hostsLoaded: false,
    queuesBySession: {},
    pausedQueueSessions: {},
    draft: '',
    contextRefs: [],
    dismissedFocusedHostIds: [],
    // Restore the last manual model choice so a restart does not silently fall
    // back to the routing default. A selection with no manual override is a
    // derived routing default and is intentionally not restored.
    ...(() => {
      const stored = readStoredModelSelection();
      return stored
        ? { selectedProviderId: stored.providerId, selectedModelId: stored.modelId, hasManualModelOverride: true }
        : { selectedProviderId: '', selectedModelId: '', hasManualModelOverride: false };
    })(),
    truncatedNoticeBySession: {},
    streamErrorBySession: {},
    rescueContext: null,
    scrollStateBySession: {},
    drawerWidthPx: readStoredDrawerWidth(),
    workspaceSidebarCollapsed: readStoredSidebarCollapsed(),
    collapsedDateGroups: readStoredCollapsedDateGroups(),
    unreadCronCount: 0,
  };
}

export class AgentSessionStore {
  private state: AgentSessionStoreState = createInitialState();
  private listeners = new Set<() => void>();

  getSnapshot = (): AgentSessionStoreState => this.state;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  private emit(): void {
    for (const listener of this.listeners) {
      listener();
    }
  }

  setState(updater: (prev: AgentSessionStoreState) => AgentSessionStoreState): void {
    const next = updater(this.state);
    if (next === this.state) return;
    this.state = next;
    this.emit();
  }

  setActiveSessionId(sid: string): void {
    if (this.state.activeSessionId === sid) return;
    this.setState((prev) => ({ ...prev, activeSessionId: sid }));
  }

  setLoadingSessionId(sid: string): void {
    if (this.state.loadingSessionId === sid) return;
    this.setState((prev) => ({ ...prev, loadingSessionId: sid }));
  }

  setSessionMessages(
    sid: string,
    msgsOrUpdater: UIMessage[] | ((prev: UIMessage[]) => UIMessage[]),
  ): void {
    const key = sid || NEW_CHAT_QUEUE_KEY;
    this.setState((prev) => {
      const existing = prev.messagesBySession[key] ?? [];
      const nextMsgs =
        typeof msgsOrUpdater === 'function' ? msgsOrUpdater(existing) : msgsOrUpdater;
      if (nextMsgs === existing) return prev;
      const nextMap = { ...prev.messagesBySession, [key]: nextMsgs };
      const nextOrder = [key, ...prev.messagesOrder.filter((k) => k !== key)];
      while (nextOrder.length > MAX_CACHED_SESSIONS) {
        const evicted = nextOrder.pop();
        if (
          evicted &&
          evicted !== prev.activeSessionId &&
          evicted !== NEW_CHAT_QUEUE_KEY &&
          !prev.runningRunsBySession[evicted]
        ) {
          delete nextMap[evicted];
        }
      }
      return {
        ...prev,
        messagesBySession: nextMap,
        messagesOrder: nextOrder,
      };
    });
  }

  removeSessionMessages(sid: string): void {
    const key = sid || NEW_CHAT_QUEUE_KEY;
    this.setState((prev) => {
      if (!(key in prev.messagesBySession)) return prev;
      const nextMap = { ...prev.messagesBySession };
      delete nextMap[key];
      return {
        ...prev,
        messagesBySession: nextMap,
        messagesOrder: prev.messagesOrder.filter((k) => k !== key),
      };
    });
  }

  private runGen = 0;

  private runningRunGenBySession: Record<string, number> = {};

  getRunningRunGeneration(): number {
    return this.runGen;
  }

  setSessionRunningRun(sid: string, runId: string): void {
    if (!sid) return;
    this.setState((prev) => {
      const cur = prev.runningRunsBySession[sid] ?? '';
      if (cur === runId) return prev;
      const nextRuns = { ...prev.runningRunsBySession };
      if (runId) {
        nextRuns[sid] = runId;
        this.runningRunGenBySession[sid] = ++this.runGen;
      } else {
        delete nextRuns[sid];
        delete this.runningRunGenBySession[sid];
      }
      const patchSession = (s: AgentSession): AgentSession =>
        s.id === sid ? { ...s, activeRunId: runId || undefined } : s;
      return {
        ...prev,
        runningRunsBySession: nextRuns,
        allSessions: prev.allSessions.map(patchSession),
        historySessions: prev.historySessions.map(patchSession),
      };
    });
  }

  syncRunningRunsFromSessions(sessions: AgentSession[], fetchedAtGen?: number): void {
    this.setState((prev) => {
      const nextRuns = { ...prev.runningRunsBySession };
      let changed = false;
      for (const s of sessions) {
        const backendRun = (s.activeRunId ?? '').trim();
        if (backendRun) {
          if (nextRuns[s.id] !== backendRun) {
            nextRuns[s.id] = backendRun;
            this.runningRunGenBySession[s.id] = ++this.runGen;
            changed = true;
          }
        } else if (nextRuns[s.id]) {
          const updatedGen = this.runningRunGenBySession[s.id] ?? 0;
          if (fetchedAtGen === undefined || updatedGen <= fetchedAtGen) {
            delete nextRuns[s.id];
            delete this.runningRunGenBySession[s.id];
            changed = true;
          }
        }
      }
      if (!changed) return prev;
      const reconcileList = (list: AgentSession[]): AgentSession[] =>
        list.map((s) => {
          const activeRunId = nextRuns[s.id] || undefined;
          return activeRunId !== s.activeRunId ? { ...s, activeRunId } : s;
        });
      return {
        ...prev,
        runningRunsBySession: nextRuns,
        allSessions: reconcileList(prev.allSessions),
        historySessions: reconcileList(prev.historySessions),
      };
    });
  }

  setAllSessions(sessions: AgentSession[], fetchedAtGen?: number): void {
    this.setState((prev) => {
      const nextRuns = { ...prev.runningRunsBySession };
      for (const s of sessions) {
        const rid = (s.activeRunId ?? '').trim();
        if (rid) {
          if (nextRuns[s.id] !== rid) {
            nextRuns[s.id] = rid;
            this.runningRunGenBySession[s.id] = ++this.runGen;
          }
        } else if (nextRuns[s.id]) {
          const updatedGen = this.runningRunGenBySession[s.id] ?? 0;
          if (fetchedAtGen === undefined || updatedGen <= fetchedAtGen) {
            delete nextRuns[s.id];
            delete this.runningRunGenBySession[s.id];
          }
        }
      }
      const enriched = sessions.map((s) => {
        const activeRunId = (s.activeRunId ?? '').trim() || nextRuns[s.id] || undefined;
        return activeRunId !== s.activeRunId ? { ...s, activeRunId } : s;
      });
      const reconciledHistory = prev.historySessions.map((s) => {
        const activeRunId = nextRuns[s.id] || undefined;
        return activeRunId !== s.activeRunId ? { ...s, activeRunId } : s;
      });
      return {
        ...prev,
        allSessions: enriched,
        historySessions: reconciledHistory,
        runningRunsBySession: nextRuns,
      };
    });
  }

  setHistorySessions(sessions: AgentSession[]): void {
    this.setState((prev) => {
      const enriched = sessions.map((s) => {
        const activeRunId = s.activeRunId || prev.runningRunsBySession[s.id] || undefined;
        return activeRunId !== s.activeRunId ? { ...s, activeRunId } : s;
      });
      return { ...prev, historySessions: enriched };
    });
  }

  upsertSessionMeta(session: AgentSession): void {
    this.setState((prev) => {
      const activeRunId = session.activeRunId || prev.runningRunsBySession[session.id] || undefined;
      const merged: AgentSession = activeRunId ? { ...session, activeRunId } : session;
      const upsertList = (list: AgentSession[]): AgentSession[] => {
        const idx = list.findIndex((s) => s.id === merged.id);
        if (idx >= 0) {
          const copy = [...list];
          copy[idx] = { ...copy[idx], ...merged };
          return copy;
        }
        return [merged, ...list];
      };
      return {
        ...prev,
        allSessions: upsertList(prev.allSessions),
        historySessions: prev.historySessions.some((s) => s.id === merged.id)
          ? upsertList(prev.historySessions)
          : prev.historySessions,
      };
    });
  }

  patchSessionMeta(sessionId: string, patch: Partial<AgentSession>): void {
    if (!sessionId) return;
    this.setState((prev) => {
      let changedAll = false;
      const nextAll = prev.allSessions.map((s) => {
        if (s.id !== sessionId) return s;
        changedAll = true;
        return { ...s, ...patch };
      });
      let changedHist = false;
      const nextHist = prev.historySessions.map((s) => {
        if (s.id !== sessionId) return s;
        changedHist = true;
        return { ...s, ...patch };
      });
      if (!changedAll && !changedHist) return prev;
      return {
        ...prev,
        allSessions: changedAll ? nextAll : prev.allSessions,
        historySessions: changedHist ? nextHist : prev.historySessions,
      };
    });
  }

  removeSessionMeta(sessionId: string): void {
    if (!sessionId) return;
    delete this.runningRunGenBySession[sessionId];
    this.setState((prev) => {
      const nextRuns = { ...prev.runningRunsBySession };
      delete nextRuns[sessionId];
      const nextMsgs = { ...prev.messagesBySession };
      delete nextMsgs[sessionId];
      const nextQueues = { ...prev.queuesBySession };
      delete nextQueues[sessionId];
      const nextPaused = { ...prev.pausedQueueSessions };
      delete nextPaused[sessionId];
      const nextTrunc = { ...prev.truncatedNoticeBySession };
      delete nextTrunc[sessionId];
      const nextErr = { ...prev.streamErrorBySession };
      delete nextErr[sessionId];
      const nextScroll = { ...prev.scrollStateBySession };
      delete nextScroll[sessionId];
      return {
        ...prev,
        allSessions: prev.allSessions.filter((s) => s.id !== sessionId),
        historySessions: prev.historySessions.filter((s) => s.id !== sessionId),
        runningRunsBySession: nextRuns,
        messagesBySession: nextMsgs,
        messagesOrder: prev.messagesOrder.filter((k) => k !== sessionId),
        queuesBySession: nextQueues,
        pausedQueueSessions: nextPaused,
        truncatedNoticeBySession: nextTrunc,
        streamErrorBySession: nextErr,
        scrollStateBySession: nextScroll,
      };
    });
  }

  setHosts(hosts: HostRecord[]): void {
    this.setState((prev) => ({ ...prev, hosts, hostsLoaded: true }));
  }

  setQueuesBySession(
    updater:
      | Record<string, AgentQueuedPrompt[]>
      | ((prev: Record<string, AgentQueuedPrompt[]>) => Record<string, AgentQueuedPrompt[]>),
  ): void {
    this.setState((prev) => {
      const next = typeof updater === 'function' ? updater(prev.queuesBySession) : updater;
      if (next === prev.queuesBySession) return prev;
      return { ...prev, queuesBySession: next };
    });
  }

  setPausedQueueSessions(
    updater:
      | Record<string, boolean>
      | ((prev: Record<string, boolean>) => Record<string, boolean>),
  ): void {
    this.setState((prev) => {
      const next = typeof updater === 'function' ? updater(prev.pausedQueueSessions) : updater;
      if (next === prev.pausedQueueSessions) return prev;
      return { ...prev, pausedQueueSessions: next };
    });
  }

  setDraft(draft: string): void {
    if (this.state.draft === draft) return;
    this.setState((prev) => ({ ...prev, draft }));
  }

  setContextRefs(
    updater: AgentContextRef[] | ((prev: AgentContextRef[]) => AgentContextRef[]),
  ): void {
    this.setState((prev) => {
      const next = typeof updater === 'function' ? updater(prev.contextRefs) : updater;
      if (next === prev.contextRefs) return prev;
      return { ...prev, contextRefs: next };
    });
  }

  setDismissedFocusedHostIds(
    updater: string[] | ((prev: string[]) => string[]),
  ): void {
    this.setState((prev) => {
      const next =
        typeof updater === 'function' ? updater(prev.dismissedFocusedHostIds) : updater;
      if (next === prev.dismissedFocusedHostIds) return prev;
      return { ...prev, dismissedFocusedHostIds: next };
    });
  }

  /**
   * Set the composer's model selection.
   *
   * Deliberately does NOT persist: callers include derived routing defaults and
   * per-session restores, neither of which is a user preference. Use
   * {@link rememberModelSelection} for an explicit pick.
   */
  setModelSelection(providerId: string, modelId: string, hasManualModelOverride: boolean): void {
    this.setState((prev) => {
      if (
        prev.selectedProviderId === providerId &&
        prev.selectedModelId === modelId &&
        prev.hasManualModelOverride === hasManualModelOverride
      ) {
        return prev;
      }
      return {
        ...prev,
        selectedProviderId: providerId,
        selectedModelId: modelId,
        hasManualModelOverride,
      };
    });
  }

  /**
   * Record an explicit user pick and make it the value restored on next launch.
   *
   * Only this path writes storage. Browsing an old session or falling back to
   * the routing default must not rewrite the remembered preference, otherwise
   * the "last choice" would drift every time the user reads history.
   */
  rememberModelSelection(providerId: string, modelId: string): void {
    const pid = providerId.trim();
    const mid = modelId.trim();
    if (!pid || !mid) return;
    this.setModelSelection(pid, mid, true);
    writeStoredModelSelection({ providerId: pid, modelId: mid });
  }

  setTruncatedNotice(sessionId: string, notice: TruncatedNoticeState | null): void {
    const key = sessionId || NEW_CHAT_QUEUE_KEY;
    this.setState((prev) => {
      const cur = prev.truncatedNoticeBySession[key];
      if (!notice) {
        if (!cur) return prev;
        const copy = { ...prev.truncatedNoticeBySession };
        delete copy[key];
        return { ...prev, truncatedNoticeBySession: copy };
      }
      if (cur && cur.sessionId === notice.sessionId && cur.stopReason === notice.stopReason) {
        return prev;
      }
      return {
        ...prev,
        truncatedNoticeBySession: { ...prev.truncatedNoticeBySession, [key]: notice },
      };
    });
  }

  setStreamError(sessionId: string, error: string): void {
    const key = sessionId || NEW_CHAT_QUEUE_KEY;
    this.setState((prev) => {
      const cur = prev.streamErrorBySession[key] ?? '';
      if (cur === error) return prev;
      const copy = { ...prev.streamErrorBySession };
      if (error) {
        copy[key] = error;
      } else {
        delete copy[key];
      }
      return { ...prev, streamErrorBySession: copy };
    });
  }

  setRescueContext(ctx: AgentRescueContext | null): void {
    this.setState((prev) => ({ ...prev, rescueContext: ctx }));
  }

  setScrollState(sessionId: string, scrollTop: number, isAtBottom: boolean): void {
    const key = sessionId || NEW_CHAT_QUEUE_KEY;
    const prev = this.state.scrollStateBySession[key];
    if (prev && prev.scrollTop === scrollTop && prev.isAtBottom === isAtBottom) return;
    this.state = {
      ...this.state,
      scrollStateBySession: {
        ...this.state.scrollStateBySession,
        [key]: { scrollTop, isAtBottom },
      },
    };
  }

  setDrawerWidthPx(px: number): void {
    const clamped = clampDrawerWidth(px);
    if (this.state.drawerWidthPx === clamped) return;
    writeStoredDrawerWidth(clamped);
    this.setState((prev) => ({ ...prev, drawerWidthPx: clamped }));
  }

  setWorkspaceSidebarCollapsed(collapsed: boolean): void {
    if (this.state.workspaceSidebarCollapsed === collapsed) return;
    writeStoredSidebarCollapsed(collapsed);
    this.setState((prev) => ({ ...prev, workspaceSidebarCollapsed: collapsed }));
  }

  setDateGroupCollapsed(groupId: string, collapsed: boolean): void {
    if (!groupId) return;
    const cur = Boolean(this.state.collapsedDateGroups[groupId]);
    if (cur === collapsed) return;
    const next = { ...this.state.collapsedDateGroups };
    if (collapsed) {
      next[groupId] = true;
    } else {
      delete next[groupId];
    }
    writeStoredCollapsedDateGroups(next);
    this.setState((prev) => ({ ...prev, collapsedDateGroups: next }));
  }

  toggleDateGroupCollapsed(groupId: string): void {
    if (!groupId) return;
    this.setDateGroupCollapsed(groupId, !this.state.collapsedDateGroups[groupId]);
  }

  setUnreadCronCount(count: number): void {
    if (this.state.unreadCronCount === count) return;
    this.setState((prev) => ({ ...prev, unreadCronCount: count }));
  }

  clearNewChatTransientState(): void {
    this.setState((prev) => {
      const nextQueues = { ...prev.queuesBySession };
      delete nextQueues[NEW_CHAT_QUEUE_KEY];
      const nextPaused = { ...prev.pausedQueueSessions };
      delete nextPaused[NEW_CHAT_QUEUE_KEY];
      const nextTrunc = { ...prev.truncatedNoticeBySession };
      delete nextTrunc[NEW_CHAT_QUEUE_KEY];
      const nextErr = { ...prev.streamErrorBySession };
      delete nextErr[NEW_CHAT_QUEUE_KEY];
      const nextMsgs = { ...prev.messagesBySession };
      delete nextMsgs[NEW_CHAT_QUEUE_KEY];
      return {
        ...prev,
        queuesBySession: nextQueues,
        pausedQueueSessions: nextPaused,
        truncatedNoticeBySession: nextTrunc,
        streamErrorBySession: nextErr,
        messagesBySession: nextMsgs,
      };
    });
  }
}

export function createAgentSessionStore(): AgentSessionStore {
  return new AgentSessionStore();
}

const AgentSessionStoreContext = createContext<AgentSessionStore | null>(null);

export interface AgentSessionStoreProviderProps {
  store?: AgentSessionStore;
  children: React.ReactNode;
}

export function AgentSessionStoreProvider({
  store: propStore,
  children,
}: AgentSessionStoreProviderProps) {
  const parentStore = useContext(AgentSessionStoreContext);
  const localRef = useRef<AgentSessionStore | null>(null);
  if (!propStore && !parentStore && !localRef.current) {
    localRef.current = createAgentSessionStore();
  }
  const value = propStore ?? parentStore ?? localRef.current!;
  return React.createElement(AgentSessionStoreContext.Provider, { value }, children);
}

export function useAgentSessionStore(): AgentSessionStore {
  const ctxStore = useContext(AgentSessionStoreContext);
  const fallbackRef = useRef<AgentSessionStore | null>(null);
  if (!ctxStore && !fallbackRef.current) {
    fallbackRef.current = createAgentSessionStore();
  }
  return ctxStore ?? fallbackRef.current!;
}

export function useAgentStoreSelector<T>(
  store: AgentSessionStore,
  selector: (state: AgentSessionStoreState) => T,
): T {
  return useSyncExternalStore(
    store.subscribe,
    () => selector(store.getSnapshot()),
    () => selector(store.getSnapshot()),
  );
}
