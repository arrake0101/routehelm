import type * as React from 'react';
import { useCallback, useEffect, useRef } from 'react';
import type {
  AgentHITLState,
  AgentSession,
  AgentSessionDetail,
  AgentStreamEvent,
  MagpieStatus,
  ModelsDevCatalog,
  SecretPromptState,
  UIMessage,
  UIMessagePart,
} from '@/lib/agent-types';
import {
  FlowApi,
  HostsApi,
  LogsApi,
  VaultApi,
  type AgentSessionUpdatedPayload,
  type CredentialMeta,
  type HostRecord,
} from '@/lib/bridge';
import { translate } from '@/lib/i18n';
import type { AgentQueuedPrompt } from './AgentComposer';
import type { HitlRiskTier } from './HitlApprovalCard';
import {
  AGENT_DRAWER_SUBSCRIBE_EVENTS,
  applyStreamEventsToMessages,
  hasPendingApprovalOrSecret,
  mergeStreamPart,
  queueKeyForSession,
} from './agentDrawerHelpers';
import type { AgentSessionStore, TruncatedNoticeState } from './agentSessionStore';

export interface UseAgentDrawerSubscriptionsParams {
  store: AgentSessionStore;
  activeSessionIdRef: React.MutableRefObject<string>;
  viewRef: React.MutableRefObject<'chat' | 'history'>;
  messagesRef: React.MutableRefObject<UIMessage[]>;
  queuesBySessionRef: React.MutableRefObject<Record<string, AgentQueuedPrompt[]>>;
  allSessionsRef: React.MutableRefObject<AgentSession[]>;
  editingTitleRef: React.MutableRefObject<boolean>;
  streamingRunIdRef: React.MutableRefObject<string>;
  sendingRef: React.MutableRefObject<boolean>;
  interruptingSendRef: React.MutableRefObject<boolean>;
  pendingNewChatSendRef: React.MutableRefObject<boolean>;
  finishedRunsRef: React.MutableRefObject<Set<string>>;
  hasLoadedHostsRef: React.MutableRefObject<boolean>;
  localeRef: React.MutableRefObject<string>;
  openRef: React.MutableRefObject<boolean>;
  hasExternalCredentialsRef: React.MutableRefObject<boolean>;
  lastMagpieProbeAtRef: React.MutableRefObject<number>;
  dirtyWorkflowsRef: React.MutableRefObject<boolean>;
  dirtySessionsRef: React.MutableRefObject<boolean>;
  dirtyUnreadRef: React.MutableRefObject<boolean>;
  dirtyVaultRef: React.MutableRefObject<boolean>;
  refreshUnreadRef: React.MutableRefObject<() => Promise<void>>;
  refreshSessionsRef: React.MutableRefObject<() => Promise<void>>;
  loadSessionRef: React.MutableRefObject<
    (
      sid: string,
      opts?: { preserveRunningOnSameSession?: boolean; preserveExistingOnError?: boolean },
    ) => Promise<AgentSessionDetail | null>
  >;
  onHostsLoadedRef: React.MutableRefObject<((hosts: HostRecord[]) => void) | undefined>;
  dispatchNextQueuedRef: React.MutableRefObject<((targetSessionId: string) => void) | null>;
  setMessages: (updater: UIMessage[] | ((prev: UIMessage[]) => UIMessage[])) => void;
  setHosts: (hosts: HostRecord[]) => void;
  setLocalCredentials: React.Dispatch<React.SetStateAction<CredentialMeta[]>>;
  setWorkflows: React.Dispatch<React.SetStateAction<Array<{ id: string; name: string }>>>;
  setMagpie: React.Dispatch<React.SetStateAction<MagpieStatus | null>>;
  setCatalog: React.Dispatch<React.SetStateAction<ModelsDevCatalog | null>>;
  setStreamingRunId: React.Dispatch<React.SetStateAction<string>>;
  setSending: React.Dispatch<React.SetStateAction<boolean>>;
  setStreamError: (err: string, targetSessionId?: string) => void;
  setTruncatedNotice: (notice: TruncatedNoticeState | null, targetSessionId?: string) => void;
  setPausedQueueSessions: (
    updater:
      | Record<string, boolean>
      | ((prev: Record<string, boolean>) => Record<string, boolean>),
  ) => void;
  setActiveSessionIdSynced: (nextId: string) => void;
  migrateNewChatQueue: (realSessionId: string) => void;
}

