import type * as React from 'react';
import { useCallback, useRef } from 'react';
import type { AgentContextRef } from '@/lib/agent-types';
import { previewPromptAirlockStandalone } from '@/lib/bridge';
import type { AgentComposerSendOptions, AgentQueuedPrompt } from './AgentComposer';
import { NEW_CHAT_QUEUE_KEY, queueKeyForSession } from './agentDrawerHelpers';
import { useAgentStoreSelector, type AgentSessionStore } from './agentSessionStore';

export interface UseAgentPromptQueueParams {
  store: AgentSessionStore;
  activeSessionIdRef: React.MutableRefObject<string>;
  streamingRunIdRef: React.MutableRefObject<string>;
  sendingRef: React.MutableRefObject<boolean>;
  onDraftChangeRef: React.MutableRefObject<((draft: string) => void) | undefined>;
  getCurrentDraft: () => string;
  getEffectiveContextRefs: () => AgentContextRef[];
  setContextRefs: (
    updater: AgentContextRef[] | ((prev: AgentContextRef[]) => AgentContextRef[]),
  ) => void;
  setPendingSeedCard: React.Dispatch<React.SetStateAction<string>>;
  setComposerFocusTick: React.Dispatch<React.SetStateAction<number>>;
  applyDraftSeed: (text: string) => void;
  onTriggerSend: (
    overridePrompt?: string,
    opts?: AgentComposerSendOptions & {
      skipUserBubble?: boolean;
      retryFromMessageId?: string;
      contextRefsOverride?: AgentContextRef[];
      interrupt?: boolean;
    },
  ) => void;
}

