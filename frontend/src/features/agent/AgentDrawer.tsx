import type * as React from 'react';
import { lazy, memo, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createRouteHelmChatTransport } from '@/lib/agent-transport';
import type {
  AgentContextRef,
  AgentSession,
  AgentSessionCategory,
  AgentSessionDetail,
  MagpieStatus,
  ModelsDevCatalog,
  SendMessageInput,
  UIMessage,
} from '@/lib/agent-types';
import {
  AgentApi,
  FlowApi,
  SettingsApi,
  type CredentialMeta,
  type FlowRunResult,
  type HostRecord,
} from '@/lib/bridge';
import { translate } from '@/lib/i18n';
import { isFlowStatusFailed, isZhLocale } from '@/lib/runbook-utils';
import type { AgentCapabilities, HITLApprovalCard } from '@/lib/settings-schema';
import { AgentBatchHitlCard } from './AgentBatchHitlCard';
import {
  AgentComposer,
  type AgentComposerSendOptions,
  type CanonicalAutonomyMode,
} from './AgentComposer';
import { AgentDrawerHeader } from './AgentDrawerHeader';
import { AgentForkConfirmDialog } from './AgentForkConfirmDialog';
import { AgentMessageList } from './AgentMessageList';

const LazyAgentCapabilitiesModal = lazy(() =>
  import('./AgentCapabilitiesModal').then((m) => ({ default: m.AgentCapabilitiesModal })),
);
const LazyAgentHistoryView = lazy(() =>
  import('./AgentHistoryView').then((m) => ({ default: m.AgentHistoryView })),
);
import {
  buildEffectiveSendContextRefs,
  buildMessageSnippet,
  buildOptimisticUserMessage,
  computeCanDistillSession,
  computePendingBatchApprovals,
  NEW_CHAT_QUEUE_KEY,
  queueKeyForSession,
  type AgentDrawerProps,
  type AgentUiNavDirective,
  type ForkConfirmTarget,
} from './agentDrawerHelpers';
import { AgentHitlActionContext } from './HitlApprovalCard';
import { findPendingRunbookChoice, parseRunbookChoiceReply } from './RunbookSheetCard';
import { AgentWorkflowCardContext } from './ToolTraceCollapsible';
import { useAgentDrawerContextSync } from './useAgentDrawerContextSync';
import { useAgentDrawerSubscriptions } from './useAgentDrawerSubscriptions';
import { useAgentHitlActions } from './useAgentHitlActions';
import { useAgentPromptQueue } from './useAgentPromptQueue';

export type { AgentDrawerProps, AgentUiNavDirective };

