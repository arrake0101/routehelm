import { HistoryIcon, PlusIcon, XIcon } from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Alert, Button } from '@/components/ui';
import { createRouteHelmChatTransport } from '@/lib/agent-transport';
import type {
  AgentContextRef,
  AgentContextSeed,
  AgentHITLState,
  AgentSession,
  AgentSessionCategory,
  AgentStreamEvent,
  MagpieStatus,
  ModelsDevCatalog,
  UIMessage,
  UIMessagePart,
} from '@/lib/agent-types';
import { AgentApi, HostsApi, LogsApi, SettingsApi, WorkflowApi, type HostRecord } from '@/lib/bridge';
import { translate } from '@/lib/i18n';
import type { HITLApprovalCard, Settings } from '@/lib/settings-schema';
import { AgentComposer } from './AgentComposer';
import { AgentHistoryView } from './AgentHistoryView';
import { AgentMessageList } from './AgentMessageList';

export interface AgentDrawerProps {
  open: boolean;
  settings: Settings;
  locale: string;
  contextSeed?: AgentContextSeed | null;
  legacyPromptSeed?: string;
  onClose: () => void;
  onOpenAgentSettings: () => void;
  onJumpToHost?: (hostId: string) => boolean | void;
  onJumpToWorkflow?: (workflowId: string, nodeId?: string) => boolean | void;
  onUnreadCronChange?: (count: number) => void;
  onSettingsHitlRequired?: (card: HITLApprovalCard) => void;
}

