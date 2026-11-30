import {
  ArrowLeftIcon,
  CheckIcon,
  HistoryIcon,
  PencilIcon,
  PlusIcon,
  Settings2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Alert, Button, Input } from '@/components/ui';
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
  ResolveSecretInputPayload,
  SecretPromptState,
  UIMessage,
  UIMessagePart,
} from '@/lib/agent-types';
import {
  AgentApi,
  HostsApi,
  LogsApi,
  SettingsApi,
  VaultApi,
  WorkflowApi,
  type AgentSessionUpdatedPayload,
  type CredentialMeta,
  type HostRecord,
} from '@/lib/bridge';
import { translate } from '@/lib/i18n';
import type { AgentCapabilities, HITLApprovalCard, Settings } from '@/lib/settings-schema';
import { AgentCapabilitiesModal } from './AgentCapabilitiesModal';
import { AgentComposer } from './AgentComposer';
import { AgentHistoryView } from './AgentHistoryView';
import { AgentMessageList } from './AgentMessageList';

export interface AgentDrawerProps {
  open: boolean;
  settings: Settings;
  locale: string;
  credentials?: CredentialMeta[];
  focusedHostId?: string;
  contextSeed?: AgentContextSeed | null;
  legacyPromptSeed?: string;
  onClose: () => void;
  onOpenAgentSettings: () => void;
  onJumpToHost?: (hostId: string) => boolean | void;
  onJumpToWorkflow?: (workflowId: string, nodeId?: string) => boolean | void | Promise<boolean | void>;
  onUnreadCronChange?: (count: number) => void;
  onSettingsHitlRequired?: (card: HITLApprovalCard) => void;
}