export function useAgentDrawerSubscriptions({
  store,
  activeSessionIdRef,
  viewRef,
  messagesRef,
  queuesBySessionRef,
  allSessionsRef,
  editingTitleRef,
  streamingRunIdRef,
  sendingRef,
  interruptingSendRef,
  pendingNewChatSendRef,
  finishedRunsRef,
  hasLoadedHostsRef,
  localeRef,
  openRef,
  hasExternalCredentialsRef,
  lastMagpieProbeAtRef,
  dirtyWorkflowsRef,
  dirtySessionsRef,
  dirtyUnreadRef,
  dirtyVaultRef,
  refreshUnreadRef,
  refreshSessionsRef,
  loadSessionRef,
  onHostsLoadedRef,
  dispatchNextQueuedRef,
  setMessages,
  setHosts,
  setLocalCredentials,
  setWorkflows,
  setMagpie,
  setCatalog,
  setStreamingRunId,
  setSending,
  setStreamError,
  setTruncatedNotice,
  setPausedQueueSessions,
  setActiveSessionIdSynced,
  migrateNewChatQueue,
}: UseAgentDrawerSubscriptionsParams) {
  const pendingStreamDeltasRef = useRef<AgentStreamEvent[]>([]);
  const streamRafIdRef = useRef<number | null>(null);

  const applyStreamEventsBatch = useCallback(
    (batch: AgentStreamEvent[]) => {
      if (batch.length === 0) return;
      setMessages((prev) => applyStreamEventsToMessages(prev, batch));
    },
    [setMessages],
  );

  const flushPendingStreamDeltas = useCallback(() => {
    if (streamRafIdRef.current !== null && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(streamRafIdRef.current);
      streamRafIdRef.current = null;
    }
    if (pendingStreamDeltasRef.current.length === 0) return;
    const batch = pendingStreamDeltasRef.current;
    pendingStreamDeltasRef.current = [];
    applyStreamEventsBatch(batch);
  }, [applyStreamEventsBatch]);

  const discardPendingStreamDeltas = useCallback(() => {
    if (streamRafIdRef.current !== null && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(streamRafIdRef.current);
      streamRafIdRef.current = null;
    }
    pendingStreamDeltasRef.current = [];
  }, []);

  useEffect(() => {
    const unsub = LogsApi.subscribe(
      (ev, data) => {
        if (ev === 'sse:reconnected') {
          const sid = activeSessionIdRef.current;
          if (sid) {
            void loadSessionRef.current(sid, {
              preserveRunningOnSameSession: true,
              preserveExistingOnError: true,
            });
          }
          return;
        }
        if (ev === 'agent:stream' && data) {
          const se = data as AgentStreamEvent;
          const curSid = activeSessionIdRef.current;
          const curRun = streamingRunIdRef.current;
          const matchesSession = curSid !== '' && se.sessionId === curSid;
          const matchesRun = curRun !== '' && se.runId === curRun;
          const matchesPendingNewSend = curSid === '' && pendingNewChatSendRef.current;
          const wasAlreadyFinished = Boolean(se.runId && finishedRunsRef.current.has(se.runId));

          if (se.sessionId) {
            if (
              (se.eventType === 'start' || se.eventType === 'part') &&
              se.runId &&
              !wasAlreadyFinished
            ) {
              store.setSessionRunningRun(se.sessionId, se.runId);
            } else if (
              se.eventType === 'finish' ||
              se.eventType === 'aborted' ||
              se.eventType === 'error'
            ) {
              if (se.runId) {
                finishedRunsRef.current.add(se.runId);
              }
              const curTracked = store.getSnapshot().runningRunsBySession[se.sessionId];
              if (!se.runId || !curTracked || curTracked === se.runId) {
                store.setSessionRunningRun(se.sessionId, '');
              }
            }
          }

          if (!matchesSession && !matchesRun && !matchesPendingNewSend) {
            if (wasAlreadyFinished) {
              return;
            }
            if (se.sessionId) {
              if (se.eventType === 'part' && se.part) {
                const snap = store.getSnapshot();
                if (se.sessionId in snap.messagesBySession) {
                  store.setSessionMessages(se.sessionId, (prev) =>
                    applyStreamEventsToMessages(prev, [se]),
                  );
                }
              } else if (
                se.eventType === 'finish' ||
                se.eventType === 'aborted' ||
                se.eventType === 'error'
              ) {
                const bgKey = queueKeyForSession(se.sessionId);
                if ((queuesBySessionRef.current[bgKey]?.length ?? 0) > 0) {
                  setPausedQueueSessions((prev) => ({ ...prev, [bgKey]: true }));
                }
                if (se.eventType === 'error') {
                  store.setStreamError(
                    se.sessionId,
                    se.error || translate(localeRef.current, 'core.agent.drawer.execFailed'),
                  );
                }
                if (openRef.current) {
                  void refreshSessionsRef.current();
                } else {
                  dirtySessionsRef.current = true;
                }
              }
            }
            return;
          }

          const isStaleRun = Boolean(
            se.runId && ((curRun !== '' && se.runId !== curRun) || wasAlreadyFinished),
          );
          const awaitingInterruptedNewRun = interruptingSendRef.current && curRun === '';

          if (se.eventType === 'start') {
            if (se.runId && wasAlreadyFinished) {
              return;
            }
            interruptingSendRef.current = false;
            flushPendingStreamDeltas();
            setStreamError('');
            setTruncatedNotice(null);
            if (se.sessionId && curSid === '' && pendingNewChatSendRef.current) {
              pendingNewChatSendRef.current = false;
              const pendingMsgs = store.getSnapshot().messagesBySession[queueKeyForSession('')] ?? [];
              if (pendingMsgs.length > 0 && !(se.sessionId in store.getSnapshot().messagesBySession)) {
                store.setSessionMessages(se.sessionId, pendingMsgs);
              }
              setActiveSessionIdSynced(se.sessionId);
              migrateNewChatQueue(se.sessionId);
            }
            if (se.runId && !finishedRunsRef.current.has(se.runId)) {
              streamingRunIdRef.current = se.runId;
              setStreamingRunId(se.runId);
            }
          } else if (se.eventType === 'part' && se.part) {
            if (isStaleRun || awaitingInterruptedNewRun) {
              return;
            }
            if (se.runId && curRun === '' && !finishedRunsRef.current.has(se.runId) && matchesSession) {
              streamingRunIdRef.current = se.runId;
              setStreamingRunId(se.runId);
            }
            const part = se.part;
            const isBatchableDelta =
              Boolean(se.messageId) && (part.type === 'text' || part.type === 'reasoning');
            if (isBatchableDelta) {
              pendingStreamDeltasRef.current.push(se);
              if (typeof requestAnimationFrame === 'function') {
                if (streamRafIdRef.current === null) {
                  streamRafIdRef.current = requestAnimationFrame(() => {
                    streamRafIdRef.current = null;
                    flushPendingStreamDeltas();
                  });
                }
              } else {
                flushPendingStreamDeltas();
              }
            } else {
              flushPendingStreamDeltas();
              applyStreamEventsBatch([se]);
            }
          } else if (se.eventType === 'finish' || se.eventType === 'aborted') {
            if (isStaleRun || awaitingInterruptedNewRun) {
              if (se.runId) {
                finishedRunsRef.current.add(se.runId);
              }
              return;
            }
            if (se.runId) {
              finishedRunsRef.current.add(se.runId);
            }
            flushPendingStreamDeltas();
            streamingRunIdRef.current = '';
            setStreamingRunId('');
            sendingRef.current = false;
            setSending(false);
            const stopReason = (
              se.stopReason || (se.eventType === 'aborted' ? 'aborted' : 'stop')
            ).toLowerCase();
            const isTruncated = Boolean(
              se.truncated ||
                stopReason === 'length' ||
                stopReason === 'max_tool_rounds' ||
                stopReason === 'tool_loop',
            );
            const isAwaitingUserAction =
              stopReason === 'waiting_hitl' || stopReason === 'awaiting_secret_input';
            const targetSid = se.sessionId || curSid;
            const qKey = queueKeyForSession(targetSid);

            if (isTruncated && targetSid) {
              setTruncatedNotice({ sessionId: targetSid, stopReason }, targetSid);
            } else if (targetSid) {
              setTruncatedNotice(null, targetSid);
            }

            const isSurfaceInteractive = openRef.current && viewRef.current === 'chat';
            const shouldAutoDispatch =
              se.eventType === 'finish' &&
              !isTruncated &&
              !isAwaitingUserAction &&
              stopReason !== 'aborted' &&
              stopReason !== 'error' &&
              isSurfaceInteractive;

            if (!shouldAutoDispatch && (queuesBySessionRef.current[qKey]?.length ?? 0) > 0) {
              setPausedQueueSessions((prev) => ({ ...prev, [qKey]: true }));
            }

            const reloadPromise: Promise<AgentSessionDetail | null> = se.sessionId
              ? (() => {
                  setActiveSessionIdSynced(se.sessionId);
                  return loadSessionRef.current(se.sessionId, {
                    preserveExistingOnError: true,
                  });
                })()
              : Promise.resolve(null);

            if (shouldAutoDispatch && targetSid) {
              void reloadPromise.then((detail) => {
                if (!openRef.current || viewRef.current !== 'chat') {
                  if ((queuesBySessionRef.current[qKey]?.length ?? 0) > 0) {
                    setPausedQueueSessions((prev) => ({ ...prev, [qKey]: true }));
                  }
                  return;
                }
                if (activeSessionIdRef.current !== targetSid) return;
                if (streamingRunIdRef.current || sendingRef.current) return;
                if (detail?.activeRunId && !finishedRunsRef.current.has(detail.activeRunId)) return;
                const checkMsgs = detail ? detail.messages : messagesRef.current;
                if (hasPendingApprovalOrSecret(checkMsgs)) {
                  if ((queuesBySessionRef.current[qKey]?.length ?? 0) > 0) {
                    setPausedQueueSessions((prev) => ({ ...prev, [qKey]: true }));
                  }
                  return;
                }
                if ((queuesBySessionRef.current[qKey]?.length ?? 0) > 0) {
                  dispatchNextQueuedRef.current?.(targetSid);
                }
              });
            }

            if (openRef.current) {
              void refreshSessionsRef.current();
            } else {
              dirtySessionsRef.current = true;
            }
          } else if (se.eventType === 'error') {
            if (isStaleRun || awaitingInterruptedNewRun) {
              if (se.runId) {
                finishedRunsRef.current.add(se.runId);
              }
              return;
            }
            if (se.runId) {
              finishedRunsRef.current.add(se.runId);
            }
            flushPendingStreamDeltas();
            streamingRunIdRef.current = '';
            setStreamingRunId('');
            sendingRef.current = false;
            setSending(false);
            const targetSid = se.sessionId || curSid;
            setStreamError(
              se.error || translate(localeRef.current, 'core.agent.drawer.execFailed'),
              targetSid,
            );
            const qKey = queueKeyForSession(targetSid);
            if ((queuesBySessionRef.current[qKey]?.length ?? 0) > 0) {
              setPausedQueueSessions((prev) => ({ ...prev, [qKey]: true }));
            }
            if (se.sessionId) {
              setActiveSessionIdSynced(se.sessionId);
              void loadSessionRef.current(se.sessionId, {
                preserveExistingOnError: true,
              });
            }
            if (openRef.current) {
              void refreshSessionsRef.current();
            } else {
              dirtySessionsRef.current = true;
            }
          }
        } else if (ev === 'agent:hitl' && data) {
          flushPendingStreamDeltas();
          const hs = data as AgentHITLState & {
            riskTier?: HitlRiskTier;
            riskReason?: string;
            canGrantSessionHost?: boolean;
          };
          setMessages((prev) =>
            prev.map((m) =>
              m.parts.some((p) => p.type === 'approval-request' && p.approvalId === hs.approvalId)
                ? {
                    ...m,
                    parts: m.parts.map((p) =>
                      p.type === 'approval-request' && p.approvalId === hs.approvalId
                        ? ({
                            ...p,
                            approvalStatus: hs.status,
                            editedCommand: hs.editedCommand ?? p.editedCommand,
                            mode: hs.mode ?? p.mode,
                            failPolicy: hs.failPolicy ?? p.failPolicy,
                            matrix: hs.matrix ?? p.matrix,
                            connectorPreview: hs.connectorPreview ?? p.connectorPreview,
                            subscriptionPreview: hs.subscriptionPreview ?? p.subscriptionPreview,
                            ...(hs.riskTier !== undefined ? { riskTier: hs.riskTier } : {}),
                            ...(hs.riskReason !== undefined ? { riskReason: hs.riskReason } : {}),
                            ...(hs.canGrantSessionHost !== undefined
                              ? { canGrantSessionHost: hs.canGrantSessionHost }
                              : {}),
                          } as UIMessagePart)
                        : p,
                    ),
                  }
                : m,
            ),
          );
        } else if (ev === 'agent:secret_prompt' && data && typeof data === 'object') {
          flushPendingStreamDeltas();
          const sp = data as SecretPromptState;
          if (!sp.requestId) return;
          const curSid = activeSessionIdRef.current;
          const curRun = streamingRunIdRef.current;
          const matchesSession = curSid !== '' && sp.sessionId === curSid;
          const matchesRun = curRun !== '' && sp.runId === curRun;
          const matchesPending = curSid === '' && pendingNewChatSendRef.current;
          if (!matchesSession && !matchesRun && !matchesPending) {
            return;
          }
          if (sp.sessionId && curSid === '' && pendingNewChatSendRef.current) {
            pendingNewChatSendRef.current = false;
            setActiveSessionIdSynced(sp.sessionId);
          }
          setMessages((prev) => {
            let found = false;
            const updated = prev.map((m) => {
              if (
                m.parts.some(
                  (p) => p.type === 'secret-input-request' && p.secretPrompt?.requestId === sp.requestId,
                )
              ) {
                found = true;
                return {
                  ...m,
                  parts: m.parts.map((p) =>
                    p.type === 'secret-input-request' && p.secretPrompt?.requestId === sp.requestId
                      ? { ...p, secretPrompt: { ...p.secretPrompt, ...sp } }
                      : p,
                  ),
                };
              }
              return m;
            });
            if (found) return updated;
            const part: UIMessagePart = { type: 'secret-input-request', secretPrompt: sp };
            for (let i = updated.length - 1; i >= 0; i--) {
              if (updated[i].role === 'assistant') {
                const copy = [...updated];
                copy[i] = { ...copy[i], parts: mergeStreamPart(copy[i].parts, part) };
                return copy;
              }
            }
            return [
              ...updated,
              {
                id: `msg-secret-${sp.requestId}`,
                sessionId: sp.sessionId || curSid,
                seq: updated.length + 1,
                role: 'assistant',
                parts: [part],
                plainText: '',
                createdAt: new Date().toISOString(),
              },
            ];
          });
        } else if (ev === 'vault:updated') {
          if (hasExternalCredentialsRef.current) return;
          if (!openRef.current) {
            dirtyVaultRef.current = true;
            return;
          }
          void VaultApi.list().then(setLocalCredentials).catch(() => {});
        } else if (ev === 'vps:updated') {
          if (!openRef.current) return;
          void HostsApi.list()
            .then((list) => {
              hasLoadedHostsRef.current = true;
              setHosts(list);
              onHostsLoadedRef.current?.(list);
            })
            .catch(() => {});
        } else if (ev === 'flow:updated') {
          if (!openRef.current) {
            dirtyWorkflowsRef.current = true;
            return;
          }
          void FlowApi.listFlows()
            .then((flowList) => setWorkflows(flowList.map((f) => ({ id: f.slug, name: f.name }))))
            .catch(() => {});
        } else if (ev === 'agent:session') {
          if (data && typeof data === 'object') {
            const payload = data as { action?: string; sessionId?: string; session?: AgentSession };
            if (payload.action === 'deleted' && payload.sessionId) {
              store.removeSessionMeta(payload.sessionId);
            } else if (payload.session && payload.session.id) {
              store.upsertSessionMeta(payload.session);
            }
          }
          if (!openRef.current) {
            dirtySessionsRef.current = true;
            dirtyUnreadRef.current = true;
            return;
          }
          void refreshSessionsRef.current();
          void refreshUnreadRef.current();
        } else if (ev === 'agent:session_updated' && data && typeof data === 'object') {
          const upd = data as Partial<AgentSessionUpdatedPayload>;
          if (upd.sessionId) {
            const existing = allSessionsRef.current.find((s) => s.id === upd.sessionId);
            const isTitleChange =
              typeof upd.title === 'string' &&
              existing !== undefined &&
              upd.title.trim() !== existing.title.trim();
            if (typeof upd.title === 'string') {
              store.patchSessionMeta(upd.sessionId, {
                title: upd.title,
                ...(upd.updatedAt ? { updatedAt: upd.updatedAt } : {}),
              });
              if (
                !existing &&
                (!editingTitleRef.current || activeSessionIdRef.current !== upd.sessionId)
              ) {
                if (openRef.current) {
                  void refreshSessionsRef.current();
                } else {
                  dirtySessionsRef.current = true;
                }
              }
            }
            if (
              upd.source === 'agent' &&
              !isTitleChange &&
              upd.sessionId === activeSessionIdRef.current &&
              openRef.current &&
              !streamingRunIdRef.current &&
              !sendingRef.current
            ) {
              void loadSessionRef.current(upd.sessionId, {
                preserveRunningOnSameSession: true,
                preserveExistingOnError: true,
              });
            }
          }
        } else if (ev === 'agent:providers' && data && typeof data === 'object') {
          const payload = data as { magpie?: MagpieStatus; catalog?: ModelsDevCatalog };
          if (payload.magpie) {
            lastMagpieProbeAtRef.current = Date.now();
            setMagpie(payload.magpie);
          }
          if (payload.catalog) setCatalog(payload.catalog);
        }
      },
      { events: AGENT_DRAWER_SUBSCRIBE_EVENTS },
    );
    return () => {
      discardPendingStreamDeltas();
      unsub();
    };
  }, [
    activeSessionIdRef,
    allSessionsRef,
    applyStreamEventsBatch,
    dirtySessionsRef,
    dirtyUnreadRef,
    dirtyVaultRef,
    dirtyWorkflowsRef,
    discardPendingStreamDeltas,
    dispatchNextQueuedRef,
    editingTitleRef,
    finishedRunsRef,
    flushPendingStreamDeltas,
    hasExternalCredentialsRef,
    hasLoadedHostsRef,
    interruptingSendRef,
    lastMagpieProbeAtRef,
    loadSessionRef,
    localeRef,
    messagesRef,
    migrateNewChatQueue,
    onHostsLoadedRef,
    openRef,
    pendingNewChatSendRef,
    queuesBySessionRef,
    refreshSessionsRef,
    refreshUnreadRef,
    sendingRef,
    setActiveSessionIdSynced,
    setCatalog,
    setHosts,
    setLocalCredentials,
    setMagpie,
    setMessages,
    setPausedQueueSessions,
    setSending,
    setStreamError,
    setStreamingRunId,
    setTruncatedNotice,
    setWorkflows,
    store,
    streamingRunIdRef,
    viewRef,
  ]);

  return {
    applyStreamEventsBatch,
    flushPendingStreamDeltas,
    discardPendingStreamDeltas,
  };
}