export function AgentDrawer({
  open,
  settings,
  locale,
  contextSeed,
  legacyPromptSeed,
  onClose,
  onOpenAgentSettings,
  onJumpToHost,
  onJumpToWorkflow,
  onUnreadCronChange,
  onSettingsHitlRequired,
}: AgentDrawerProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const transport = useMemo(() => createRouteHelmChatTransport(), []);

  const initialPrimary = settings.agent.routing.primary || 'magpie-local';
  const initialModel =
    settings.agent.providers[initialPrimary]?.models?.[0] ||
    (initialPrimary === 'magpie-local' ? 'magpie-default' : '');

  const [view, setView] = useState<'chat' | 'history'>('chat');
  const [sessions, setSessions] = useState<AgentSession[]>([]);
  const [activeSessionId, setActiveSessionId] = useState<string>('');
  const [messages, setMessages] = useState<UIMessage[]>([]);
  const [draft, setDraft] = useState('');
  const [pendingSeedCard, setPendingSeedCard] = useState(legacyPromptSeed || '');
  const [contextRefs, setContextRefs] = useState<AgentContextRef[]>([]);
  const [hosts, setHosts] = useState<HostRecord[]>([]);
  const [workflows, setWorkflows] = useState<Array<{ id: string; name: string }>>([]);
  const [magpie, setMagpie] = useState<MagpieStatus | null>(null);
  const [catalog, setCatalog] = useState<ModelsDevCatalog | null>(null);
  const [selectedProviderId, setSelectedProviderId] = useState(initialPrimary);
  const [selectedModelId, setSelectedModelId] = useState(initialModel);
  const [hasManualModelOverride, setHasManualModelOverride] = useState(false);
  const [streamingRunId, setStreamingRunId] = useState<string>('');
  const [streamError, setStreamError] = useState<string>('');
  const [exportBanner, setExportBanner] = useState<string>('');
  const [unreadCron, setUnreadCron] = useState(0);
  const [historyCategory, setHistoryCategory] = useState<'all' | AgentSessionCategory>('all');
  const [historyQuery, setHistoryQuery] = useState('');
  const [historyShowArchived, setHistoryShowArchived] = useState(false);

  const activeSessionIdRef = useRef(activeSessionId);
  activeSessionIdRef.current = activeSessionId;
  const streamingRunIdRef = useRef(streamingRunId);
  streamingRunIdRef.current = streamingRunId;
  const pendingNewChatSendRef = useRef(false);
  const sendEpochRef = useRef(0);
  const finishedRunsRef = useRef<Set<string>>(new Set());
  const lastAppliedSeedNonceRef = useRef<number | null>(null);
  const localeRef = useRef(locale);
  localeRef.current = locale;

  useEffect(() => {
    if (hasManualModelOverride) return;
    const pid = settings.agent.routing.primary || 'magpie-local';
    const mid =
      settings.agent.providers[pid]?.models?.[0] ||
      (pid === 'magpie-local' ? 'magpie-default' : '');
    setSelectedProviderId(pid);
    setSelectedModelId(mid);
  }, [hasManualModelOverride, settings.agent.routing.primary, settings.agent.providers]);

  const refreshUnread = useCallback(async () => {
    try {
      const n = await AgentApi.unreadCronCount();
      setUnreadCron(n);
      onUnreadCronChange?.(n);
    } catch {
      // ignore
    }
  }, [onUnreadCronChange]);

  const refreshSessions = useCallback(async () => {
    try {
      const list = await AgentApi.listSessions({
        category: historyCategory,
        query: historyQuery,
        onlyArchived: historyShowArchived,
      });
      setSessions(list);
    } catch {
      // ignore
    }
  }, [historyCategory, historyQuery, historyShowArchived]);

  const loadSession = useCallback(async (sid: string) => {
    sendEpochRef.current += 1;
    pendingNewChatSendRef.current = false;
    streamingRunIdRef.current = '';
    setStreamingRunId('');
    const epoch = sendEpochRef.current;
    if (!sid) {
      activeSessionIdRef.current = '';
      setActiveSessionId('');
      setMessages([]);
      return;
    }
    try {
      const detail = await AgentApi.getSession(sid);
      if (epoch !== sendEpochRef.current) return;
      activeSessionIdRef.current = detail.session.id;
      setActiveSessionId(detail.session.id);
      setMessages(detail.messages);
      if (detail.session.unread) {
        await AgentApi.markSessionRead(sid);
        void refreshUnread();
      }
    } catch {
      if (epoch !== sendEpochRef.current) return;
      activeSessionIdRef.current = '';
      setActiveSessionId('');
      setMessages([]);
    }
  }, [refreshUnread]);

  const refreshUnreadRef = useRef(refreshUnread);
  refreshUnreadRef.current = refreshUnread;
  const refreshSessionsRef = useRef(refreshSessions);
  refreshSessionsRef.current = refreshSessions;
  const loadSessionRef = useRef(loadSession);
  loadSessionRef.current = loadSession;

  // Discovery effect: decoupled from history filter/search state
  useEffect(() => {
    if (!open) return;
    void (async () => {
      try {
        const [hostList, mp, cat, wfList] = await Promise.all([
          HostsApi.list(),
          AgentApi.probeMagpie(),
          AgentApi.listCatalogProviders(),
          WorkflowApi.listWorkflows().catch(() => []),
        ]);
        setHosts(hostList);
        setWorkflows(wfList.map((w) => ({ id: w.id, name: w.name })));
        setMagpie(mp);
        setCatalog(cat);
      } catch {
        // ignore transient discovery failure
      }
      await refreshUnreadRef.current();
    })();
  }, [open]);

  // History list effect: runs when drawer opens or history filters change without touching hosts/view
  useEffect(() => {
    if (!open) return;
    void refreshSessions();
  }, [open, refreshSessions]);

  // Reset to Chat view whenever the drawer closes so re-opening via Ctrl+J always lands on Chat
  useEffect(() => {
    if (!open) {
      setView('chat');
    }
  }, [open]);

  // Apply incoming M2 context seeds (SSH/SFTP/VPS tree/LogBar)
  useEffect(() => {
    if (legacyPromptSeed) {
      setPendingSeedCard(legacyPromptSeed);
      setDraft(legacyPromptSeed);
    }
  }, [legacyPromptSeed]);

  useLayoutEffect(() => {
    if (!contextSeed) return;
    if (lastAppliedSeedNonceRef.current === contextSeed.nonce) return;
    lastAppliedSeedNonceRef.current = contextSeed.nonce;
    setView('chat');
    if (contextSeed.prompt) {
      setPendingSeedCard(contextSeed.prompt);
      setDraft(contextSeed.prompt);
    }
    if (contextSeed.contextRefs.length > 0 || contextSeed.hostIds.length > 0) {
      setContextRefs((prev) => {
        const map = new Map(prev.map((r) => [r.id, r]));
        for (const r of contextSeed.contextRefs) {
          map.set(r.id, r);
        }
        for (const hid of contextSeed.hostIds) {
          const id = `host:${hid}`;
          if (!map.has(id)) {
            const hName = hosts.find((h) => h.id === hid)?.name ?? hid;
            map.set(id, { type: 'host', id, label: hName, hostId: hid });
          }
        }
        return Array.from(map.values());
      });
    }
  }, [contextSeed, hosts]);

  // Enrich existing host capsule labels asynchronously when hosts list resolves, without clobbering view/draft
  useEffect(() => {
    if (hosts.length === 0) return;
    setContextRefs((prev) => {
      let changed = false;
      const next = prev.map((r) => {
        if (r.type === 'host' && r.hostId) {
          const match = hosts.find((h) => h.id === r.hostId);
          if (match && match.name && match.name !== r.label) {
            changed = true;
            return { ...r, label: match.name };
          }
        }
        return r;
      });
      return changed ? next : prev;
    });
  }, [hosts]);

  // Subscribe once to real-time agent:* events so activeSessionId changes never tear down SSE EventSource
  useEffect(() => {
    const unsub = LogsApi.subscribe((ev, data) => {
      if (ev === 'agent:stream' && data) {
        const se = data as AgentStreamEvent;
        const curSid = activeSessionIdRef.current;
        const curRun = streamingRunIdRef.current;
        const matchesSession = curSid !== '' && se.sessionId === curSid;
        const matchesRun = curRun !== '' && se.runId === curRun;
        const matchesPendingNewSend = curSid === '' && pendingNewChatSendRef.current;
        if (!matchesSession && !matchesRun && !matchesPendingNewSend) {
          return;
        }
        if (se.eventType === 'start') {
          setStreamError('');
          if (se.sessionId && curSid === '' && pendingNewChatSendRef.current) {
            pendingNewChatSendRef.current = false;
            activeSessionIdRef.current = se.sessionId;
            setActiveSessionId(se.sessionId);
          }
          if (se.runId && !finishedRunsRef.current.has(se.runId)) {
            streamingRunIdRef.current = se.runId;
            setStreamingRunId(se.runId);
          }
        } else if (se.eventType === 'part' && se.part) {
          const part = se.part;
          if (!se.messageId) {
            if (part.type === 'data-progress') {
              setMessages((prev) => {
                for (let i = prev.length - 1; i >= 0; i--) {
                  if (prev[i].role === 'assistant') {
                    const copy = [...prev];
                    copy[i] = { ...prev[i], parts: mergeStreamPart(prev[i].parts, part) };
                    return copy;
                  }
                }
                return prev;
              });
            }
            return;
          }
          setMessages((prev) => {
            const idx = prev.findIndex((m) => m.id === se.messageId);
            if (idx < 0) {
              const nextMsg: UIMessage = {
                id: se.messageId,
                sessionId: se.sessionId,
                seq: prev.length + 1,
                role: 'assistant',
                parts: [part],
                plainText: part.type === 'text' ? part.text ?? '' : '',
                providerId: se.providerId,
                modelId: se.modelId,
                createdAt: new Date().toISOString(),
              };
              return [...prev, nextMsg];
            }
            const cur = prev[idx];
            const nextParts = mergeStreamPart(cur.parts, part);
            const nextText =
              part.type === 'text' && part.text ? cur.plainText + part.text : cur.plainText;
            const copy = [...prev];
            copy[idx] = { ...cur, parts: nextParts, plainText: nextText };
            return copy;
          });
        } else if (se.eventType === 'finish' || se.eventType === 'aborted') {
          if (se.runId) {
            finishedRunsRef.current.add(se.runId);
          }
          streamingRunIdRef.current = '';
          setStreamingRunId('');
          if (se.sessionId) {
            activeSessionIdRef.current = se.sessionId;
            setActiveSessionId(se.sessionId);
            void loadSessionRef.current(se.sessionId);
          }
          void refreshSessionsRef.current();
        } else if (se.eventType === 'error') {
          if (se.runId) {
            finishedRunsRef.current.add(se.runId);
          }
          streamingRunIdRef.current = '';
          setStreamingRunId('');
          setStreamError(se.error || translate(localeRef.current, 'core.agent.drawer.execFailed'));
          if (se.sessionId) {
            activeSessionIdRef.current = se.sessionId;
            setActiveSessionId(se.sessionId);
            void loadSessionRef.current(se.sessionId);
          }
          void refreshSessionsRef.current();
        }
      } else if (ev === 'agent:hitl' && data) {
        const hs = data as AgentHITLState;
        setMessages((prev) =>
          prev.map((m) => ({
            ...m,
            parts: m.parts.map((p) =>
              p.type === 'approval-request' && p.approvalId === hs.approvalId
                ? {
                    ...p,
                    approvalStatus: hs.status,
                    editedCommand: hs.editedCommand ?? p.editedCommand,
                    mode: hs.mode ?? p.mode,
                    failPolicy: hs.failPolicy ?? p.failPolicy,
                    matrix: hs.matrix ?? p.matrix,
                  }
                : p,
            ),
          })),
        );
      } else if (ev === 'agent:session') {
        void refreshSessionsRef.current();
        void refreshUnreadRef.current();
      } else if (ev === 'agent:providers' && data && typeof data === 'object') {
        const payload = data as { magpie?: MagpieStatus; catalog?: ModelsDevCatalog };
        if (payload.magpie) setMagpie(payload.magpie);
        if (payload.catalog) setCatalog(payload.catalog);
      }
    });
    return unsub;
  }, []);

  if (!open) return <></>;

  const activeSession = sessions.find((s) => s.id === activeSessionId);
  const headerTitle = activeSession?.title || t('core.agent.drawer.title');

  const handleSend = async (
    overridePrompt?: string,
    opts?: { skipUserBubble?: boolean; retryFromMessageId?: string; contextRefsOverride?: AgentContextRef[] },
  ) => {
    const text = (overridePrompt ?? draft).trim();
    if (!text) return;
    setStreamError('');
    setPendingSeedCard('');
    if (!overridePrompt) setDraft('');

    const effectiveRefs = opts?.contextRefsOverride ?? contextRefs;
    const hostIds = effectiveRefs.map((r) => r.hostId).filter((v): v is string => Boolean(v));
    const tempUserId = `optimistic-user-${Date.now()}-${Math.random().toString(16).slice(2, 6)}`;
    if (!opts?.skipUserBubble) {
      const optimisticUser: UIMessage = {
        id: tempUserId,
        sessionId: activeSessionIdRef.current || '',
        seq: messages.length + 1,
        role: 'user',
        parts: [{ type: 'text', text }],
        plainText: text,
        contextRefs: effectiveRefs.length > 0 ? effectiveRefs : undefined,
        createdAt: new Date().toISOString(),
      };
      setMessages((prev) => [...prev, optimisticUser]);
    }

    const wasEmptySession = activeSessionIdRef.current === '';
    if (wasEmptySession) {
      pendingNewChatSendRef.current = true;
    }
    const epoch = sendEpochRef.current;

    try {
      const ack = await transport.send({
        sessionId: activeSessionIdRef.current || undefined,
        prompt: text,
        contextRefs: effectiveRefs,
        hostIds,
        providerId: selectedProviderId,
        modelId: selectedModelId,
        retryFromMessageId: opts?.retryFromMessageId,
      });
      if (epoch !== sendEpochRef.current) {
        return;
      }
      pendingNewChatSendRef.current = false;
      const latchedDifferent =
        wasEmptySession &&
        activeSessionIdRef.current !== '' &&
        activeSessionIdRef.current !== ack.sessionId;
      activeSessionIdRef.current = ack.sessionId;
      setActiveSessionId(ack.sessionId);

      if (!opts?.skipUserBubble) {
        setMessages((prev) => {
          const alreadyHasReal = prev.some((m) => m.id === ack.messageId);
          if (alreadyHasReal) {
            return prev.filter((m) => m.id !== tempUserId);
          }
          return prev.map((m) =>
            m.id === tempUserId ? { ...m, id: ack.messageId, sessionId: ack.sessionId } : m,
          );
        });
      }

      if (!finishedRunsRef.current.has(ack.runId)) {
        streamingRunIdRef.current = ack.runId;
        setStreamingRunId(ack.runId);
      }
      if (latchedDifferent) {
        void loadSessionRef.current(ack.sessionId);
      }
      void refreshSessions();
    } catch (e) {
      if (epoch !== sendEpochRef.current) {
        return;
      }
      pendingNewChatSendRef.current = false;
      if (!opts?.skipUserBubble) {
        setMessages((prev) => prev.filter((m) => m.id !== tempUserId));
      }
      streamingRunIdRef.current = '';
      setStreamingRunId('');
      setStreamError(e instanceof Error ? e.message : String(e));
    }
  };

  const handleStop = async () => {
    const rid = streamingRunIdRef.current || streamingRunId;
    if (!rid) return;
    try {
      await transport.abort(rid);
    } catch {
      // Run may have already terminated right before Stop clicked; never throw unhandled error
    } finally {
      finishedRunsRef.current.add(rid);
      streamingRunIdRef.current = '';
      setStreamingRunId('');
    }
  };

  const handleRetryMessage = (assistantMsg: UIMessage) => {
    const idx = messages.findIndex((m) => m.id === assistantMsg.id);
    let userMsg: UIMessage | undefined;
    for (let i = idx - 1; i >= 0; i--) {
      if (messages[i].role === 'user') {
        userMsg = messages[i];
        break;
      }
    }
    if (userMsg?.plainText) {
      setMessages((prev) =>
        prev.map((m) => (m.id === assistantMsg.id ? { ...m, parts: [], plainText: '' } : m)),
      );
      void handleSend(userMsg.plainText, {
        skipUserBubble: true,
        retryFromMessageId: assistantMsg.id,
        contextRefsOverride: userMsg.contextRefs,
      });
    }
  };

  const handleFork = async (messageId: string) => {
    if (!activeSessionId) return;
    try {
      const forked = await AgentApi.forkSession(activeSessionId, messageId);
      activeSessionIdRef.current = forked.session.id;
      setActiveSessionId(forked.session.id);
      setMessages(forked.messages);
      await refreshSessions();
    } catch (e) {
      setStreamError(e instanceof Error ? e.message : String(e));
    }
  };

  const handleChangeAutonomy = async (next: 'controlled' | 'hot-preview') => {
    try {
      const out = await SettingsApi.patch({
        caller: 'user',
        ops: [{ path: 'agent.autonomy', value: next }],
      });
      if (out?.hitlCard) {
        onSettingsHitlRequired?.(out.hitlCard);
      }
    } catch (e) {
      const err = e as Error & { details?: { hitlCard?: HITLApprovalCard } };
      if (err.details?.hitlCard) {
        onSettingsHitlRequired?.(err.details.hitlCard);
      } else {
        setStreamError(e instanceof Error ? e.message : String(e));
      }
    }
  };

  return (
    <aside
      className="rh-drawer"
      aria-label={t('core.agent.drawer.title')}
      data-testid="agent-drawer"
    >
      {/* 40px Single-Line Header */}
      <div
        className="flex h-[40px] shrink-0 items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-3"
        data-testid="agent-drawer-header"
      >
        <div className="flex min-w-0 items-center gap-2">
          <span className="inline-block h-2 w-2 shrink-0 rounded-full bg-[var(--rh-agent)]" />
          <span className="truncate text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
            {headerTitle}
          </span>
        </div>

        <div className="flex shrink-0 items-center gap-0.5">
          <Button
            size="icon"
            variant="ghost"
            aria-label={t('core.agent.drawer.newChat')}
            data-testid="agent-new-chat-btn"
            onClick={() => {
              setView('chat');
              sendEpochRef.current += 1;
              pendingNewChatSendRef.current = false;
              activeSessionIdRef.current = '';
              setActiveSessionId('');
              streamingRunIdRef.current = '';
              setStreamingRunId('');
              setMessages([]);
              setStreamError('');
              setPendingSeedCard('');
            }}
          >
            <PlusIcon className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant={view === 'history' ? 'agent' : 'ghost'}
            aria-label={t('core.agent.drawer.history')}
            data-testid="agent-history-toggle-btn"
            onClick={() => setView((v) => (v === 'history' ? 'chat' : 'history'))}
            className="relative"
          >
            <HistoryIcon className="h-3.5 w-3.5" />
            {unreadCron > 0 && (
              <span
                aria-label={translate(locale, 'core.agent.drawer.unreadCronAria', { count: unreadCron })}
                data-testid="agent-cron-unread-dot"
                className="absolute right-1 top-1 h-2 w-2 rounded-full bg-[var(--rh-warning)]"
              />
            )}
          </Button>
          <Button
            size="icon"
            variant="ghost"
            aria-label={t('core.agent.drawer.close')}
            data-testid="agent-close-btn"
            onClick={onClose}
          >
            <XIcon className="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>

      {exportBanner && (
        <div className="px-2.5 pt-2">
          <Alert variant="success" className="py-1 text-[11px]" data-testid="agent-export-alert">
            {exportBanner}
          </Alert>
        </div>
      )}

      {view === 'history' ? (
        <AgentHistoryView
          sessions={sessions}
          activeSessionId={activeSessionId}
          unreadCronCount={unreadCron}
          categoryFilter={historyCategory}
          searchQuery={historyQuery}
          showArchived={historyShowArchived}
          locale={locale}
          onBack={() => setView('chat')}
          onSelectSession={(sid) => {
            void loadSession(sid);
            setView('chat');
          }}
          onCategoryChange={setHistoryCategory}
          onSearchChange={setHistoryQuery}
          onShowArchivedChange={setHistoryShowArchived}
          onCompactActive={() => {
            if (activeSessionId) {
              void AgentApi.compactSession(activeSessionId)
                .then((detail) => {
                  setMessages(detail.messages);
                  void refreshSessions();
                })
                .catch((e) => setStreamError(e instanceof Error ? e.message : String(e)));
            }
          }}
          onPinToggle={(s) => {
            void AgentApi.updateSession({ sessionId: s.id, pinned: !s.pinned })
              .then(() => refreshSessions())
              .catch((e) => setStreamError(e instanceof Error ? e.message : String(e)));
          }}
          onRename={(sid, title) => {
            void AgentApi.updateSession({ sessionId: sid, title })
              .then(() => refreshSessions())
              .catch((e) => setStreamError(e instanceof Error ? e.message : String(e)));
          }}
          onArchiveToggle={(s) => {
            void AgentApi.updateSession({ sessionId: s.id, archived: !s.archived })
              .then(() => refreshSessions())
              .catch((e) => setStreamError(e instanceof Error ? e.message : String(e)));
          }}
          onDelete={(sid) => {
            if (sid === activeSessionIdRef.current) {
              sendEpochRef.current += 1;
              pendingNewChatSendRef.current = false;
              streamingRunIdRef.current = '';
              setStreamingRunId('');
            }
            void AgentApi.deleteSession(sid)
              .then(() => {
                if (sid === activeSessionId) {
                  activeSessionIdRef.current = '';
                  setActiveSessionId('');
                  setMessages([]);
                }
                void refreshSessions();
              })
              .catch((e) => setStreamError(e instanceof Error ? e.message : String(e)));
          }}
          onExport={async (sid, fmt) => {
            try {
              const res = await AgentApi.exportSession(sid, fmt);
              if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
                void navigator.clipboard.writeText(res.content).catch(() => {});
              }
              setExportBanner(
                translate(locale, 'core.agent.drawer.exportedNotice', {
                  filename: res.filename,
                  count: res.content.length,
                }),
              );
              setTimeout(() => setExportBanner(''), 3000);
            } catch (e) {
              setStreamError(e instanceof Error ? e.message : String(e));
            }
          }}
          onJumpBack={(s) => {
            if (s.workflowId && onJumpToWorkflow) {
              const ok = onJumpToWorkflow(s.workflowId, s.workflowNodeId);
              if (ok === false) return t('core.agent.history.orphanWarn');
              return;
            }
            if (s.hostIds[0] && onJumpToHost) {
              const exists = hosts.some((h) => h.id === s.hostIds[0]);
              if (!exists) return t('core.agent.history.orphanWarn');
              const ok = onJumpToHost(s.hostIds[0]);
              if (ok === false) return t('core.agent.history.orphanWarn');
              return;
            }
            return t('core.agent.history.orphanWarn');
          }}
        />
      ) : (
        <>
          <AgentMessageList
            messages={messages}
            promptSeed={pendingSeedCard}
            streaming={Boolean(streamingRunId)}
            streamError={streamError}
            locale={locale}
            onCopy={(txt) => {
              if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
                void navigator.clipboard.writeText(txt).catch(() => {});
              }
            }}
            onRetry={handleRetryMessage}
            onFork={(mid) => void handleFork(mid)}
            onApproveHitl={async (aid, cmd, md, fp) => {
              try {
                const next = await transport.approveHitl(aid, cmd, md, fp);
                setMessages((prev) =>
                  prev.map((m) => ({
                    ...m,
                    parts: m.parts.map((p) =>
                      p.type === 'approval-request' && p.approvalId === aid
                        ? {
                            ...p,
                            approvalStatus: next.status,
                            editedCommand: next.editedCommand ?? p.editedCommand,
                            mode: next.mode ?? p.mode,
                            failPolicy: next.failPolicy ?? p.failPolicy,
                            matrix: next.matrix ?? p.matrix,
                          }
                        : p,
                    ),
                  })),
                );
              } catch (e) {
                setStreamError(e instanceof Error ? e.message : String(e));
              }
            }}
            onRejectHitl={async (aid) => {
              try {
                const next = await transport.rejectHitl(aid);
                setMessages((prev) =>
                  prev.map((m) => ({
                    ...m,
                    parts: m.parts.map((p) =>
                      p.type === 'approval-request' && p.approvalId === aid
                        ? { ...p, approvalStatus: next.status }
                        : p,
                    ),
                  })),
                );
              } catch (e) {
                setStreamError(e instanceof Error ? e.message : String(e));
              }
            }}
            onRetryHost={async (aid, hid) => {
              try {
                const next = await transport.retryHost(aid, hid);
                setMessages((prev) =>
                  prev.map((m) => ({
                    ...m,
                    parts: m.parts.map((p) =>
                      p.type === 'approval-request' && p.approvalId === aid
                        ? { ...p, matrix: next.matrix ?? p.matrix }
                        : p,
                    ),
                  })),
                );
              } catch (e) {
                setStreamError(e instanceof Error ? e.message : String(e));
              }
            }}
          />

          <AgentComposer
            settings={settings}
            locale={locale}
            draft={draft}
            contextRefs={contextRefs}
            hosts={hosts}
            workflows={workflows}
            magpie={magpie}
            catalog={catalog}
            selectedProviderId={selectedProviderId}
            selectedModelId={selectedModelId}
            streaming={Boolean(streamingRunId)}
            onDraftChange={setDraft}
            onAddContextRef={(ref) =>
              setContextRefs((prev) => (prev.some((x) => x.id === ref.id) ? prev : [...prev, ref]))
            }
            onRemoveContextRef={(id) =>
              setContextRefs((prev) => prev.filter((x) => x.id !== id))
            }
            onSelectModel={(pid, mid) => {
              setHasManualModelOverride(true);
              setSelectedProviderId(pid);
              setSelectedModelId(mid);
            }}
            onChangeAutonomy={(next) => void handleChangeAutonomy(next)}
            onOpenCapabilitiesSettings={onOpenAgentSettings}
            onSend={() => void handleSend()}
            onStop={() => void handleStop()}
          />
        </>
      )}
    </aside>
  );
}

function mergeStreamPart(existing: UIMessagePart[], incoming: UIMessagePart): UIMessagePart[] {
  if ((incoming.type === 'text' || incoming.type === 'reasoning') && existing.length > 0) {
    const last = existing[existing.length - 1];
    if (last.type === incoming.type) {
      const next = [...existing];
      next[next.length - 1] = {
        ...last,
        text: (last.text ?? '') + (incoming.text ?? ''),
      };
      return next;
    }
  }
  if (incoming.type === 'tool-result' && incoming.toolCallId) {
    const next = existing.map((p) =>
      p.type === 'tool-call' && p.toolCallId === incoming.toolCallId
        ? { ...p, status: 'ok' as const, durationMs: incoming.durationMs ?? p.durationMs }
        : p,
    );
    return [...next, incoming];
  }
  if (incoming.type === 'data-progress') {
    const progIdx = existing.findIndex((p) => p.type === 'data-progress');
    if (progIdx >= 0) {
      const next = [...existing];
      next[progIdx] = incoming;
      return next;
    }
    return [...existing, incoming];
  }
  return [...existing, incoming];
}