export function useAgentPromptQueue({
  store,
  activeSessionIdRef,
  streamingRunIdRef,
  sendingRef,
  onDraftChangeRef,
  getCurrentDraft,
  getEffectiveContextRefs,
  setContextRefs,
  setPendingSeedCard,
  setComposerFocusTick,
  applyDraftSeed,
  onTriggerSend,
}: UseAgentPromptQueueParams) {
  const queuesBySession = useAgentStoreSelector(store, (s) => s.queuesBySession);
  const pausedQueueSessions = useAgentStoreSelector(store, (s) => s.pausedQueueSessions);
  const queuesBySessionRef = useRef(queuesBySession);
  queuesBySessionRef.current = queuesBySession;

  const updateQueues = useCallback(
    (
      updater: (
        prev: Record<string, AgentQueuedPrompt[]>,
      ) => Record<string, AgentQueuedPrompt[]>,
    ) => {
      const cur = store.getSnapshot().queuesBySession;
      const next = updater(cur);
      if (next === cur) return;
      queuesBySessionRef.current = next;
      store.setQueuesBySession(next);
    },
    [store],
  );

  const setPausedQueueSessions = useCallback(
    (
      updater:
        | Record<string, boolean>
        | ((prev: Record<string, boolean>) => Record<string, boolean>),
    ) => {
      store.setPausedQueueSessions(updater);
    },
    [store],
  );

  const migrateNewChatQueue = useCallback(
    (realSessionId: string) => {
      if (!realSessionId) return;
      updateQueues((prev) => {
        const pending = prev[NEW_CHAT_QUEUE_KEY];
        if (!pending || pending.length === 0) return prev;
        const existing = prev[realSessionId] ?? [];
        const next = { ...prev, [realSessionId]: [...existing, ...pending] };
        delete next[NEW_CHAT_QUEUE_KEY];
        return next;
      });
    },
    [updateQueues],
  );

  const buildQueueEntry = useCallback(
    (draftText: string, refs: AgentContextRef[], opts?: AgentComposerSendOptions): AgentQueuedPrompt => {
      const trimmed = draftText.trim();
      const baseForMask =
        opts?.previewDisplayText && opts.previewDisplayText !== trimmed
          ? opts.previewDisplayText
          : trimmed;
      const airlock = previewPromptAirlockStandalone(baseForMask, {
        promoteSuspicious: Boolean(opts?.sealSuspicious),
      });
      const maskedDisplay =
        airlock.hasSecrets || baseForMask !== trimmed ? airlock.displayText : undefined;
      const highHits = [
        ...(opts?.previewAirlockHits ?? []),
        ...airlock.hits.filter((h) => h.confidence === 'high'),
      ];
      return {
        id: `q-${Date.now()}-${Math.random().toString(16).slice(2, 6)}`,
        text: trimmed,
        displayText: maskedDisplay,
        sealSuspicious: opts?.sealSuspicious,
        airlockHits: highHits.length > 0 ? highHits : undefined,
        contextRefs: [...refs],
        createdAt: Date.now(),
      };
    },
    [],
  );

  const handleQueuePrompt = (draftText: string, opts?: AgentComposerSendOptions) => {
    const trimmed = draftText.trim();
    if (!trimmed) return;
    setPendingSeedCard('');
    onDraftChangeRef.current?.('');
    const qKey = queueKeyForSession(activeSessionIdRef.current);
    const snapshotRefs = getEffectiveContextRefs();
    const entry = buildQueueEntry(trimmed, snapshotRefs, opts);
    updateQueues((prev) => ({
      ...prev,
      [qKey]: [...(prev[qKey] ?? []), entry],
    }));
    setPausedQueueSessions((prev) => (prev[qKey] ? { ...prev, [qKey]: false } : prev));
  };

  const handleSteerNow = (draftText: string, opts?: AgentComposerSendOptions) => {
    const trimmed = draftText.trim();
    if (!trimmed) return;
    onTriggerSend(trimmed, { ...opts, interrupt: true });
  };

  const handleSendQueuedNow = (queueId: string) => {
    const qKey = queueKeyForSession(activeSessionIdRef.current);
    const list = store.getSnapshot().queuesBySession[qKey] ?? [];
    const target = list.find((item) => item.id === queueId);
    if (!target) return;
    let becameEmpty = false;
    updateQueues((prev) => {
      const cur = prev[qKey] ?? [];
      const next = cur.filter((item) => item.id !== queueId);
      if (next.length === 0) {
        becameEmpty = true;
        const copy = { ...prev };
        delete copy[qKey];
        return copy;
      }
      return { ...prev, [qKey]: next };
    });
    if (becameEmpty) {
      setPausedQueueSessions((prev) => (prev[qKey] ? { ...prev, [qKey]: false } : prev));
    }
    const isCurrentlyRunning = Boolean(streamingRunIdRef.current || sendingRef.current);
    onTriggerSend(target.text, {
      contextRefsOverride: [...target.contextRefs],
      interrupt: isCurrentlyRunning,
      sealSuspicious: target.sealSuspicious,
      previewDisplayText: target.displayText,
      previewAirlockHits: target.airlockHits,
    });
  };

  const handleEditQueued = (queueId: string) => {
    const qKey = queueKeyForSession(activeSessionIdRef.current);
    const list = store.getSnapshot().queuesBySession[qKey] ?? [];
    const targetIdx = list.findIndex((item) => item.id === queueId);
    if (targetIdx < 0) return;
    const target = list[targetIdx];
    const currentDraft = getCurrentDraft().trim();
    const currentRefs = getEffectiveContextRefs();
    let becameEmpty = false;
    updateQueues((prev) => {
      const cur = prev[qKey] ?? [];
      const idx = cur.findIndex((item) => item.id === queueId);
      if (idx < 0) return prev;
      const next = [...cur.slice(0, idx), ...cur.slice(idx + 1)];
      if (currentDraft && currentDraft !== target.text) {
        const preserved = buildQueueEntry(currentDraft, currentRefs);
        next.splice(idx, 0, preserved);
      }
      if (next.length === 0) {
        becameEmpty = true;
        const copy = { ...prev };
        delete copy[qKey];
        return copy;
      }
      return { ...prev, [qKey]: next };
    });
    if (becameEmpty) {
      setPausedQueueSessions((prev) => (prev[qKey] ? { ...prev, [qKey]: false } : prev));
    }
    applyDraftSeed(target.text);
    setContextRefs([...target.contextRefs]);
    setComposerFocusTick((v) => v + 1);
  };

  const handleMoveQueued = (queueId: string, direction: 'up' | 'down') => {
    const qKey = queueKeyForSession(activeSessionIdRef.current);
    updateQueues((prev) => {
      const cur = prev[qKey] ?? [];
      const idx = cur.findIndex((item) => item.id === queueId);
      if (idx < 0) return prev;
      const swapIdx = direction === 'up' ? idx - 1 : idx + 1;
      if (swapIdx < 0 || swapIdx >= cur.length) return prev;
      const next = [...cur];
      const [moved] = next.splice(idx, 1);
      next.splice(swapIdx, 0, moved);
      return { ...prev, [qKey]: next };
    });
  };

  const handleRemoveQueued = (queueId: string) => {
    const qKey = queueKeyForSession(activeSessionIdRef.current);
    let becameEmpty = false;
    updateQueues((prev) => {
      const cur = prev[qKey] ?? [];
      const next = cur.filter((item) => item.id !== queueId);
      if (next.length === 0) {
        becameEmpty = true;
        const copy = { ...prev };
        delete copy[qKey];
        return copy;
      }
      return { ...prev, [qKey]: next };
    });
    if (becameEmpty) {
      setPausedQueueSessions((prev) => (prev[qKey] ? { ...prev, [qKey]: false } : prev));
    }
  };

  const handleClearQueue = () => {
    const qKey = queueKeyForSession(activeSessionIdRef.current);
    updateQueues((prev) => {
      if (!(qKey in prev)) return prev;
      const copy = { ...prev };
      delete copy[qKey];
      return copy;
    });
    setPausedQueueSessions((prev) => (prev[qKey] ? { ...prev, [qKey]: false } : prev));
  };

  const dispatchNextQueuedForSession = (targetSessionId: string) => {
    const qKey = queueKeyForSession(targetSessionId);
    const list = store.getSnapshot().queuesBySession[qKey] ?? [];
    if (list.length === 0) return;
    const [head, ...rest] = list;
    updateQueues((prev) => {
      if (rest.length === 0) {
        const copy = { ...prev };
        delete copy[qKey];
        return copy;
      }
      return { ...prev, [qKey]: rest };
    });
    setPausedQueueSessions((prev) => (prev[qKey] ? { ...prev, [qKey]: false } : prev));
    onTriggerSend(head.text, {
      contextRefsOverride: [...head.contextRefs],
      sealSuspicious: head.sealSuspicious,
      previewDisplayText: head.displayText,
      previewAirlockHits: head.airlockHits,
    });
  };

  const handleSendNextQueued = () => {
    if (streamingRunIdRef.current || sendingRef.current) return;
    dispatchNextQueuedForSession(activeSessionIdRef.current);
  };

  return {
    queuesBySession,
    queuesBySessionRef,
    pausedQueueSessions,
    setPausedQueueSessions,
    updateQueues,
    migrateNewChatQueue,
    handleQueuePrompt,
    handleSteerNow,
    handleSendQueuedNow,
    handleEditQueued,
    handleMoveQueued,
    handleRemoveQueued,
    handleClearQueue,
    dispatchNextQueuedForSession,
    handleSendNextQueued,
  };
}
