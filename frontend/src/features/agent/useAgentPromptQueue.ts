import type * as React from 'react';
import { useCallback, useRef, useState } from 'react';
import type { AgentContextRef } from '@/lib/agent-types';
import { previewPromptAirlockStandalone } from '@/lib/bridge';
import type { AgentComposerSendOptions, AgentQueuedPrompt } from './AgentComposer';
import { NEW_CHAT_QUEUE_KEY, queueKeyForSession } from './agentDrawerHelpers';

export interface UseAgentPromptQueueParams {
  activeSessionIdRef: React.MutableRefObject<string>;
  streamingRunIdRef: React.MutableRefObject<string>;
  sendingRef: React.MutableRefObject<boolean>;
  onDraftChangeRef: React.MutableRefObject<((draft: string) => void) | undefined>;
  contextRefs: AgentContextRef[];
  setContextRefs: React.Dispatch<React.SetStateAction<AgentContextRef[]>>;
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
  activeSessionIdRef,
  streamingRunIdRef,
  sendingRef,
  onDraftChangeRef,
  contextRefs,
  setContextRefs,
  setPendingSeedCard,
  setComposerFocusTick,
  applyDraftSeed,
  onTriggerSend,
}: UseAgentPromptQueueParams) {
  const [queuesBySession, setQueuesBySession] = useState<Record<string, AgentQueuedPrompt[]>>({});
  const [pausedQueueSessions, setPausedQueueSessions] = useState<Record<string, boolean>>({});
  const queuesBySessionRef = useRef(queuesBySession);
  queuesBySessionRef.current = queuesBySession;

  const updateQueues = useCallback(
    (
      updater: (
        prev: Record<string, AgentQueuedPrompt[]>,
      ) => Record<string, AgentQueuedPrompt[]>,
    ) => {
      const next = updater(queuesBySessionRef.current);
      if (next === queuesBySessionRef.current) return;
      queuesBySessionRef.current = next;
      setQueuesBySession(next);
    },
    [],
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

  const handleQueuePrompt = (draftText: string, opts?: AgentComposerSendOptions) => {
    const trimmed = draftText.trim();
    if (!trimmed) return;
    setPendingSeedCard('');
    onDraftChangeRef.current?.('');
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
    const qKey = queueKeyForSession(activeSessionIdRef.current);
    const snapshotRefs = [...contextRefs];
    const entry: AgentQueuedPrompt = {
      id: `q-${Date.now()}-${Math.random().toString(16).slice(2, 6)}`,
      text: trimmed,
      displayText: maskedDisplay,
      sealSuspicious: opts?.sealSuspicious,
      airlockHits: highHits.length > 0 ? highHits : undefined,
      contextRefs: snapshotRefs,
      createdAt: Date.now(),
    };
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
    const list = queuesBySessionRef.current[qKey] ?? [];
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
      contextRefsOverride: target.contextRefs.length > 0 ? target.contextRefs : undefined,
      interrupt: isCurrentlyRunning,
      sealSuspicious: target.sealSuspicious,
      previewDisplayText: target.displayText,
      previewAirlockHits: target.airlockHits,
    });
  };

  const handleEditQueued = (queueId: string) => {
    const qKey = queueKeyForSession(activeSessionIdRef.current);
    const list = queuesBySessionRef.current[qKey] ?? [];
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
    applyDraftSeed(target.text);
    if (target.contextRefs.length > 0) {
      setContextRefs([...target.contextRefs]);
    }
    setComposerFocusTick((v) => v + 1);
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
    const list = queuesBySessionRef.current[qKey] ?? [];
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
      contextRefsOverride: head.contextRefs.length > 0 ? head.contextRefs : undefined,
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
    handleRemoveQueued,
    handleClearQueue,
    dispatchNextQueuedForSession,
    handleSendNextQueued,
  };
}