function AgentDrawerImpl({
  open,
  mode = 'drawer',
  settings,
  locale,
  credentials,
  focusedHostId = '',
  sidebarHost,
  hideDesktopNewChat = false,
  mobileHeaderLeft,
  activeWorkflow = null,
  activeFlow = null,
  contextSeed,
  legacyPromptSeed,
  sharedSessionId = '',
  sharedSessionSyncNonce = 0,
  initialDraft = '',
  sharedContextRefs,
  externalFocusTick = 0,
  hostsRefreshTick = 0,
  onClose,
  onNewChat,
  onClearSidebarHost,
  onExpandToWorkspace,
  onOpenAgentSettings,
  onJumpToHost,
  onOpenSubscriptions,
  onOpenProxy,
  onJumpToWorkflow,
  onJumpToFlow,
  onOpenWorkflowRun,
  onOpenFlowRun,
  onUiNav,
  onUnreadCronChange,
  onSettingsHitlRequired,
  onActiveSessionChange,
  onDraftChange,
  onContextRefsChange,
  onConsumeSeed,
  onHostsLoaded,
}: AgentDrawerProps): React.ReactElement {
  const isWorkspace = mode === 'workspace';
  const resolvedActiveFlow = useMemo(
    () =>
      activeFlow
        ? { id: activeFlow.slug, name: activeFlow.name }
        : activeWorkflow
          ? { id: activeWorkflow.id, name: activeWorkflow.name }
          : null,
    [activeFlow, activeWorkflow],
  );
  const jumpToFlowFn = onJumpToFlow ?? onJumpToWorkflow;
  const openFlowRunFn = onOpenFlowRun ?? onOpenWorkflowRun;
  const t = (k: string) => translate(locale, k);
  const transport = useMemo(() => createRouteHelmChatTransport(), []);

  const initialPrimary = settings.agent.routing.primary || 'magpie-local';
  const initialModel =
    settings.agent.providers[initialPrimary]?.models?.[0] ||
    (initialPrimary === 'magpie-local' ? 'magpie-default' : '');

  const [view, setView] = useState<'chat' | 'history'>('chat');
  const [capsModalOpen, setCapsModalOpen] = useState(false);
  const [capsModalMounted, setCapsModalMounted] = useState(false);

  useEffect(() => {
    if (capsModalOpen) setCapsModalMounted(true);
  }, [capsModalOpen]);
  const [composerFocusTick, setComposerFocusTick] = useState(0);
  const [sessions, setSessions] = useState<AgentSession[]>([]);
  const [activeSessionId, setActiveSessionId] = useState<string>('');
  const [messages, setMessages] = useState<UIMessage[]>([]);
  const [draftSeed, setDraftSeed] = useState<{ nonce: number; text: string } | null>(() =>
    legacyPromptSeed
      ? { nonce: 1, text: legacyPromptSeed }
      : initialDraft
        ? { nonce: 1, text: initialDraft }
        : null,
  );
  const draftSeedNonceRef = useRef(1);
  const onDraftChangeRef = useRef(onDraftChange);
  onDraftChangeRef.current = onDraftChange;
  const onActiveSessionChangeRef = useRef(onActiveSessionChange);
  onActiveSessionChangeRef.current = onActiveSessionChange;
  const onContextRefsChangeRef = useRef(onContextRefsChange);
  onContextRefsChangeRef.current = onContextRefsChange;
  const onConsumeSeedRef = useRef(onConsumeSeed);
  onConsumeSeedRef.current = onConsumeSeed;
  const onHostsLoadedRef = useRef(onHostsLoaded);
  onHostsLoadedRef.current = onHostsLoaded;
  const onClearSidebarHostRef = useRef(onClearSidebarHost);
  onClearSidebarHostRef.current = onClearSidebarHost;
  const sharedSessionIdRef = useRef(sharedSessionId);
  sharedSessionIdRef.current = sharedSessionId;
  const applyDraftSeed = useCallback((text: string) => {
    draftSeedNonceRef.current += 1;
    setDraftSeed({ nonce: draftSeedNonceRef.current, text });
    onDraftChangeRef.current?.(text);
  }, []);
  const [pendingSeedCard, setPendingSeedCard] = useState(legacyPromptSeed || '');
  const [rescueContext, setRescueContext] = useState<{
    flowSlug: string;
    flowRunId?: string;
    flowStepId?: string;
  } | null>(null);
  const [contextRefs, setContextRefs] = useState<AgentContextRef[]>(() =>
    sharedContextRefs ? [...sharedContextRefs] : [],
  );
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

  const [forkConfirmTarget, setForkConfirmTarget] = useState<ForkConfirmTarget | null>(null);
  const [forkBusy, setForkBusy] = useState(false);
  const [forkError, setForkError] = useState('');
  const [truncatedNotice, setTruncatedNotice] = useState<{
    sessionId: string;
    stopReason: string;
  } | null>(null);

  const activeSessionIdRef = useRef(activeSessionId);
  activeSessionIdRef.current = activeSessionId;
  const messagesRef = useRef(messages);
  messagesRef.current = messages;
  const sessionsRef = useRef(sessions);
  sessionsRef.current = sessions;
  const editingTitleRef = useRef(editingTitle);
  editingTitleRef.current = editingTitle;
  const titleInputRef = useRef<HTMLInputElement>(null);
  const streamingRunIdRef = useRef(streamingRunId);
  streamingRunIdRef.current = streamingRunId;
  const sendingRef = useRef(false);
  const interruptingSendRef = useRef(false);
  const rewindingRef = useRef(false);
  const forkingRef = useRef(false);
  const compactingRef = useRef(false);
  const pendingNewChatSendRef = useRef(false);
  const sendEpochRef = useRef(0);
  const finishedRunsRef = useRef<Set<string>>(new Set());
  const lastAppliedSeedNonceRef = useRef<number | null>(null);
  const sidebarInjectedHostRefIdRef = useRef<string | null>(null);
  const hasLoadedHostsRef = useRef(false);
  const lastHydratedSharedSessionIdRef = useRef<string>('');
  const lastHydratedSharedSyncNonceRef = useRef<number>(0);
  const lastSyncedContextRefsRef = useRef<AgentContextRef[]>(sharedContextRefs ?? []);
  const localeRef = useRef(locale);
  localeRef.current = locale;
  const setActiveSessionIdSynced = useCallback((nextId: string) => {
    activeSessionIdRef.current = nextId;
    setActiveSessionId(nextId);
    onActiveSessionChangeRef.current?.(nextId);
  }, []);
  const handleComposerDraftChange = useCallback((val: string) => {
    onDraftChangeRef.current?.(val);
    setPendingSeedCard((prev) => (prev ? '' : prev));
  }, []);

  const handleSendRef = useRef<
    | ((
        overridePrompt?: string,
        opts?: AgentComposerSendOptions & {
          skipUserBubble?: boolean;
          retryFromMessageId?: string;
          contextRefsOverride?: AgentContextRef[];
          interrupt?: boolean;
        },
      ) => Promise<void>)
    | null
  >(null);
  const handleStopRef = useRef<(() => Promise<void>) | null>(null);
  const handleChangeAutonomyRef = useRef<((next: CanonicalAutonomyMode) => void) | null>(null);
  const handleRewindMessageRef = useRef<((msg: UIMessage) => Promise<void>) | null>(null);
  const handleForkRef = useRef<((messageId: string) => void) | null>(null);
  const handleQueuePromptRef = useRef<
    ((draftText: string, opts?: AgentComposerSendOptions) => void) | null
  >(null);
  const handleSteerNowRef = useRef<
    ((draftText: string, opts?: AgentComposerSendOptions) => void) | null
  >(null);
  const handleSendQueuedNowRef = useRef<((queueId: string) => void) | null>(null);
  const handleEditQueuedRef = useRef<((queueId: string) => void) | null>(null);
  const handleRemoveQueuedRef = useRef<((queueId: string) => void) | null>(null);
  const handleClearQueueRef = useRef<(() => void) | null>(null);
  const handleSendNextQueuedRef = useRef<(() => void) | null>(null);
  const dispatchNextQueuedRef = useRef<((targetSessionId: string) => void) | null>(null);
  const discardPendingStreamDeltasRef = useRef<() => void>(() => {});

  const triggerSendFromQueue = useCallback(
    (
      overridePrompt?: string,
      opts?: AgentComposerSendOptions & {
        skipUserBubble?: boolean;
        retryFromMessageId?: string;
        contextRefsOverride?: AgentContextRef[];
        interrupt?: boolean;
      },
    ) => {
      void handleSendRef.current?.(overridePrompt, opts);
    },
    [],
  );

  const {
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
  } = useAgentPromptQueue({
    activeSessionIdRef,
    streamingRunIdRef,
    sendingRef,
    onDraftChangeRef,
    contextRefs,
    setContextRefs,
    setPendingSeedCard,
    setComposerFocusTick,
    applyDraftSeed,
    onTriggerSend: triggerSendFromQueue,
  });

  useEffect(() => {
    if (hasManualModelOverride) return;
    const pid = settings.agent.routing.primary || 'magpie-local';
    const configuredFirst = settings.agent.providers[pid]?.models?.[0] || '';
    const mid =
      pid === 'magpie-local' &&
      magpie?.detected &&
      magpie.models.length > 0 &&
      (!configuredFirst || configuredFirst === 'magpie-default')
        ? magpie.models[0]
        : configuredFirst || (pid === 'magpie-local' ? 'magpie-default' : '');
    setSelectedProviderId(pid);
    setSelectedModelId(mid);
  }, [hasManualModelOverride, settings.agent.routing.primary, settings.agent.providers, magpie]);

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
    }
  }, [historyCategory, historyQuery, historyShowArchived]);

  const loadSession = useCallback(
    async (
      sid: string,
      opts?: { preserveRunningOnSameSession?: boolean },
    ): Promise<AgentSessionDetail | null> => {
      const isSameSession = sid !== '' && sid === activeSessionIdRef.current;
      const preserveRunning = Boolean(opts?.preserveRunningOnSameSession && isSameSession);

      if (!preserveRunning) {
        discardPendingStreamDeltasRef.current();
        sendEpochRef.current += 1;
        pendingNewChatSendRef.current = false;
        interruptingSendRef.current = false;
        streamingRunIdRef.current = '';
        setStreamingRunId('');
        sendingRef.current = false;
        setSending(false);
      }

      const epoch = sendEpochRef.current;
      if (!sid) {
        setActiveSessionIdSynced('');
        setMessages([]);
        setTruncatedNotice(null);
        return null;
      }
      try {
        const detail = await AgentApi.getSession(sid);
        if (epoch !== sendEpochRef.current) return null;
        setActiveSessionIdSynced(detail.session.id);
        setMessages(detail.messages);
        const backendActiveRun =
          typeof detail.activeRunId === 'string' ? detail.activeRunId.trim() : '';
        if (backendActiveRun && !finishedRunsRef.current.has(backendActiveRun)) {
          streamingRunIdRef.current = backendActiveRun;
          setStreamingRunId(backendActiveRun);
        } else if (!preserveRunning) {
          streamingRunIdRef.current = '';
          setStreamingRunId('');
        }
        if (detail.session.unread) {
          await AgentApi.markSessionRead(sid);
          void refreshUnread();
        }
        return detail;
      } catch {
        if (epoch !== sendEpochRef.current) return null;
        if (!preserveRunning) {
          setActiveSessionIdSynced('');
          setMessages([]);
        }
        return null;
      }
    },
    [refreshUnread, setActiveSessionIdSynced],
  );

  const refreshUnreadRef = useRef(refreshUnread);
  refreshUnreadRef.current = refreshUnread;
  const refreshSessionsRef = useRef(refreshSessions);
  refreshSessionsRef.current = refreshSessions;
  const loadSessionRef = useRef(loadSession);
  loadSessionRef.current = loadSession;

  const hasExternalCredentials = credentials !== undefined;
  const openRef = useRef(open);
  openRef.current = open;
  const hasExternalCredentialsRef = useRef(hasExternalCredentials);
  hasExternalCredentialsRef.current = hasExternalCredentials;
  const lastMagpieProbeAtRef = useRef(0);
  const hasInitialDiscoveryRef = useRef(false);
  const hasLoadedLocalVaultRef = useRef(false);
  const hasLoadedSessionsRef = useRef(false);
  const lastSessionsFilterKeyRef = useRef('');
  const dirtyWorkflowsRef = useRef(false);
  const dirtySessionsRef = useRef(false);
  const dirtyUnreadRef = useRef(false);
  const dirtyVaultRef = useRef(false);

  const discardPendingStreamDeltasSafe = useCallback(() => {
    discardPendingStreamDeltasRef.current();
  }, []);

  useAgentDrawerContextSync({
    open,
    settings,
    hosts,
    workflows,
    catalog,
    contextRefs,
    hasExternalCredentials,
    hostsRefreshTick,
    sharedSessionId,
    sharedSessionSyncNonce,
    externalFocusTick,
    historyCategory,
    historyQuery,
    historyShowArchived,
    legacyPromptSeed,
    contextSeed,
    sidebarHost,
    view,
    activeSessionId,
    editingTitle,
    titleInputRef,
    activeSessionIdRef,
    sharedSessionIdRef,
    streamingRunIdRef,
    pendingNewChatSendRef,
    sendEpochRef,
    lastAppliedSeedNonceRef,
    sidebarInjectedHostRefIdRef,
    hasLoadedHostsRef,
    lastHydratedSharedSessionIdRef,
    lastHydratedSharedSyncNonceRef,
    lastSyncedContextRefsRef,
    lastMagpieProbeAtRef,
    hasInitialDiscoveryRef,
    hasLoadedLocalVaultRef,
    hasLoadedSessionsRef,
    lastSessionsFilterKeyRef,
    dirtyWorkflowsRef,
    dirtySessionsRef,
    dirtyUnreadRef,
    dirtyVaultRef,
    onContextRefsChangeRef,
    onConsumeSeedRef,
    onHostsLoadedRef,
    onClearSidebarHostRef,
    refreshUnreadRef,
    loadSessionRef,
    refreshSessions,
    applyDraftSeed,
    discardPendingStreamDeltas: discardPendingStreamDeltasSafe,
    setActiveSessionIdSynced,
    setView,
    setCapsModalOpen,
    setComposerFocusTick,
    setHosts,
    setLocalCredentials,
    setWorkflows,
    setMagpie,
    setCatalog,
    setMessages,
    setStreamingRunId,
    setStreamError,
    setPendingSeedCard,
    setRescueContext,
    setContextRefs,
    setDismissedFocusedHostIds,
    setEditingTitle,
    setForkConfirmTarget,
    setForkError,
  });

  const { flushPendingStreamDeltas, discardPendingStreamDeltas } = useAgentDrawerSubscriptions({
    activeSessionIdRef,
    messagesRef,
    queuesBySessionRef,
    sessionsRef,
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
    setSessions,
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
  });
  discardPendingStreamDeltasRef.current = discardPendingStreamDeltas;

  const handleCopyMessage = useCallback((txt: string) => {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(txt).catch(() => {});
    }
  }, []);

  const handleStableRewind = useCallback((msg: UIMessage) => {
    void handleRewindMessageRef.current?.(msg);
  }, []);

  const handleStableFork = useCallback((mid: string) => {
    handleForkRef.current?.(mid);
  }, []);

  const handleComposerQueue = useCallback(
    (draftText: string, opts?: AgentComposerSendOptions) => {
      handleQueuePromptRef.current?.(draftText, opts);
    },
    [],
  );

  const handleComposerSteerNow = useCallback(
    (draftText: string, opts?: AgentComposerSendOptions) => {
      handleSteerNowRef.current?.(draftText, opts);
    },
    [],
  );

  const handleComposerSendQueuedNow = useCallback((queueId: string) => {
    handleSendQueuedNowRef.current?.(queueId);
  }, []);

  const handleComposerEditQueued = useCallback((queueId: string) => {
    handleEditQueuedRef.current?.(queueId);
  }, []);

  const handleComposerRemoveQueued = useCallback((queueId: string) => {
    handleRemoveQueuedRef.current?.(queueId);
  }, []);

  const handleComposerClearQueue = useCallback(() => {
    handleClearQueueRef.current?.();
  }, []);

  const handleComposerSendNextQueued = useCallback(() => {
    handleSendNextQueuedRef.current?.();
  }, []);

  const {
    batchExcludedIds,
    batchBusy,
    toggleBatchItem,
    handleResolveSecretInput,
    handleApproveHitl,
    handleRejectHitl,
    handleRetryHost,
    handleApproveHitlWithScope,
    handleBatchApproveHitl,
    handleBatchRejectHitl,
  } = useAgentHitlActions({
    transport,
    activeSessionIdRef,
    setMessages,
    setStreamError,
  });

  const handleAddContextRef = useCallback((ref: AgentContextRef) => {
    setContextRefs((prev) => (prev.some((x) => x.id === ref.id) ? prev : [...prev, ref]));
  }, []);

  const handleRemoveContextRef = useCallback(
    (id: string) => {
      setContextRefs((prev) => prev.filter((x) => x.id !== id));
      if (sidebarInjectedHostRefIdRef.current === id) {
        sidebarInjectedHostRefIdRef.current = null;
        onClearSidebarHost?.();
      }
    },
    [onClearSidebarHost],
  );

  const handleDismissActiveHost = useCallback((hid: string) => {
    setDismissedFocusedHostIds((prev) => {
      const next = new Set(prev);
      next.add(hid);
      return next;
    });
  }, []);

  const handleSelectModel = useCallback((pid: string, mid: string) => {
    setHasManualModelOverride(true);
    setSelectedProviderId(pid);
    setSelectedModelId(mid);
  }, []);

  const handleOpenCapabilitiesModal = useCallback(() => {
    setCapsModalOpen(true);
  }, []);

  const handleComposerSend = useCallback(
    (draftText?: string, opts?: AgentComposerSendOptions) => {
      void handleSendRef.current?.(draftText, opts);
    },
    [],
  );

  const handleRunbookChoiceResolved = useCallback(
    (targetMessageId: string, targetToolCallId: string, result: FlowRunResult) => {
      const resolvedStatus: 'ok' | 'error' = isFlowStatusFailed(result.run?.status)
        ? 'error'
        : 'ok';
      setMessages((prev) =>
        prev.map((m) => {
          if (m.id !== targetMessageId) return m;
          return {
            ...m,
            parts: m.parts.map((p) => {
              if (
                p.type === 'tool-result' &&
                (!targetToolCallId || p.toolCallId === targetToolCallId)
              ) {
                return { ...p, result, status: resolvedStatus };
              }
              if (
                p.type === 'tool-call' &&
                targetToolCallId &&
                p.toolCallId === targetToolCallId
              ) {
                return { ...p, status: resolvedStatus };
              }
              return p;
            }),
          };
        }),
      );
    },
    [],
  );

  const handleComposerStop = useCallback(() => {
    void handleStopRef.current?.();
  }, []);

  const handleComposerAutonomyChange = useCallback((next: CanonicalAutonomyMode) => {
    handleChangeAutonomyRef.current?.(next);
  }, []);

  const workflowCardActions = useMemo(
    () => ({
      onReviewWorkflowDraft: (workflowId: string) => {
        if (workflowId) {
          void jumpToFlowFn?.(workflowId);
        }
      },
      onOpenWorkflowRun: (workflowId: string, runId: string) => {
        if (openFlowRunFn) {
          openFlowRunFn(workflowId, runId);
        } else if (workflowId) {
          void jumpToFlowFn?.(workflowId);
        }
      },
    }),
    [jumpToFlowFn, openFlowRunFn],
  );

  const hitlCardActions = useMemo(
    () => ({
      onApproveWithScope: handleApproveHitlWithScope,
    }),
    [handleApproveHitlWithScope],
  );

  const canDistillSession = useMemo(() => computeCanDistillSession(messages), [messages]);
  const { pendingBatchApprovals, displayMessages } = useMemo(
    () => computePendingBatchApprovals(messages),
    [messages],
  );

  const handleSelectQuickPrompt = useCallback(
    (prompt: string) => {
      applyDraftSeed(prompt);
      setComposerFocusTick((v) => v + 1);
    },
    [applyDraftSeed],
  );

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
    opts?: AgentComposerSendOptions & {
      skipUserBubble?: boolean;
      retryFromMessageId?: string;
      contextRefsOverride?: AgentContextRef[];
      interrupt?: boolean;
    },
  ) => {
    if (sendingRef.current && !opts?.interrupt) return;
    const text = (overridePrompt ?? '').trim();
    if (!text) return;

    if (!opts?.skipUserBubble && !opts?.retryFromMessageId && !opts?.interrupt) {
      const pendingChoice = findPendingRunbookChoice(messagesRef.current);
      const parsedChoice = pendingChoice ? parseRunbookChoiceReply(text) : null;
      if (pendingChoice && parsedChoice) {
        sendingRef.current = true;
        setSending(true);
        setStreamError('');
        setPendingSeedCard('');
        onDraftChangeRef.current?.('');
        const replyUserId = `choice-user-${Date.now()}-${Math.random().toString(16).slice(2, 6)}`;
        const replyUserMsg: UIMessage = {
          id: replyUserId,
          sessionId: activeSessionIdRef.current || '',
          seq: messagesRef.current.length + 1,
          role: 'user',
          parts: [{ type: 'text', text }],
          plainText: text,
          createdAt: new Date().toISOString(),
        };
        setMessages((prev) => [...prev, replyUserMsg]);
        const epoch = sendEpochRef.current;
        try {
          const resp = await FlowApi.resolveFlowChoice({
            slug: pendingChoice.slug,
            runId: pendingChoice.runId,
            hostId: pendingChoice.hostId || undefined,
            stepId: pendingChoice.stepId || undefined,
            choice: parsedChoice,
            sessionId: activeSessionIdRef.current || undefined,
            messageId: pendingChoice.messageId,
            toolCallId: pendingChoice.toolCallId || undefined,
          });
          if (epoch !== sendEpochRef.current) return;
          if (resp.result) {
            handleRunbookChoiceResolved(
              pendingChoice.messageId,
              pendingChoice.toolCallId,
              resp.result,
            );
          } else if (resp.error) {
            setMessages((prev) => prev.filter((m) => m.id !== replyUserId));
            applyDraftSeed(text);
            setStreamError(resp.error);
          }
        } catch (e) {
          if (epoch === sendEpochRef.current) {
            setMessages((prev) => prev.filter((m) => m.id !== replyUserId));
            applyDraftSeed(text);
            setStreamError(e instanceof Error ? e.message : String(e));
          }
        } finally {
          if (epoch === sendEpochRef.current) {
            sendingRef.current = false;
            setSending(false);
          }
        }
        return;
      }
    }

    if (opts?.interrupt) {
      flushPendingStreamDeltas();
      const prevRunId = streamingRunIdRef.current;
      if (prevRunId) {
        finishedRunsRef.current.add(prevRunId);
      }
      streamingRunIdRef.current = '';
      setStreamingRunId('');
      sendEpochRef.current += 1;
      interruptingSendRef.current = true;
    }

    sendingRef.current = true;
    setSending(true);
    setStreamError('');
    setPendingSeedCard('');
    onDraftChangeRef.current?.('');
    setRescueContext(null);
    setTruncatedNotice(null);
    setForkConfirmTarget(null);
    setForkError('');

    const activeQKey = queueKeyForSession(activeSessionIdRef.current);
    setPausedQueueSessions((prev) => (prev[activeQKey] ? { ...prev, [activeQKey]: false } : prev));

    const effectiveRefs = buildEffectiveSendContextRefs(
      opts?.contextRefsOverride ?? contextRefs,
      Boolean(opts?.contextRefsOverride),
      resolvedActiveFlow,
      focusedHostRecord,
    );
    const hostIds = effectiveRefs.map((r) => r.hostId).filter((v): v is string => Boolean(v));
    const tempUserId = `optimistic-user-${Date.now()}-${Math.random().toString(16).slice(2, 6)}`;
    if (!opts?.skipUserBubble) {
      const optimisticUser = buildOptimisticUserMessage({
        id: tempUserId,
        sessionId: activeSessionIdRef.current || '',
        seq: messagesRef.current.length + 1,
        text,
        effectiveRefs,
        previewDisplayText: opts?.previewDisplayText,
        previewAirlockHits: opts?.previewAirlockHits,
        sealSuspicious: opts?.sealSuspicious,
      });
      setMessages((prev) => [...prev, optimisticUser]);
    }

    const wasEmptySession = activeSessionIdRef.current === '';
    if (wasEmptySession) {
      pendingNewChatSendRef.current = true;
    }
    const epoch = sendEpochRef.current;

    try {
      const sendPayload: SendMessageInput & { sealSuspicious?: boolean } = {
        sessionId: activeSessionIdRef.current || undefined,
        prompt: text,
        contextRefs: effectiveRefs,
        hostIds,
        providerId: hasManualModelOverride ? selectedProviderId : undefined,
        modelId: hasManualModelOverride ? selectedModelId : undefined,
        retryFromMessageId: opts?.retryFromMessageId,
        ...(opts?.interrupt ? { interrupt: true } : {}),
        ...(opts?.sealSuspicious !== undefined ? { sealSuspicious: opts.sealSuspicious } : {}),
      };
      const ack = await transport.send(sendPayload);
      if (epoch !== sendEpochRef.current) {
        return;
      }
      interruptingSendRef.current = false;
      pendingNewChatSendRef.current = false;
      const latchedDifferent =
        wasEmptySession &&
        activeSessionIdRef.current !== '' &&
        activeSessionIdRef.current !== ack.sessionId;
      setActiveSessionIdSynced(ack.sessionId);
      migrateNewChatQueue(ack.sessionId);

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
      interruptingSendRef.current = false;
      pendingNewChatSendRef.current = false;
      if (!opts?.skipUserBubble) {
        setMessages((prev) => prev.filter((m) => m.id !== tempUserId));
        applyDraftSeed(text);
      }
      streamingRunIdRef.current = '';
      setStreamingRunId('');
      setStreamError(e instanceof Error ? e.message : String(e));
    } finally {
      if (epoch === sendEpochRef.current) {
        interruptingSendRef.current = false;
        sendingRef.current = false;
        setSending(false);
      }
    }
  };

  const handleStop = async () => {
    const rid = streamingRunIdRef.current || streamingRunId;
    const qKey = queueKeyForSession(activeSessionIdRef.current);
    if ((queuesBySessionRef.current[qKey]?.length ?? 0) > 0) {
      setPausedQueueSessions((prev) => ({ ...prev, [qKey]: true }));
    }
    if (!rid) {
      if (sendingRef.current) {
        sendEpochRef.current += 1;
        interruptingSendRef.current = false;
        pendingNewChatSendRef.current = false;
        sendingRef.current = false;
        setSending(false);
      }
      return;
    }
    try {
      await transport.abort(rid);
    } catch {
    } finally {
      finishedRunsRef.current.add(rid);
      interruptingSendRef.current = false;
      streamingRunIdRef.current = '';
      setStreamingRunId('');
      sendingRef.current = false;
      setSending(false);
    }
  };

  dispatchNextQueuedRef.current = dispatchNextQueuedForSession;

  const handleRewindMessage = async (clickedMsg: UIMessage) => {
    if (!activeSessionId || streamingRunIdRef.current || sendingRef.current || rewindingRef.current) {
      return;
    }
    const clickedIdx = messages.findIndex((m) => m.id === clickedMsg.id);
    if (clickedIdx < 0) return;

    let targetUserMsg: UIMessage | undefined;
    if (clickedMsg.role === 'user') {
      targetUserMsg = clickedMsg;
    } else {
      for (let i = clickedIdx - 1; i >= 0; i--) {
        if (messages[i].role === 'user') {
          targetUserMsg = messages[i];
          break;
        }
      }
    }

    const targetSessionId = activeSessionId;
    const rewindFromId = targetUserMsg?.id ?? clickedMsg.id;
    sendEpochRef.current += 1;
    const epoch = sendEpochRef.current;
    rewindingRef.current = true;
    setStreamError('');
    try {
      discardPendingStreamDeltas();
      const rewound = await AgentApi.rewindSession(targetSessionId, rewindFromId);
      if (epoch !== sendEpochRef.current || activeSessionIdRef.current !== targetSessionId) return;
      setMessages(rewound.messages);
      setPendingSeedCard('');
      if (targetUserMsg) {
        const restoredPrompt =
          targetUserMsg.plainText ||
          targetUserMsg.parts
            .filter((p) => p.type === 'text' && p.text)
            .map((p) => p.text)
            .join('\n');
        applyDraftSeed(restoredPrompt);
        setContextRefs(targetUserMsg.contextRefs ? [...targetUserMsg.contextRefs] : []);
        setComposerFocusTick((v) => v + 1);
      }
      void refreshSessions();
    } catch (e) {
      setStreamError(e instanceof Error ? e.message : String(e));
    } finally {
      rewindingRef.current = false;
    }
  };

  const requestForkConfirmation = (messageId: string) => {
    const sid = activeSessionIdRef.current;
    if (!sid || forkingRef.current || streamingRunIdRef.current || sendingRef.current) {
      return;
    }
    const idx = messagesRef.current.findIndex((m) => m.id === messageId);
    const preview = idx >= 0 ? buildMessageSnippet(messagesRef.current, idx) : '';
    setForkError('');
    setForkConfirmTarget({
      sessionId: sid,
      messageId,
      preview,
    });
  };

  const executeConfirmedFork = async (sourceSessionId: string, messageId: string) => {
    if (!sourceSessionId || forkingRef.current) return;
    forkingRef.current = true;
    setForkBusy(true);
    setForkError('');
    try {
      discardPendingStreamDeltas();
      const forked = await AgentApi.forkSession(sourceSessionId, messageId);
      sendEpochRef.current += 1;
      pendingNewChatSendRef.current = false;
      interruptingSendRef.current = false;
      streamingRunIdRef.current = '';
      setStreamingRunId('');
      sendingRef.current = false;
      setSending(false);
      setActiveSessionIdSynced(forked.session.id);
      setMessages(forked.messages);
      setTruncatedNotice(null);
      setForkConfirmTarget(null);
      await refreshSessions();
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setForkError(msg);
      setStreamError(msg);
    } finally {
      forkingRef.current = false;
      setForkBusy(false);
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

  const handleChangeAutonomy = (next: CanonicalAutonomyMode) => {
    void handleProposeHighRiskSettingsPatch([{ path: 'agent.autonomy', value: next }]);
  };

  handleSendRef.current = handleSend;
  handleStopRef.current = handleStop;
  handleChangeAutonomyRef.current = handleChangeAutonomy;
  handleRewindMessageRef.current = handleRewindMessage;
  handleForkRef.current = requestForkConfirmation;
  handleQueuePromptRef.current = handleQueuePrompt;
  handleSteerNowRef.current = handleSteerNow;
  handleSendQueuedNowRef.current = handleSendQueuedNow;
  handleEditQueuedRef.current = handleEditQueued;
  handleRemoveQueuedRef.current = handleRemoveQueued;
  handleClearQueueRef.current = handleClearQueue;
  handleSendNextQueuedRef.current = handleSendNextQueued;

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
    discardPendingStreamDeltas();
    setEditingTitle(false);
    setView('chat');
    sendEpochRef.current += 1;
    pendingNewChatSendRef.current = false;
    interruptingSendRef.current = false;
    sendingRef.current = false;
    setSending(false);
    lastHydratedSharedSessionIdRef.current = '';
    setActiveSessionIdSynced('');
    streamingRunIdRef.current = '';
    setStreamingRunId('');
    setMessages([]);
    setStreamError('');
    setTruncatedNotice(null);
    setPendingSeedCard('');
    setRescueContext(null);
    setContextRefs([]);
    applyDraftSeed('');
    sidebarInjectedHostRefIdRef.current = null;
    setDismissedFocusedHostIds(new Set());
    updateQueues((prev) => {
      if (!(NEW_CHAT_QUEUE_KEY in prev)) return prev;
      const copy = { ...prev };
      delete copy[NEW_CHAT_QUEUE_KEY];
      return copy;
    });
    setPausedQueueSessions((prev) =>
      prev[NEW_CHAT_QUEUE_KEY] ? { ...prev, [NEW_CHAT_QUEUE_KEY]: false } : prev,
    );
    setComposerFocusTick((v) => v + 1);
    onNewChat?.();
  };

  const activeQueueKey = queueKeyForSession(activeSessionId);
  const activeQueuedPrompts = queuesBySession[activeQueueKey] ?? [];
  const isActiveQueuePaused = Boolean(pausedQueueSessions[activeQueueKey]);
  const showTruncatedBanner = Boolean(
    truncatedNotice &&
      truncatedNotice.sessionId === activeSessionId &&
      !streamingRunId &&
      !sending,
  );
  const isZhLocaleFlag = isZhLocale(locale);

  return (
    <>
      <aside
        className={isWorkspace ? 'rh-drawer is-primary-stage' : 'rh-drawer'}
        aria-label={t('core.agent.drawer.title')}
        data-testid="agent-drawer"
        data-mode={mode}
      >
        <AgentDrawerHeader
          isWorkspace={isWorkspace}
          view={view}
          locale={locale}
          activeSessionId={activeSessionId}
          headerTitle={headerTitle}
          editingTitle={editingTitle}
          titleDraft={titleDraft}
          renamingTitle={renamingTitle}
          titleInputRef={titleInputRef}
          hideDesktopNewChat={hideDesktopNewChat}
          mobileHeaderLeft={mobileHeaderLeft}
          unreadCron={unreadCron}
          resolvedActiveFlow={resolvedActiveFlow}
          rescueContext={rescueContext}
          exportBanner={exportBanner}
          showOfflineModelBanner={showOfflineModelBanner}
          onSetView={setView}
          onTitleDraftChange={setTitleDraft}
          onStartInlineRename={startInlineRename}
          onCancelInlineRename={cancelInlineRename}
          onCommitInlineRename={() => void commitInlineRename()}
          onStartNewChat={startNewChat}
          onExpandToWorkspace={onExpandToWorkspace}
          onClose={onClose}
          onDismissRescueContext={() => setRescueContext(null)}
          onOpenAgentSettings={onOpenAgentSettings}
        />

        {view === 'history' ? (
          <div
            className={
              isWorkspace
                ? 'mx-auto flex min-h-0 w-full max-w-[680px] flex-1 flex-col overflow-hidden px-5 py-3'
                : 'flex min-h-0 flex-1 flex-col overflow-hidden'
            }
          >
            <Suspense fallback={null}>
              <LazyAgentHistoryView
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
                  void loadSession(sid, { preserveRunningOnSameSession: sid === activeSessionIdRef.current });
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
                    discardPendingStreamDeltas();
                    sendEpochRef.current += 1;
                    pendingNewChatSendRef.current = false;
                    interruptingSendRef.current = false;
                    streamingRunIdRef.current = '';
                    setStreamingRunId('');
                    sendingRef.current = false;
                    setSending(false);
                  }
                  void AgentApi.deleteSession(sid)
                    .then(() => {
                      updateQueues((prev) => {
                        if (!(sid in prev)) return prev;
                        const copy = { ...prev };
                        delete copy[sid];
                        return copy;
                      });
                      setPausedQueueSessions((prev) => (prev[sid] ? { ...prev, [sid]: false } : prev));
                      if (sid === activeSessionIdRef.current) {
                        lastHydratedSharedSessionIdRef.current = '';
                        setActiveSessionIdSynced('');
                        setMessages([]);
                        setTruncatedNotice(null);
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
                  if (s.workflowId && jumpToFlowFn) {
                    const ok = await jumpToFlowFn(s.workflowId, s.workflowNodeId);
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
            </Suspense>
          </div>
        ) : (
          <>
            <AgentWorkflowCardContext.Provider value={workflowCardActions}>
              <AgentHitlActionContext.Provider value={hitlCardActions}>
                <AgentMessageList
                  sessionId={activeSessionId}
                  mode={mode}
                  messages={displayMessages}
                  credentials={credentials ?? localCredentials}
                  promptSeed={pendingSeedCard}
                  streaming={Boolean(streamingRunId)}
                  streamError={streamError}
                  locale={locale}
                  onCopy={handleCopyMessage}
                  onRewind={handleStableRewind}
                  onFork={handleStableFork}
                  onSelectQuickPrompt={handleSelectQuickPrompt}
                  onJumpToHost={onJumpToHost}
                  onOpenSubscriptions={onOpenSubscriptions}
                  onOpenProxy={onOpenProxy ?? (onUiNav ? () => onUiNav({ route: 'proxy' }) : undefined)}
                  onOpenSpeedtest={
                    onUiNav ? (nodeId) => onUiNav({ route: 'speedtest', nodeId }) : undefined
                  }
                  onOpenRouteTrace={
                    onUiNav
                      ? (targetId) => onUiNav({ route: 'routetrace', hostId: targetId, nodeId: targetId })
                      : undefined
                  }
                  onChoiceResolved={handleRunbookChoiceResolved}
                  onResolveSecretInput={handleResolveSecretInput}
                  onApproveHitl={handleApproveHitl}
                  onRejectHitl={handleRejectHitl}
                  onRetryHost={handleRetryHost}
                />
              </AgentHitlActionContext.Provider>
            </AgentWorkflowCardContext.Provider>

            <AgentBatchHitlCard
              isWorkspace={isWorkspace}
              locale={locale}
              isZhLocaleFlag={isZhLocaleFlag}
              pendingBatchApprovals={pendingBatchApprovals}
              batchExcludedIds={batchExcludedIds}
              batchBusy={batchBusy}
              showTruncatedBanner={showTruncatedBanner}
              truncatedNotice={truncatedNotice}
              onToggleBatchItem={toggleBatchItem}
              onBatchReject={(ids) => void handleBatchRejectHitl(ids)}
              onBatchApprove={(ids, grant) => void handleBatchApproveHitl(ids, grant)}
              onContinueTruncated={(prompt) => {
                setTruncatedNotice(null);
                void handleSend(prompt);
              }}
              onDismissTruncated={() => setTruncatedNotice(null)}
            />

            <AgentComposer
              settings={settings}
              locale={locale}
              mode={mode}
              draftSeed={draftSeed}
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
              canDistillSession={canDistillSession}
              queuedPrompts={activeQueuedPrompts}
              queuePaused={isActiveQueuePaused}
              onDraftChange={handleComposerDraftChange}
              onAddContextRef={handleAddContextRef}
              onRemoveContextRef={handleRemoveContextRef}
              onDismissActiveHost={handleDismissActiveHost}
              onSelectModel={handleSelectModel}
              onChangeAutonomy={handleComposerAutonomyChange}
              onOpenCapabilitiesModal={handleOpenCapabilitiesModal}
              onOpenAgentSettings={onOpenAgentSettings}
              onSend={handleComposerSend}
              onStop={handleComposerStop}
              onQueuePrompt={handleComposerQueue}
              onSteerNow={handleComposerSteerNow}
              onSendQueuedNow={handleComposerSendQueuedNow}
              onEditQueued={handleComposerEditQueued}
              onRemoveQueued={handleComposerRemoveQueued}
              onClearQueue={handleComposerClearQueue}
              onSendNextQueued={handleComposerSendNextQueued}
            />
          </>
        )}

        {(capsModalOpen || capsModalMounted) && (
          <Suspense fallback={null}>
            <LazyAgentCapabilitiesModal
              open={capsModalOpen}
              settings={settings}
              locale={locale}
              onOpenChange={setCapsModalOpen}
              onToggleCapability={handleToggleCapability}
              onOpenFullSettings={onOpenAgentSettings}
            />
          </Suspense>
        )}
      </aside>

      <AgentForkConfirmDialog
        locale={locale}
        target={forkConfirmTarget}
        busy={forkBusy}
        error={forkError}
        onDismiss={() => {
          setForkConfirmTarget(null);
          setForkError('');
        }}
        onConfirm={executeConfirmedFork}
      />
    </>
  );
}

export const AgentDrawer = memo(AgentDrawerImpl);
AgentDrawer.displayName = 'AgentDrawer';