export function AgentDrawer({
  open,
  settings,
  locale,
  credentials,
  focusedHostId = '',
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
  const [capsModalOpen, setCapsModalOpen] = useState(false);
  const [composerFocusTick, setComposerFocusTick] = useState(0);
  const [sessions, setSessions] = useState<AgentSession[]>([]);
  const [activeSessionId, setActiveSessionId] = useState<string>('');
  const [messages, setMessages] = useState<UIMessage[]>([]);
  const [draft, setDraft] = useState('');
  const [pendingSeedCard, setPendingSeedCard] = useState(legacyPromptSeed || '');
  const [contextRefs, setContextRefs] = useState<AgentContextRef[]>([]);
  const [dismissedFocusedHostIds, setDismissedFocusedHostIds] = useState<Set<string>>(() => new Set());
  const [hosts, setHosts] = useState<HostRecord[]>([]);
  const [localCredentials, setLocalCredentials] = useState<CredentialMeta[]>([]);
  const [workflows, setWorkflows] = useState<Array<{ id: string; name: string }>>([]);
  const [magpie, setMagpie] = useState<MagpieStatus | null>(null);
  const [catalog, setCatalog] = useState<ModelsDevCatalog | null>(null);
  const [selectedProviderId, setSelectedProviderId] = useState(initialPrimary);
  const [selectedModelId, setSelectedModelId] = useState(initialModel);
  const [hasManualModelOverride, setHasManualModelOverride] = useState(false);
  const [streamingRunId, setStreamingRunId] = useState<string>('');
  const [sending, setSending] = useState(false);
  const [compacting, setCompacting] = useState(false);
  const [busyHistorySessionId, setBusyHistorySessionId] = useState('');
  const [streamError, setStreamError] = useState<string>('');
  const [exportBanner, setExportBanner] = useState<string>('');
  const [unreadCron, setUnreadCron] = useState(0);
  const [historyCategory, setHistoryCategory] = useState<'all' | AgentSessionCategory>('all');
  const [historyQuery, setHistoryQuery] = useState('');
  const [historyShowArchived, setHistoryShowArchived] = useState(false);
  const [editingTitle, setEditingTitle] = useState(false);
  const [titleDraft, setTitleDraft] = useState('');
  const [renamingTitle, setRenamingTitle] = useState(false);

  const activeSessionIdRef = useRef(activeSessionId);
  activeSessionIdRef.current = activeSessionId;
  const sessionsRef = useRef(sessions);
  sessionsRef.current = sessions;
  const editingTitleRef = useRef(editingTitle);
  editingTitleRef.current = editingTitle;
  const titleInputRef = useRef<HTMLInputElement>(null);
  const streamingRunIdRef = useRef(streamingRunId);
  streamingRunIdRef.current = streamingRunId;
  const sendingRef = useRef(false);
  const forkingRef = useRef(false);
  const compactingRef = useRef(false);
  const pendingNewChatSendRef = useRef(false);
  const sendEpochRef = useRef(0);
  const finishedRunsRef = useRef<Set<string>>(new Set());
  const lastAppliedSeedNonceRef = useRef<number | null>(null);
  const localeRef = useRef(locale);
  localeRef.current = locale;

  useEffect(() => {
    if (hasManualModelOverride) return;
    const pid = settings.agent.routing.primary || 'magpie-local';
    const configuredFirst = settings.agent.providers[pid]?.models?.[0] || '';
    const mid =
      pid === 'magpie-local' && magpie?.detected && magpie.models.length > 0 && (!configuredFirst || configuredFirst === 'magpie-default')
        ? magpie.models[0]
        : configuredFirst || (pid === 'magpie-local' ? 'magpie-default' : '');
    setSelectedProviderId(pid);
    setSelectedModelId(mid);
  }, [hasManualModelOverride, settings.agent.routing.primary, settings.agent.providers, magpie]);

  // Auto-sync real discovered Magpie model once probeMagpie resolves
  useEffect(() => {
    if (hasManualModelOverride) return;
    if (
      magpie?.detected &&
      magpie.models.length > 0 &&
      selectedProviderId === 'magpie-local' &&
      (!selectedModelId || selectedModelId === 'magpie-default')
    ) {
      setSelectedModelId(magpie.models[0]);
    }
  }, [hasManualModelOverride, magpie, selectedProviderId, selectedModelId]);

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
    setComposerFocusTick((v) => v + 1);
    void (async () => {
      try {
        const [hostList, mp, cat, wfList, credList] = await Promise.all([
          HostsApi.list(),
          AgentApi.probeMagpie(),
          AgentApi.listCatalogProviders(),
          WorkflowApi.listWorkflows().catch(() => []),
          credentials === undefined ? VaultApi.list().catch(() => []) : Promise.resolve(credentials),
        ]);
        setHosts(hostList);
        setWorkflows(wfList.map((w) => ({ id: w.id, name: w.name })));
        setMagpie(mp);
        setCatalog(cat);
        if (credentials === undefined) {
          setLocalCredentials(credList);
        }
      } catch {
        // ignore transient discovery failure
      }
      await refreshUnreadRef.current();
    })();
  }, [open, credentials]);

  // History list effect: runs when drawer opens or history filters change without touching hosts/view
  useEffect(() => {
    if (!open) return;
    void refreshSessions();
  }, [open, refreshSessions]);

  // Reset to Chat view whenever the drawer closes so re-opening via Ctrl+J always lands on Chat
  useEffect(() => {
    if (!open) {
      setView('chat');
      setCapsModalOpen(false);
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
    if (contextSeed.startNewChat) {
      setEditingTitle(false);
      sendEpochRef.current += 1;
      pendingNewChatSendRef.current = false;
      activeSessionIdRef.current = '';
      setActiveSessionId('');
      streamingRunIdRef.current = '';
      setStreamingRunId('');
      setMessages([]);
      setStreamError('');
      setContextRefs([]);
      setDismissedFocusedHostIds(new Set());
    }
    if (contextSeed.prompt) {
      setPendingSeedCard(contextSeed.suppressSeedCard ? '' : contextSeed.prompt);
      setDraft(contextSeed.prompt);
    }
    setComposerFocusTick((v) => v + 1);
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
                    connectorPreview: hs.connectorPreview ?? p.connectorPreview,
                  }
                : p,
            ),
          })),
        );
      } else if (ev === 'agent:secret_prompt' && data && typeof data === 'object') {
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
          activeSessionIdRef.current = sp.sessionId;
          setActiveSessionId(sp.sessionId);
        }
        setMessages((prev) => {
          let found = false;
          const updated = prev.map((m) => {
            if (m.parts.some((p) => p.type === 'secret-input-request' && p.secretPrompt?.requestId === sp.requestId)) {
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
          // Attach to latest assistant message or create one if event arrived before stream part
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
        void VaultApi.list().then(setLocalCredentials).catch(() => {});
      } else if (ev === 'agent:session') {
        void refreshSessionsRef.current();
        void refreshUnreadRef.current();
      } else if (ev === 'agent:session_updated' && data && typeof data === 'object') {
        const upd = data as Partial<AgentSessionUpdatedPayload>;
        if (upd.sessionId && typeof upd.title === 'string') {
          const nextTitle = upd.title;
          const exists = sessionsRef.current.some((s) => s.id === upd.sessionId);
          setSessions((prev) =>
            prev.map((s) =>
              s.id === upd.sessionId
                ? { ...s, title: nextTitle, updatedAt: upd.updatedAt || s.updatedAt }
                : s,
            ),
          );
          if (!exists && (!editingTitleRef.current || activeSessionIdRef.current !== upd.sessionId)) {
            void refreshSessionsRef.current();
          }
        }
      } else if (ev === 'agent:providers' && data && typeof data === 'object') {
        const payload = data as { magpie?: MagpieStatus; catalog?: ModelsDevCatalog };
        if (payload.magpie) setMagpie(payload.magpie);
        if (payload.catalog) setCatalog(payload.catalog);
      }
    });
    return unsub;
  }, []);

  useEffect(() => {
    if (!open || view !== 'chat' || !activeSessionId) {
      setEditingTitle(false);
    }
  }, [open, view, activeSessionId]);

  useEffect(() => {
    if (!editingTitle) return;
    titleInputRef.current?.focus();
    titleInputRef.current?.select();
  }, [editingTitle]);

  if (!open) return <></>;

  const activeSession = sessions.find((s) => s.id === activeSessionId);
  const headerTitle =
    view === 'history'
      ? t('core.agent.drawer.history')
      : activeSession?.title || t('core.agent.drawer.title');

  const focusedHostRecord =
    focusedHostId && !dismissedFocusedHostIds.has(focusedHostId)
      ? hosts.find((h) => h.id === focusedHostId) ?? null
      : null;

  const hasEnabledCloudProvider = Object.values(settings.agent.providers).some(
    (p) => p.enabled && p.kind !== 'magpie',
  );
  const showOfflineModelBanner = Boolean(magpie && !magpie.detected && !hasEnabledCloudProvider);

  const handleSend = async (
    overridePrompt?: string,
    opts?: { skipUserBubble?: boolean; retryFromMessageId?: string; contextRefsOverride?: AgentContextRef[] },
  ) => {
    if (sendingRef.current) return;
    const text = (overridePrompt ?? draft).trim();
    if (!text) return;
    sendingRef.current = true;
    setSending(true);
    setStreamError('');
    setPendingSeedCard('');
    if (!overridePrompt) setDraft('');

    const baseRefs = opts?.contextRefsOverride ?? contextRefs;
    const effectiveRefs = [...baseRefs];
    if (
      !opts?.contextRefsOverride &&
      focusedHostRecord &&
      !effectiveRefs.some(
        (r) => r.hostId === focusedHostRecord.id || r.id === `host:${focusedHostRecord.id}`,
      )
    ) {
      effectiveRefs.unshift({
        type: 'host',
        id: `host:${focusedHostRecord.id}`,
        label: focusedHostRecord.name,
        hostId: focusedHostRecord.id,
      });
    }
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
        providerId: hasManualModelOverride ? selectedProviderId : undefined,
        modelId: hasManualModelOverride ? selectedModelId : undefined,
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
    } finally {
      sendingRef.current = false;
      setSending(false);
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
    if (!activeSessionId || forkingRef.current) return;
    forkingRef.current = true;
    try {
      const forked = await AgentApi.forkSession(activeSessionId, messageId);
      activeSessionIdRef.current = forked.session.id;
      setActiveSessionId(forked.session.id);
      setMessages(forked.messages);
      await refreshSessions();
    } catch (e) {
      setStreamError(e instanceof Error ? e.message : String(e));
    } finally {
      forkingRef.current = false;
    }
  };

  const handleCompactActive = () => {
    if (!activeSessionId || compactingRef.current) return;
    compactingRef.current = true;
    setCompacting(true);
    void AgentApi.compactSession(activeSessionId)
      .then((detail) => {
        setMessages(detail.messages);
        void refreshSessions();
      })
      .catch((e) => setStreamError(e instanceof Error ? e.message : String(e)))
      .finally(() => {
        compactingRef.current = false;
        setCompacting(false);
      });
  };

  const handleProposeHighRiskSettingsPatch = async (
    ops: Array<{ path: string; value: unknown }>,
  ) => {
    try {
      const out = await SettingsApi.patch({
        caller: 'user',
        ops,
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

  const handleChangeAutonomy = (next: 'controlled' | 'hot-preview') => {
    void handleProposeHighRiskSettingsPatch([{ path: 'agent.autonomy', value: next }]);
  };

  const handleToggleCapability = (key: keyof AgentCapabilities, next: boolean) => {
    setCapsModalOpen(false);
    void handleProposeHighRiskSettingsPatch([{ path: `agent.capabilities.${key}`, value: next }]);
  };

  const startInlineRename = () => {
    if (!activeSessionId || view !== 'chat') return;
    setTitleDraft(activeSession?.title || '');
    setEditingTitle(true);
  };

  const cancelInlineRename = () => {
    setEditingTitle(false);
    setTitleDraft('');
  };

  const commitInlineRename = async () => {
    if (renamingTitle) return;
    const sid = activeSessionId;
    const cleaned = titleDraft
      .replace(/[\r\n\t]+/g, ' ')
      .replace(/\s+/g, ' ')
      .trim();
    const currentTitle = (activeSession?.title || '').trim();
    if (!sid || !cleaned || cleaned === currentTitle) {
      setEditingTitle(false);
      return;
    }
    setRenamingTitle(true);
    try {
      const updated = await AgentApi.renameSession(sid, cleaned);
      setSessions((prev) =>
        prev.map((s) =>
          s.id === sid
            ? { ...s, title: updated.title || cleaned, updatedAt: updated.updatedAt || s.updatedAt }
            : s,
        ),
      );
      setEditingTitle(false);
      void refreshSessions();
    } catch (e) {
      setStreamError(e instanceof Error ? e.message : String(e));
    } finally {
      setRenamingTitle(false);
    }
  };

  const startNewChat = () => {
    setEditingTitle(false);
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
    setDismissedFocusedHostIds(new Set());
    setComposerFocusTick((v) => v + 1);
  };

  return (
    <aside
      className="rh-drawer"
      aria-label={t('core.agent.drawer.title')}
      data-testid="agent-drawer"
    >
      {/* Unified 40px Single-Line Header (Chat & History) */}
      <div
        className="flex h-[40px] shrink-0 items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-3"
        data-testid="agent-drawer-header"
      >
        <div className="flex min-w-0 flex-1 items-center gap-1.5">
          {view === 'history' ? (
            <Button
              size="icon"
              variant="ghost"
              aria-label={t('core.agent.drawer.back')}
              data-testid="agent-history-back-btn"
              onClick={() => setView('chat')}
              className="h-6 w-6 shrink-0"
            >
              <ArrowLeftIcon className="h-3.5 w-3.5" />
            </Button>
          ) : (
            <span className="inline-block h-2 w-2 shrink-0 rounded-full bg-[var(--rh-agent)]" />
          )}
          {view === 'chat' && editingTitle ? (
            <Input
              ref={titleInputRef}
              value={titleDraft}
              disabled={renamingTitle}
              aria-label={t('core.agent.history.renameInputLabel')}
              data-testid="agent-session-title-input"
              onChange={(e) => setTitleDraft(e.target.value)}
              onBlur={cancelInlineRename}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  void commitInlineRename();
                } else if (e.key === 'Escape') {
                  e.preventDefault();
                  cancelInlineRename();
                }
              }}
              className="h-6 min-w-0 flex-1 px-2 text-[12px]"
            />
          ) : (
            <span
              data-testid="agent-drawer-title"
              title={view === 'chat' && activeSessionId ? headerTitle : undefined}
              onDoubleClick={() => {
                if (view === 'chat' && activeSessionId) {
                  startInlineRename();
                }
              }}
              className={`truncate text-[13px] font-semibold text-[var(--rh-text-primary)] ${
                view === 'chat' && activeSessionId ? 'cursor-text' : ''
              }`}
            >
              {headerTitle}
            </span>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-0.5">
          {view === 'chat' && editingTitle ? (
            <>
              <Button
                size="icon"
                variant="ghost"
                disabled={renamingTitle}
                aria-label={t('core.agent.history.saveRename')}
                data-testid="agent-rename-save-btn"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => void commitInlineRename()}
                className="h-6 w-6 text-[var(--rh-success)]"
              >
                <CheckIcon className="h-3.5 w-3.5" />
              </Button>
              <Button
                size="icon"
                variant="ghost"
                disabled={renamingTitle}
                aria-label={t('core.agent.drawer.cancelRename')}
                data-testid="agent-rename-cancel-btn"
                onMouseDown={(e) => e.preventDefault()}
                onClick={cancelInlineRename}
                className="h-6 w-6"
              >
                <XIcon className="h-3.5 w-3.5" />
              </Button>
            </>
          ) : (
            <>
              {view === 'chat' && (
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={!activeSessionId}
                  aria-label={t('core.agent.drawer.renameTitle')}
                  data-testid="agent-rename-session-btn"
                  onClick={startInlineRename}
                >
                  <PencilIcon className="h-3.5 w-3.5" />
                </Button>
              )}
              <Button
                size="icon"
                variant="ghost"
                aria-label={t('core.agent.drawer.newChat')}
                data-testid="agent-new-chat-btn"
                onClick={startNewChat}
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
            </>
          )}
        </div>
      </div>

      {exportBanner && (
        <div className="shrink-0 px-2.5 pt-2">
          <Alert variant="success" className="py-1 text-[11px]" data-testid="agent-export-alert">
            {exportBanner}
          </Alert>
        </div>
      )}

      {view === 'chat' && showOfflineModelBanner && (
        <div className="shrink-0 px-2.5 pt-2" data-testid="agent-offline-model-banner">
          <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] px-2.5 py-1.5 text-[11px] text-[var(--rh-warning)]">
            <span className="min-w-0 leading-snug">{t('core.agent.model.offlineBanner')}</span>
            <Button
              size="xs"
              variant="default"
              aria-label={t('core.agent.model.configureInSettings')}
              data-testid="agent-offline-configure-btn"
              onClick={onOpenAgentSettings}
              className="shrink-0"
            >
              <Settings2Icon className="h-3 w-3" />
              <span>{t('core.agent.model.setupAction')}</span>
            </Button>
          </div>
        </div>
      )}

      {view === 'history' ? (
        <AgentHistoryView
          sessions={sessions}
          hosts={hosts}
          activeSessionId={activeSessionId}
          unreadCronCount={unreadCron}
          categoryFilter={historyCategory}
          searchQuery={historyQuery}
          showArchived={historyShowArchived}
          compacting={compacting}
          busySessionId={busyHistorySessionId}
          locale={locale}
          onSelectSession={(sid) => {
            void loadSession(sid);
            setView('chat');
          }}
          onCategoryChange={setHistoryCategory}
          onSearchChange={setHistoryQuery}
          onShowArchivedChange={setHistoryShowArchived}
          onCompactActive={handleCompactActive}
          onPinToggle={(s) => {
            if (busyHistorySessionId) return;
            setBusyHistorySessionId(s.id);
            void AgentApi.updateSession({ sessionId: s.id, pinned: !s.pinned })
              .then(() => refreshSessions())
              .catch((e) => setStreamError(e instanceof Error ? e.message : String(e)))
              .finally(() => setBusyHistorySessionId(''));
          }}
          onRename={(sid, title) => {
            if (busyHistorySessionId) return;
            setBusyHistorySessionId(sid);
            void AgentApi.renameSession(sid, title)
              .then(() => refreshSessions())
              .catch((e) => setStreamError(e instanceof Error ? e.message : String(e)))
              .finally(() => setBusyHistorySessionId(''));
          }}
          onArchiveToggle={(s) => {
            if (busyHistorySessionId) return;
            setBusyHistorySessionId(s.id);
            void AgentApi.updateSession({ sessionId: s.id, archived: !s.archived })
              .then(() => refreshSessions())
              .catch((e) => setStreamError(e instanceof Error ? e.message : String(e)))
              .finally(() => setBusyHistorySessionId(''));
          }}
          onDelete={(sid) => {
            if (busyHistorySessionId) return;
            setBusyHistorySessionId(sid);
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
              .catch((e) => setStreamError(e instanceof Error ? e.message : String(e)))
              .finally(() => setBusyHistorySessionId(''));
          }}
          onExport={async (sid, fmt) => {
            if (busyHistorySessionId) return;
            setBusyHistorySessionId(sid);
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
            } finally {
              setBusyHistorySessionId('');
            }
          }}
          onJumpBack={async (s) => {
            if (s.workflowId && onJumpToWorkflow) {
              const ok = await onJumpToWorkflow(s.workflowId, s.workflowNodeId);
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
            sessionId={activeSessionId}
            messages={messages}
            credentials={credentials ?? localCredentials}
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
            onSelectQuickPrompt={(prompt) => {
              setDraft(prompt);
              setComposerFocusTick((v) => v + 1);
            }}
            onResolveSecretInput={async (sid, reqId, payload: ResolveSecretInputPayload) => {
              const targetSid = sid || activeSessionIdRef.current;
              const next = await transport.resolveSecretInput(targetSid, reqId, payload);
              setMessages((prev) =>
                prev.map((m) => ({
                  ...m,
                  parts: m.parts.map((p) =>
                    p.type === 'secret-input-request' && p.secretPrompt?.requestId === reqId
                      ? { ...p, secretPrompt: { ...p.secretPrompt, ...next } }
                      : p,
                  ),
                })),
              );
            }}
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
                throw e;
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
                throw e;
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
                throw e;
              }
            }}
          />

          <AgentComposer
            settings={settings}
            locale={locale}
            draft={draft}
            contextRefs={contextRefs}
            activeHost={focusedHostRecord}
            hosts={hosts}
            workflows={workflows}
            magpie={magpie}
            catalog={catalog}
            selectedProviderId={selectedProviderId}
            selectedModelId={selectedModelId}
            streaming={Boolean(streamingRunId)}
            sending={sending}
            focusTick={composerFocusTick}
            onDraftChange={setDraft}
            onAddContextRef={(ref) =>
              setContextRefs((prev) => (prev.some((x) => x.id === ref.id) ? prev : [...prev, ref]))
            }
            onRemoveContextRef={(id) =>
              setContextRefs((prev) => prev.filter((x) => x.id !== id))
            }
            onDismissActiveHost={(hid) =>
              setDismissedFocusedHostIds((prev) => {
                const next = new Set(prev);
                next.add(hid);
                return next;
              })
            }
            onSelectModel={(pid, mid) => {
              setHasManualModelOverride(true);
              setSelectedProviderId(pid);
              setSelectedModelId(mid);
            }}
            onChangeAutonomy={handleChangeAutonomy}
            onOpenCapabilitiesModal={() => setCapsModalOpen(true)}
            onOpenAgentSettings={onOpenAgentSettings}
            onSend={() => void handleSend()}
            onStop={() => void handleStop()}
          />
        </>
      )}

      <AgentCapabilitiesModal
        open={capsModalOpen}
        settings={settings}
        locale={locale}
        onOpenChange={setCapsModalOpen}
        onToggleCapability={handleToggleCapability}
        onOpenFullSettings={onOpenAgentSettings}
      />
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
    const resolvedStatus: 'ok' | 'error' = incoming.status === 'error' ? 'error' : 'ok';
    const next = existing.map((p) =>
      p.type === 'tool-call' && p.toolCallId === incoming.toolCallId
        ? { ...p, status: resolvedStatus, durationMs: incoming.durationMs ?? p.durationMs }
        : p,
    );
    return [...next, incoming];
  }
  if (incoming.type === 'secret-input-request' && incoming.secretPrompt?.requestId) {
    const reqId = incoming.secretPrompt.requestId;
    const idx = existing.findIndex(
      (p) => p.type === 'secret-input-request' && p.secretPrompt?.requestId === reqId,
    );
    if (idx >= 0) {
      const next = [...existing];
      next[idx] = {
        ...next[idx],
        secretPrompt: { ...next[idx].secretPrompt, ...incoming.secretPrompt },
      };
      return next;
    }
    return [...existing, incoming];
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
