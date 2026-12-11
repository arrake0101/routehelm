import type * as React from 'react';
import {
  forwardRef,
  lazy,
  memo,
  Suspense,
  useCallback,
  useEffect,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
} from 'react';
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
  queueKeyForSession,
  type AgentDrawerProps,
  type AgentUiNavDirective,
  type ForkConfirmTarget,
} from './agentDrawerHelpers';
import {
  clampDrawerWidth,
  DEFAULT_DRAWER_WIDTH_PX,
  useAgentSessionStore,
  useAgentStoreSelector,
  writeStoredModelSelection,
  type TruncatedNoticeState,
} from './agentSessionStore';
import { AgentHitlActionContext } from './HitlApprovalCard';
import { findPendingRunbookChoice, parseRunbookChoiceReply } from './RunbookSheetCard';
import { AgentWorkflowCardContext } from './ToolTraceCollapsible';
import { useAgentDrawerContextSync } from './useAgentDrawerContextSync';
import { useAgentDrawerSubscriptions } from './useAgentDrawerSubscriptions';
import { useAgentHitlActions } from './useAgentHitlActions';
import { useAgentPromptQueue } from './useAgentPromptQueue';

export type { AgentDrawerProps, AgentUiNavDirective };

export interface AgentDrawerHandle {
  startNewChat: () => void;
  selectSession: (sessionId: string) => void;
  togglePinSession: (session: AgentSession) => Promise<void>;
  renameSession: (sessionId: string, title: string) => Promise<void>;
  toggleArchiveSession: (session: AgentSession) => Promise<void>;
  deleteSession: (sessionId: string) => Promise<void>;
  batchArchiveSessions: (sessions: AgentSession[], archived: boolean) => Promise<void>;
  batchUnpinSessions: (sessions: AgentSession[]) => Promise<void>;
  batchDeleteSessions: (sessionIds: string[]) => Promise<void>;
  exportSession: (sessionId: string, format: 'md' | 'json') => Promise<void>;
  compactActiveSession: () => Promise<void>;
  refreshHistorySessions: (override?: {
    category?: 'all' | AgentSessionCategory;
    query?: string;
    showArchived?: boolean;
  }) => Promise<void>;
}

const EMPTY_MESSAGES: UIMessage[] = [];

function messageContentWeight(msg: UIMessage): number {
  let weight = msg.plainText ? msg.plainText.length : 0;
  for (const part of msg.parts) {
    weight += 1;
    if (part.text) weight += part.text.length;
    if (part.command) weight += part.command.length;
    if (part.summary) weight += part.summary.length;
    if (part.result !== undefined) weight += 16;
  }
  return weight;
}

function mergeDetailMessagesWithLiveCache(
  detailMsgs: UIMessage[],
  cachedMsgs: UIMessage[],
): UIMessage[] {
  if (cachedMsgs.length === 0) return detailMsgs;
  const cachedTail = cachedMsgs[cachedMsgs.length - 1];
  if (!cachedTail || cachedTail.role !== 'assistant') return detailMsgs;
  const cachedWeight = messageContentWeight(cachedTail);
  const existingIdx = detailMsgs.findIndex((m) => m.id === cachedTail.id);
  if (existingIdx >= 0) {
    if (cachedWeight > messageContentWeight(detailMsgs[existingIdx])) {
      const next = [...detailMsgs];
      next[existingIdx] = cachedTail;
      return next;
    }
    return detailMsgs;
  }
  const detailTail = detailMsgs[detailMsgs.length - 1];
  if (!detailTail || detailTail.role === 'user') {
    return [...detailMsgs, cachedTail];
  }
  if (detailTail.role === 'assistant' && cachedWeight > messageContentWeight(detailTail)) {
    const next = [...detailMsgs];
    next[next.length - 1] = cachedTail;
    return next;
  }
  return detailMsgs;
}

const AgentDrawerImpl = forwardRef<AgentDrawerHandle, AgentDrawerProps>(function AgentDrawerImpl(
  {
    open,
    mode = 'drawer',
    settings,
    locale,
    credentials,
    focusedHostId = '',
    sidebarHost,
    hideDesktopNewChat = false,
    hideDesktopHistoryToggle = false,
    mobileHeaderLeft,
    desktopHeaderLeft,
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
    drawerWidthPx: propDrawerWidthPx,
    onResizeDrawerWidth,
    onResetDrawerWidth,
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
  },
  ref,
): React.ReactElement {
  const isWorkspace = mode === 'workspace';
  const store = useAgentSessionStore();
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
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const transport = useMemo(() => createRouteHelmChatTransport(), []);

  const initialPrimary = settings.agent.routing.primary || 'magpie-local';
  const initialModel =
    settings.agent.providers[initialPrimary]?.models?.[0] ||
    (initialPrimary === 'magpie-local' ? 'magpie-default' : '');

  const activeSessionId = useAgentStoreSelector(store, (s) => s.activeSessionId);
  const allSessions = useAgentStoreSelector(store, (s) => s.allSessions);
  const historySessions = useAgentStoreSelector(store, (s) => s.historySessions);
  const runningRunsBySession = useAgentStoreSelector(store, (s) => s.runningRunsBySession);
  const hosts = useAgentStoreSelector(store, (s) => s.hosts);
  const contextRefs = useAgentStoreSelector(store, (s) => s.contextRefs);
  const dismissedFocusedHostIdsArr = useAgentStoreSelector(store, (s) => s.dismissedFocusedHostIds);
  const rescueContext = useAgentStoreSelector(store, (s) => s.rescueContext);
  const storeSelectedProviderId = useAgentStoreSelector(store, (s) => s.selectedProviderId);
  const storeSelectedModelId = useAgentStoreSelector(store, (s) => s.selectedModelId);
  const hasManualModelOverride = useAgentStoreSelector(store, (s) => s.hasManualModelOverride);
  const unreadCron = useAgentStoreSelector(store, (s) => s.unreadCronCount);
  const storeDrawerWidthPx = useAgentStoreSelector(store, (s) => s.drawerWidthPx);
  const collapsedDateGroups = useAgentStoreSelector(store, (s) => s.collapsedDateGroups);
  const activeKey = queueKeyForSession(activeSessionId);
  const messages = useAgentStoreSelector(store, (s) => s.messagesBySession[activeKey] ?? EMPTY_MESSAGES);
  const truncatedNotice = useAgentStoreSelector(
    store,
    (s) => s.truncatedNoticeBySession[activeKey] ?? null,
  );
  const streamError = useAgentStoreSelector(store, (s) => s.streamErrorBySession[activeKey] ?? '');

  const selectedProviderId = storeSelectedProviderId || initialPrimary;
  const selectedModelId = storeSelectedModelId || initialModel;
  const effectiveDrawerWidthPx = propDrawerWidthPx ?? storeDrawerWidthPx;

  const hasEverOpenedRef = useRef(open);
  if (open) {
    hasEverOpenedRef.current = true;
  }
  const prevOpenRef = useRef(open);
  const [restoreScrollNonce, setRestoreScrollNonce] = useState(0);
  const [resizingDrawer, setResizingDrawer] = useState(false);

  const [view, setView] = useState<'chat' | 'history'>('chat');
  const viewRef = useRef(view);
  viewRef.current = view;
  const [capsModalOpen, setCapsModalOpen] = useState(false);
  const [capsModalMounted, setCapsModalMounted] = useState(false);

  useEffect(() => {
    if (capsModalOpen) setCapsModalMounted(true);
  }, [capsModalOpen]);

  const [composerFocusTick, setComposerFocusTick] = useState(0);
  const initialBootDraft = legacyPromptSeed || store.getSnapshot().draft || initialDraft || '';
  const [draftSeed, setDraftSeed] = useState<{ nonce: number; text: string } | null>(() =>
    initialBootDraft ? { nonce: 1, text: initialBootDraft } : null,
  );
  const liveDraftRef = useRef(initialBootDraft);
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

  const prevInitialDraftPropRef = useRef(initialDraft);
  useEffect(() => {
    if (initialDraft !== prevInitialDraftPropRef.current) {
      prevInitialDraftPropRef.current = initialDraft;
      if (initialDraft !== liveDraftRef.current) {
        liveDraftRef.current = initialDraft;
        store.setDraft(initialDraft);
        draftSeedNonceRef.current += 1;
        setDraftSeed({ nonce: draftSeedNonceRef.current, text: initialDraft });
      }
    }
  }, [initialDraft, store]);

  const hydratedInitialRefsRef = useRef(false);
  useEffect(() => {
    if (hydratedInitialRefsRef.current) return;
    hydratedInitialRefsRef.current = true;
    if (
      sharedContextRefs &&
      sharedContextRefs.length > 0 &&
      store.getSnapshot().contextRefs.length === 0
    ) {
      store.setContextRefs([...sharedContextRefs]);
    }
  }, [sharedContextRefs, store]);

  const applyDraftSeed = useCallback(
    (text: string) => {
      liveDraftRef.current = text;
      store.setDraft(text);
      draftSeedNonceRef.current += 1;
      setDraftSeed({ nonce: draftSeedNonceRef.current, text });
      onDraftChangeRef.current?.(text);
    },
    [store],
  );

  const [pendingSeedCard, setPendingSeedCard] = useState(legacyPromptSeed || '');
  const [localCredentials, setLocalCredentials] = useState<CredentialMeta[]>([]);
  const [workflows, setWorkflows] = useState<Array<{ id: string; name: string }>>([]);
  const [magpie, setMagpie] = useState<MagpieStatus | null>(null);
  const [catalog, setCatalog] = useState<ModelsDevCatalog | null>(null);
  const [streamingRunId, setStreamingRunId] = useState<string>(
    () => (activeSessionId ? runningRunsBySession[activeSessionId] || '' : ''),
  );
  const [sending, setSending] = useState(false);
  const [compacting, setCompacting] = useState(false);
  const [busyHistorySessionId, setBusyHistorySessionId] = useState('');
  const [historyError, setHistoryError] = useState('');
  const [exportBanner, setExportBanner] = useState<string>('');
  const exportBannerTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [historyCategory, setHistoryCategory] = useState<'all' | AgentSessionCategory>('all');
  const [historyQuery, setHistoryQuery] = useState('');
  const [historyShowArchived, setHistoryShowArchived] = useState(false);
  const [editingTitle, setEditingTitle] = useState(false);
  const [titleDraft, setTitleDraft] = useState('');
  const [renamingTitle, setRenamingTitle] = useState(false);

  const [forkConfirmTarget, setForkConfirmTarget] = useState<ForkConfirmTarget | null>(null);
  const [forkBusy, setForkBusy] = useState(false);
  const [forkError, setForkError] = useState('');

  const activeSessionIdRef = useRef(activeSessionId);
  activeSessionIdRef.current = activeSessionId;
  const messagesRef = useRef(messages);
  messagesRef.current = messages;
  const allSessionsRef = useRef(allSessions);
  allSessionsRef.current = allSessions;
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
  const abortedEpochsRef = useRef<Set<number>>(new Set());
  const finishedRunsRef = useRef<Set<string>>(new Set());
  const sessionsFetchSeqRef = useRef(0);
  const externalFilterRef = useRef<{
    category: 'all' | AgentSessionCategory;
    query: string;
    showArchived: boolean;
  } | null>(null);
  const resizeCleanupRef = useRef<(() => void) | null>(null);
  const lastAppliedSeedNonceRef = useRef<number | null>(null);
  const sidebarInjectedHostRefIdRef = useRef<string | null>(null);
  const hasLoadedHostsRef = useRef(store.getSnapshot().hostsLoaded);
  const lastHydratedSharedSessionIdRef = useRef<string>('');
  const lastHydratedSharedSyncNonceRef = useRef<number>(0);
  const lastSyncedContextRefsRef = useRef<AgentContextRef[]>(sharedContextRefs ?? contextRefs);
  const localeRef = useRef(locale);
  localeRef.current = locale;

  const showTransientBanner = useCallback((msg: string) => {
    if (exportBannerTimerRef.current !== null) {
      clearTimeout(exportBannerTimerRef.current);
      exportBannerTimerRef.current = null;
    }
    setExportBanner(msg);
    if (msg) {
      exportBannerTimerRef.current = setTimeout(() => {
        setExportBanner('');
        exportBannerTimerRef.current = null;
      }, 3200);
    }
  }, []);

  useEffect(() => {
    return () => {
      if (exportBannerTimerRef.current !== null) {
        clearTimeout(exportBannerTimerRef.current);
        exportBannerTimerRef.current = null;
      }
    };
  }, []);

  useEffect(() => {
    if (!isWorkspace && open && !prevOpenRef.current) {
      setRestoreScrollNonce((n) => n + 1);
    }
    prevOpenRef.current = open;
  }, [isWorkspace, open]);

  const setActiveSessionIdSynced = useCallback(
    (nextId: string) => {
      activeSessionIdRef.current = nextId;
      store.setActiveSessionId(nextId);
      onActiveSessionChangeRef.current?.(nextId);
    },
    [store],
  );

  const setMessages = useCallback(
    (updater: UIMessage[] | ((prev: UIMessage[]) => UIMessage[])) => {
      store.setSessionMessages(activeSessionIdRef.current, updater);
    },
    [store],
  );

  const setHosts = useCallback(
    (list: HostRecord[]) => {
      store.setHosts(list);
    },
    [store],
  );

  const setContextRefs = useCallback(
    (updater: AgentContextRef[] | ((prev: AgentContextRef[]) => AgentContextRef[])) => {
      store.setContextRefs(updater);
    },
    [store],
  );

  const setDismissedFocusedHostIds = useCallback(
    (updater: string[] | ((prev: string[]) => string[])) => {
      store.setDismissedFocusedHostIds(updater);
    },
    [store],
  );

  const setRescueContext = useCallback(
    (ctx: { flowSlug: string; flowRunId?: string; flowStepId?: string } | null) => {
      store.setRescueContext(ctx);
    },
    [store],
  );

  const setTruncatedNotice = useCallback(
    (notice: TruncatedNoticeState | null, targetSessionId?: string) => {
      const sid = targetSessionId !== undefined ? targetSessionId : activeSessionIdRef.current;
      store.setTruncatedNotice(sid, notice);
    },
    [store],
  );

  const setStreamError = useCallback(
    (err: string, targetSessionId?: string) => {
      const sid = targetSessionId !== undefined ? targetSessionId : activeSessionIdRef.current;
      store.setStreamError(sid, err);
    },
    [store],
  );

  const handleToggleDateGroup = useCallback(
    (groupId: string) => {
      store.toggleDateGroupCollapsed(groupId);
    },
    [store],
  );

  const handleComposerDraftChange = useCallback(
    (val: string) => {
      liveDraftRef.current = val;
      store.setDraft(val);
      onDraftChangeRef.current?.(val);
      setPendingSeedCard((prev) => (prev ? '' : prev));
    },
    [store],
  );

  const handleSendRef = useRef<
    | ((
        overridePrompt?: string,
        opts?: AgentComposerSendOptions & {
          skipUserBubble?: boolean;
          retryFromMessageId?: string;
          contextRefsOverride?: AgentContextRef[];
          interrupt?: boolean;
        },
      ) => Promise<boolean>)
    | null
  >(null);
  const handleStopRef = useRef<(() => Promise<void>) | null>(null);
  const handleChangeAutonomyRef = useRef<((next: CanonicalAutonomyMode) => void) | null>(null);
  const handleRewindMessageRef = useRef<((msg: UIMessage) => Promise<void>) | null>(null);
  const handleRegenerateMessageRef = useRef<((msg: UIMessage) => Promise<void>) | null>(null);
  const handleForkRef = useRef<((messageId: string) => void) | null>(null);
  const handleQueuePromptRef = useRef<
    ((draftText: string, opts?: AgentComposerSendOptions) => void) | null
  >(null);
  const handleSteerNowRef = useRef<
    ((draftText: string, opts?: AgentComposerSendOptions) => void) | null
  >(null);
  const handleSendQueuedNowRef = useRef<((queueId: string) => void) | null>(null);
  const handleEditQueuedRef = useRef<((queueId: string) => void) | null>(null);
  const handleMoveQueuedRef = useRef<((queueId: string, dir: 'up' | 'down') => void) | null>(null);
  const handleRemoveQueuedRef = useRef<((queueId: string) => void) | null>(null);
  const handleClearQueueRef = useRef<(() => void) | null>(null);
  const handleSendNextQueuedRef = useRef<(() => void) | null>(null);
  const dispatchNextQueuedRef = useRef<((targetSessionId: string) => void) | null>(null);
  const discardPendingStreamDeltasRef = useRef<() => void>(() => {});
  const flushPendingStreamDeltasRef = useRef<() => void>(() => {});

  const focusedHostRecord = useMemo(
    () =>
      focusedHostId && !dismissedFocusedHostIdsArr.includes(focusedHostId)
        ? hosts.find((h) => h.id === focusedHostId) ?? null
        : null,
    [dismissedFocusedHostIdsArr, focusedHostId, hosts],
  );

  const focusedHostRecordRef = useRef(focusedHostRecord);
  focusedHostRecordRef.current = focusedHostRecord;
  const resolvedActiveFlowRef = useRef(resolvedActiveFlow);
  resolvedActiveFlowRef.current = resolvedActiveFlow;

  const getCurrentDraft = useCallback(() => liveDraftRef.current, []);
  const getEffectiveContextRefs = useCallback(
    () =>
      buildEffectiveSendContextRefs(
        store.getSnapshot().contextRefs,
        false,
        resolvedActiveFlowRef.current,
        focusedHostRecordRef.current,
      ),
    [store],
  );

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
  } = useAgentPromptQueue({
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
    onTriggerSend: triggerSendFromQueue,
  });

  useEffect(() => {
    if (hasManualModelOverride) {
      const curProv = settings.agent.providers[selectedProviderId];
      const isMagpie = selectedProviderId === 'magpie-local' || curProv?.kind === 'magpie';
      // A restored or remembered pick is only honoured while it still resolves:
      // the provider must exist and be enabled, and (for non-Magpie routes) the
      // model must still be in that provider's list. Otherwise the composer
      // would send a model the route no longer serves and fail on every turn.
      const modelStillServed =
        isMagpie ||
        !curProv ||
        !curProv.models ||
        curProv.models.length === 0 ||
        curProv.models.some((m) => m.trim() === selectedModelId.trim());
      if (!isMagpie && (!curProv || !curProv.enabled || !modelStillServed)) {
        const fallbackPid = settings.agent.routing.primary || 'magpie-local';
        const fallbackFirst = settings.agent.providers[fallbackPid]?.models?.[0] || '';
        const fallbackMid =
          fallbackPid === 'magpie-local' &&
          magpie?.detected &&
          magpie.models.length > 0 &&
          (!fallbackFirst || fallbackFirst === 'magpie-default')
            ? magpie.models[0]
            : fallbackFirst || (fallbackPid === 'magpie-local' ? 'magpie-default' : '');
        // Drop the stale preference too, so the next launch does not restore a
        // selection that has already been proven unusable.
        writeStoredModelSelection(null);
        store.setModelSelection(fallbackPid, fallbackMid, false);
      }
      return;
    }
    const pid = settings.agent.routing.primary || 'magpie-local';
    const configuredFirst = settings.agent.providers[pid]?.models?.[0] || '';
    const mid =
      pid === 'magpie-local' &&
      magpie?.detected &&
      magpie.models.length > 0 &&
      (!configuredFirst || configuredFirst === 'magpie-default')
        ? magpie.models[0]
        : configuredFirst || (pid === 'magpie-local' ? 'magpie-default' : '');
    store.setModelSelection(pid, mid, false);
  }, [
    hasManualModelOverride,
    magpie,
    selectedProviderId,
    settings.agent.providers,
    settings.agent.routing.primary,
    store,
  ]);

  useEffect(() => {
    if (hasManualModelOverride) return;
    if (
      magpie?.detected &&
      magpie.models.length > 0 &&
      selectedProviderId === 'magpie-local' &&
      (!selectedModelId || selectedModelId === 'magpie-default')
    ) {
      store.setModelSelection(selectedProviderId, magpie.models[0], false);
    }
  }, [hasManualModelOverride, magpie, selectedProviderId, selectedModelId, store]);

  const refreshUnread = useCallback(async () => {
    try {
      const n = await AgentApi.unreadCronCount();
      store.setUnreadCronCount(n);
      onUnreadCronChange?.(n);
    } catch {
    }
  }, [onUnreadCronChange, store]);

  const refreshSessionsWithFilter = useCallback(
    async (override?: {
      category?: 'all' | AgentSessionCategory;
      query?: string;
      showArchived?: boolean;
    }) => {
      if (override !== undefined) {
        externalFilterRef.current = {
          category: override.category ?? 'all',
          query: override.query ?? '',
          showArchived: Boolean(override.showArchived),
        };
      }
      const activeExternal = externalFilterRef.current;
      const cat = override?.category ?? activeExternal?.category ?? historyCategory;
      const q = override?.query ?? activeExternal?.query ?? historyQuery;
      const arch = override?.showArchived ?? activeExternal?.showArchived ?? historyShowArchived;
      const seq = ++sessionsFetchSeqRef.current;
      const isUnfiltered = cat === 'all' && !q.trim() && !arch;
      const fetchedAtGen = store.getRunningRunGeneration();
      try {
        const list = await AgentApi.listSessions({
          category: cat,
          query: q,
          onlyArchived: arch,
        });
        if (seq !== sessionsFetchSeqRef.current) return;
        if (isUnfiltered) {
          store.setAllSessions(list, fetchedAtGen);
          store.setHistorySessions(list);
        } else {
          store.syncRunningRunsFromSessions(list, fetchedAtGen);
          store.setHistorySessions(list);
          if (store.getSnapshot().allSessions.length === 0) {
            const fullGen = store.getRunningRunGeneration();
            const full = await AgentApi.listSessions({ category: 'all', query: '', onlyArchived: false });
            if (seq === sessionsFetchSeqRef.current) {
              store.setAllSessions(full, fullGen);
            }
          }
        }
      } catch {
      }
    },
    [historyCategory, historyQuery, historyShowArchived, store],
  );

  const refreshSessions = useCallback(async () => {
    await refreshSessionsWithFilter();
  }, [refreshSessionsWithFilter]);

  const loadSession = useCallback(
    async (
      sid: string,
      opts?: { preserveRunningOnSameSession?: boolean; preserveExistingOnError?: boolean },
    ): Promise<AgentSessionDetail | null> => {
      const isSameSession = sid !== '' && sid === activeSessionIdRef.current;
      const preserveRunning = Boolean(opts?.preserveRunningOnSameSession && isSameSession);
      const preserveOnError = Boolean(opts?.preserveExistingOnError || preserveRunning);

      if (!preserveRunning) {
        if (!isSameSession && activeSessionIdRef.current) {
          flushPendingStreamDeltasRef.current();
        } else {
          discardPendingStreamDeltasRef.current();
        }
        sendEpochRef.current += 1;
        pendingNewChatSendRef.current = false;
        interruptingSendRef.current = false;
        const knownRun = sid ? store.getSnapshot().runningRunsBySession[sid] || '' : '';
        streamingRunIdRef.current = knownRun;
        setStreamingRunId(knownRun);
        sendingRef.current = false;
        setSending(false);
      }

      const epoch = sendEpochRef.current;
      if (!sid) {
        store.setLoadingSessionId('');
        setActiveSessionIdSynced('');
        store.setSessionMessages('', []);
        store.setTruncatedNotice('', null);
        return null;
      }

      if (!isSameSession) {
        setActiveSessionIdSynced(sid);
      }
      store.setLoadingSessionId(sid);

      try {
        const detail = await AgentApi.getSession(sid);
        if (epoch !== sendEpochRef.current) return null;
        store.setLoadingSessionId('');
        setActiveSessionIdSynced(detail.session.id);
        store.upsertSessionMeta(detail.session);
        const backendActiveRun =
          typeof detail.activeRunId === 'string' ? detail.activeRunId.trim() : '';
        const isRunStillActive = Boolean(
          backendActiveRun && !finishedRunsRef.current.has(backendActiveRun),
        );
        const nextMessages = isRunStillActive
          ? mergeDetailMessagesWithLiveCache(
              detail.messages,
              store.getSnapshot().messagesBySession[detail.session.id] ?? EMPTY_MESSAGES,
            )
          : detail.messages;
        store.setSessionMessages(detail.session.id, nextMessages);
        if (isRunStillActive) {
          store.setSessionRunningRun(detail.session.id, backendActiveRun);
          streamingRunIdRef.current = backendActiveRun;
          setStreamingRunId(backendActiveRun);
        } else if (!preserveRunning) {
          store.setSessionRunningRun(detail.session.id, '');
          streamingRunIdRef.current = '';
          setStreamingRunId('');
        }
        if (detail.session.unread) {
          store.patchSessionMeta(detail.session.id, { unread: false });
          await AgentApi.markSessionRead(sid);
          void refreshUnread();
        }
        // Follow the session's own route: a conversation that was held with a
        // particular provider+model reopens on it, rather than inheriting
        // whatever the composer happened to show. Sessions that never recorded
        // a route fall through to the routing default (handled by the effect
        // above) instead of being pinned to an empty selection.
        const sessionProvider = (detail.session.providerId || '').trim();
        const sessionModel = (detail.session.modelId || '').trim();
        if (sessionProvider && sessionModel) {
          // Per-session route, not a preference: show it without rewriting the
          // remembered launch selection.
          store.setModelSelection(sessionProvider, sessionModel, true);
        }
        return detail;
      } catch {
        if (epoch !== sendEpochRef.current) return null;
        store.setLoadingSessionId('');
        if (preserveOnError) {
          store.setStreamError(sid, translate(localeRef.current, 'agent.drawer.loadErrorPreserved'));
        } else {
          setActiveSessionIdSynced('');
          store.setSessionMessages('', []);
        }
        return null;
      }
    },
    [refreshUnread, setActiveSessionIdSynced, store],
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

  const {
    batchExcludedIds,
    batchBusy,
    resetBatchExcludedIds,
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
    activeSessionId,
    activeSessionIdRef,
    setMessages,
    setStreamError,
  });

  const discardPendingStreamDeltasSafe = useCallback(() => {
    discardPendingStreamDeltasRef.current();
  }, []);

  useAgentDrawerContextSync({
    store,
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
    sendingRef,
    interruptingSendRef,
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
    resetBatchExcludedIds,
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
    setSending,
    setStreamError,
    setTruncatedNotice,
    setPendingSeedCard,
    setRescueContext,
    setContextRefs,
    setDismissedFocusedHostIds,
    setEditingTitle,
    setForkConfirmTarget,
    setForkError,
  });

  const { flushPendingStreamDeltas, discardPendingStreamDeltas } = useAgentDrawerSubscriptions({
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
  });
  discardPendingStreamDeltasRef.current = discardPendingStreamDeltas;
  flushPendingStreamDeltasRef.current = flushPendingStreamDeltas;

  const handleCopyMessage = useCallback((txt: string) => {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(txt).catch(() => {});
    }
  }, []);

  const handleStableRewind = useCallback((msg: UIMessage) => {
    void handleRewindMessageRef.current?.(msg);
  }, []);

  const handleStableRegenerate = useCallback((msg: UIMessage) => {
    void handleRegenerateMessageRef.current?.(msg);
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

  const handleComposerMoveQueued = useCallback((queueId: string, dir: 'up' | 'down') => {
    handleMoveQueuedRef.current?.(queueId, dir);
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

  const handleAddContextRef = useCallback(
    (refItem: AgentContextRef) => {
      setContextRefs((prev) => (prev.some((x) => x.id === refItem.id) ? prev : [...prev, refItem]));
      if (refItem.type === 'host' && refItem.hostId) {
        setDismissedFocusedHostIds((prev) => prev.filter((id) => id !== refItem.hostId));
      }
    },
    [setContextRefs, setDismissedFocusedHostIds],
  );

  const handleRemoveContextRef = useCallback(
    (id: string) => {
      setContextRefs((prev) => prev.filter((x) => x.id !== id));
      if (sidebarInjectedHostRefIdRef.current === id) {
        sidebarInjectedHostRefIdRef.current = null;
        onClearSidebarHost?.();
      }
    },
    [onClearSidebarHost, setContextRefs],
  );

  const handleDismissActiveHost = useCallback(
    (hid: string) => {
      setDismissedFocusedHostIds((prev) => (prev.includes(hid) ? prev : [...prev, hid]));
    },
    [setDismissedFocusedHostIds],
  );

  const handleSelectModel = useCallback(
    (pid: string, mid: string) => {
      // The only path that records a durable preference: the user clicked a
      // model in the picker.
      store.rememberModelSelection(pid, mid);
    },
    [store],
  );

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
    [setMessages],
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

  const handleScrollSnapshot = useCallback(
    (scrollTop: number, isAtBottom: boolean) => {
      store.setScrollState(activeSessionIdRef.current, scrollTop, isAtBottom);
    },
    [store],
  );

  const handleResizePointerDown = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      if (isWorkspace) return;
      e.preventDefault();
      resizeCleanupRef.current?.();
      const startX = e.clientX;
      const startW = effectiveDrawerWidthPx;
      setResizingDrawer(true);
      const onMove = (ev: PointerEvent) => {
        const nextW = clampDrawerWidth(startW + (startX - ev.clientX));
        store.setDrawerWidthPx(nextW);
        onResizeDrawerWidth?.(nextW);
      };
      const cleanup = () => {
        setResizingDrawer(false);
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', cleanup);
        window.removeEventListener('pointercancel', cleanup);
        if (resizeCleanupRef.current === cleanup) {
          resizeCleanupRef.current = null;
        }
      };
      resizeCleanupRef.current = cleanup;
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', cleanup);
      window.addEventListener('pointercancel', cleanup);
    },
    [effectiveDrawerWidthPx, isWorkspace, onResizeDrawerWidth, store],
  );

  useEffect(() => {
    return () => {
      resizeCleanupRef.current?.();
    };
  }, []);

  const handleResizeDoubleClick = useCallback(() => {
    store.setDrawerWidthPx(DEFAULT_DRAWER_WIDTH_PX);
    onResetDrawerWidth?.();
  }, [onResetDrawerWidth, store]);

  useEffect(() => {
    if (isWorkspace || !open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented || e.isComposing) return;
      if (editingTitleRef.current) return;
      if (capsModalOpen || forkConfirmTarget) return;
      if (
        typeof document !== 'undefined' &&
        document.querySelector(
          '[data-slot="popover-popup"], [data-slot="menu-popup"], [data-slot="dialog-popup"], [data-slot="select-popup"], [data-testid="agent-slash-popover"], [data-testid="agent-mention-popover"]',
        )
      ) {
        return;
      }
      const activeEl =
        e.target instanceof HTMLElement
          ? e.target
          : typeof document !== 'undefined' && document.activeElement instanceof HTMLElement
            ? document.activeElement
            : null;
      if (
        activeEl &&
        (activeEl.tagName === 'TEXTAREA' ||
          activeEl.tagName === 'INPUT' ||
          activeEl.isContentEditable)
      ) {
        activeEl.blur();
        e.preventDefault();
        return;
      }
      e.preventDefault();
      if (viewRef.current === 'history') {
        setView('chat');
      } else {
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [capsModalOpen, forkConfirmTarget, isWorkspace, onClose, open]);

  const activeSession =
    allSessions.find((s) => s.id === activeSessionId) ??
    historySessions.find((s) => s.id === activeSessionId);
  const headerTitle =
    view === 'history'
      ? t('core.agent.drawer.history')
      : activeSession?.title || t('core.agent.drawer.title');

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
  ): Promise<boolean> => {
    if (sendingRef.current && !opts?.interrupt) return false;
    const text = (overridePrompt ?? '').trim();
    if (!text) return false;

    if (!opts?.skipUserBubble && !opts?.retryFromMessageId && !opts?.interrupt) {
      const pendingChoice = findPendingRunbookChoice(messagesRef.current);
      const parsedChoice = pendingChoice ? parseRunbookChoiceReply(text) : null;
      if (pendingChoice && parsedChoice) {
        sendingRef.current = true;
        setSending(true);
        setStreamError('');
        setPendingSeedCard('');
        liveDraftRef.current = '';
        store.setDraft('');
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
          if (epoch !== sendEpochRef.current) return true;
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
            return false;
          }
        } catch (e) {
          if (epoch === sendEpochRef.current) {
            setMessages((prev) => prev.filter((m) => m.id !== replyUserId));
            applyDraftSeed(text);
            setStreamError(e instanceof Error ? e.message : String(e));
          }
          return false;
        } finally {
          if (epoch === sendEpochRef.current) {
            sendingRef.current = false;
            setSending(false);
          }
        }
        return true;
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
    liveDraftRef.current = '';
    store.setDraft('');
    onDraftChangeRef.current?.('');
    setRescueContext(null);
    setTruncatedNotice(null);
    setForkConfirmTarget(null);
    setForkError('');

    const activeQKey = queueKeyForSession(activeSessionIdRef.current);
    setPausedQueueSessions((prev) => (prev[activeQKey] ? { ...prev, [activeQKey]: false } : prev));

    const effectiveRefs = buildEffectiveSendContextRefs(
      opts?.contextRefsOverride ?? contextRefs,
      opts?.contextRefsOverride !== undefined,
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
        if (abortedEpochsRef.current.has(epoch) && ack?.runId) {
          abortedEpochsRef.current.delete(epoch);
          finishedRunsRef.current.add(ack.runId);
          if (ack.sessionId) {
            store.setSessionRunningRun(ack.sessionId, '');
          }
          void transport.abort(ack.runId).catch(() => {});
        }
        return true;
      }
      interruptingSendRef.current = false;
      pendingNewChatSendRef.current = false;
      const latchedDifferent =
        wasEmptySession &&
        activeSessionIdRef.current !== '' &&
        activeSessionIdRef.current !== ack.sessionId;
      if (wasEmptySession && ack.sessionId) {
        const pendingMsgs = store.getSnapshot().messagesBySession[queueKeyForSession('')] ?? [];
        if (pendingMsgs.length > 0 && !(ack.sessionId in store.getSnapshot().messagesBySession)) {
          store.setSessionMessages(ack.sessionId, pendingMsgs);
        }
      }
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
        store.setSessionRunningRun(ack.sessionId, ack.runId);
        streamingRunIdRef.current = ack.runId;
        setStreamingRunId(ack.runId);
      }
      if (latchedDifferent) {
        void loadSessionRef.current(ack.sessionId, { preserveExistingOnError: true });
      }
      void refreshSessions();
      return true;
    } catch (e) {
      if (epoch !== sendEpochRef.current) {
        abortedEpochsRef.current.delete(epoch);
        return false;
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
      return false;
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
    const curSid = activeSessionIdRef.current;
    const qKey = queueKeyForSession(curSid);
    if ((queuesBySessionRef.current[qKey]?.length ?? 0) > 0) {
      setPausedQueueSessions((prev) => ({ ...prev, [qKey]: true }));
    }
    if (!rid) {
      if (sendingRef.current) {
        abortedEpochsRef.current.add(sendEpochRef.current);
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
      if (curSid) {
        store.setSessionRunningRun(curSid, '');
      }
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
        const nextRefs = targetUserMsg.contextRefs ? [...targetUserMsg.contextRefs] : [];
        setContextRefs(nextRefs);
        if (
          sidebarInjectedHostRefIdRef.current &&
          !nextRefs.some((r) => r.id === sidebarInjectedHostRefIdRef.current)
        ) {
          sidebarInjectedHostRefIdRef.current = null;
          onClearSidebarHost?.();
        }
        setComposerFocusTick((v) => v + 1);
      }
      void refreshSessions();
    } catch (e) {
      setStreamError(e instanceof Error ? e.message : String(e));
    } finally {
      rewindingRef.current = false;
    }
  };

  const handleRegenerateMessage = async (assistantMsg: UIMessage) => {
    const targetSid = activeSessionIdRef.current;
    if (!targetSid || streamingRunIdRef.current || sendingRef.current) return;
    const prevSnapshot = messagesRef.current;
    const idx = prevSnapshot.findIndex((m) => m.id === assistantMsg.id);
    if (idx < 0) return;
    let prevUser: UIMessage | undefined;
    for (let i = idx - 1; i >= 0; i -= 1) {
      if (prevSnapshot[i].role === 'user') {
        prevUser = prevSnapshot[i];
        break;
      }
    }
    if (!prevUser) return;
    const prompt =
      prevUser.plainText ||
      prevUser.parts
        .filter((p) => p.type === 'text' && p.text)
        .map((p) => p.text)
        .join('\n');
    if (!prompt.trim()) return;
    setMessages((prev) => prev.filter((m) => m.id !== assistantMsg.id));
    const ok = await handleSend(prompt, {
      skipUserBubble: true,
      retryFromMessageId: assistantMsg.id,
      contextRefsOverride: prevUser.contextRefs ? [...prevUser.contextRefs] : [],
    });
    if (!ok && activeSessionIdRef.current === targetSid) {
      setMessages((prev) =>
        prev.some((m) => m.id === assistantMsg.id) ? prev : prevSnapshot,
      );
    }
  };

  const handleRetryLastTurn = async () => {
    if (streamingRunIdRef.current || sendingRef.current || rewindingRef.current) return;
    const curMsgs = messagesRef.current;
    if (curMsgs.length === 0) return;
    const last = curMsgs[curMsgs.length - 1];
    if (last.role === 'assistant') {
      await handleRegenerateMessage(last);
      return;
    }
    if (last.role === 'user') {
      const prompt =
        last.plainText ||
        last.parts
          .filter((p) => p.type === 'text' && p.text)
          .map((p) => p.text)
          .join('\n');
      if (!prompt.trim()) return;
      const targetSid = activeSessionIdRef.current;
      const refsOverride = last.contextRefs ? [...last.contextRefs] : [];
      if (targetSid && last.id && !last.id.startsWith('optimistic-user-')) {
        rewindingRef.current = true;
        setStreamError('');
        try {
          discardPendingStreamDeltas();
          const rewound = await AgentApi.rewindSession(targetSid, last.id);
          if (activeSessionIdRef.current !== targetSid) return;
          setMessages(rewound.messages);
        } catch (e) {
          setStreamError(e instanceof Error ? e.message : String(e));
          return;
        } finally {
          rewindingRef.current = false;
        }
      } else {
        setMessages((prev) => prev.filter((m) => m.id !== last.id));
      }
      await handleSend(prompt, {
        contextRefsOverride: refsOverride,
      });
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
      store.upsertSessionMeta(forked.session);
      setActiveSessionIdSynced(forked.session.id);
      store.setSessionMessages(forked.session.id, forked.messages);
      setTruncatedNotice(null, forked.session.id);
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

  const handleCompactActive = useCallback(async () => {
    const sid = activeSessionIdRef.current;
    if (!sid || compactingRef.current) return;
    compactingRef.current = true;
    setCompacting(true);
    try {
      const detail = await AgentApi.compactSession(sid);
      store.setSessionMessages(sid, detail.messages);
      showTransientBanner(translate(localeRef.current, 'agent.drawer.compactSuccess'));
      void refreshSessions();
    } catch (e) {
      setStreamError(e instanceof Error ? e.message : String(e));
    } finally {
      compactingRef.current = false;
      setCompacting(false);
    }
  }, [refreshSessions, setStreamError, showTransientBanner, store]);

  const handleProposeHighRiskSettingsPatch = async (
    ops: Array<{ path: string; value: unknown }>,
  ): Promise<boolean> => {
    try {
      const out = await SettingsApi.patch({
        caller: 'user',
        ops,
      });
      if (out?.hitlCard) {
        onSettingsHitlRequired?.(out.hitlCard);
        return true;
      }
      return false;
    } catch (e) {
      const err = e as Error & { details?: { hitlCard?: HITLApprovalCard } };
      if (err.details?.hitlCard) {
        onSettingsHitlRequired?.(err.details.hitlCard);
        return true;
      }
      setStreamError(e instanceof Error ? e.message : String(e));
      return false;
    }
  };

  const handleChangeAutonomy = (next: CanonicalAutonomyMode) => {
    void handleProposeHighRiskSettingsPatch([{ path: 'agent.autonomy', value: next }]);
  };

  handleSendRef.current = handleSend;
  handleStopRef.current = handleStop;
  handleChangeAutonomyRef.current = handleChangeAutonomy;
  handleRewindMessageRef.current = handleRewindMessage;
  handleRegenerateMessageRef.current = handleRegenerateMessage;
  handleForkRef.current = requestForkConfirmation;
  handleQueuePromptRef.current = handleQueuePrompt;
  handleSteerNowRef.current = handleSteerNow;
  handleSendQueuedNowRef.current = handleSendQueuedNow;
  handleEditQueuedRef.current = handleEditQueued;
  handleMoveQueuedRef.current = handleMoveQueued;
  handleRemoveQueuedRef.current = handleRemoveQueued;
  handleClearQueueRef.current = handleClearQueue;
  handleSendNextQueuedRef.current = handleSendNextQueued;

  const handleToggleCapability = (key: keyof AgentCapabilities, next: boolean) => {
    void handleProposeHighRiskSettingsPatch([{ path: `agent.capabilities.${key}`, value: next }]).then(
      (openedHitl) => {
        if (openedHitl) {
          setCapsModalOpen(false);
        }
      },
    );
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
      store.patchSessionMeta(sid, {
        title: updated.title || cleaned,
        ...(updated.updatedAt ? { updatedAt: updated.updatedAt } : {}),
      });
      setEditingTitle(false);
      void refreshSessions();
    } catch (e) {
      setStreamError(e instanceof Error ? e.message : String(e));
    } finally {
      setRenamingTitle(false);
    }
  };

  const startNewChat = useCallback(() => {
    if (activeSessionIdRef.current) {
      flushPendingStreamDeltas();
    } else {
      discardPendingStreamDeltas();
    }
    setEditingTitle(false);
    setView('chat');
    sendEpochRef.current += 1;
    pendingNewChatSendRef.current = false;
    interruptingSendRef.current = false;
    sendingRef.current = false;
    setSending(false);
    lastHydratedSharedSessionIdRef.current = '';
    store.setLoadingSessionId('');
    setActiveSessionIdSynced('');
    streamingRunIdRef.current = '';
    setStreamingRunId('');
    store.clearNewChatTransientState();
    setPendingSeedCard('');
    setRescueContext(null);
    setForkConfirmTarget(null);
    setForkError('');
    resetBatchExcludedIds();
    setContextRefs([]);
    applyDraftSeed('');
    sidebarInjectedHostRefIdRef.current = null;
    setDismissedFocusedHostIds([]);
    setComposerFocusTick((v) => v + 1);
    onNewChat?.();
  }, [
    applyDraftSeed,
    discardPendingStreamDeltas,
    flushPendingStreamDeltas,
    onNewChat,
    resetBatchExcludedIds,
    setActiveSessionIdSynced,
    setContextRefs,
    setDismissedFocusedHostIds,
    setRescueContext,
    store,
  ]);

  const performPinToggle = useCallback(
    async (s: AgentSession) => {
      const updated = await AgentApi.updateSession({ sessionId: s.id, pinned: !s.pinned });
      store.patchSessionMeta(s.id, { pinned: updated.pinned, updatedAt: updated.updatedAt });
      await refreshSessions();
    },
    [refreshSessions, store],
  );

  const performRename = useCallback(
    async (sid: string, title: string) => {
      const updated = await AgentApi.renameSession(sid, title);
      store.patchSessionMeta(sid, { title: updated.title, updatedAt: updated.updatedAt });
      await refreshSessions();
    },
    [refreshSessions, store],
  );

  const performArchiveToggle = useCallback(
    async (s: AgentSession) => {
      const updated = await AgentApi.updateSession({ sessionId: s.id, archived: !s.archived });
      store.patchSessionMeta(s.id, { archived: updated.archived, updatedAt: updated.updatedAt });
      await refreshSessions();
    },
    [refreshSessions, store],
  );

  const performDelete = useCallback(
    async (sid: string) => {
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
      await AgentApi.deleteSession(sid);
      store.removeSessionMeta(sid);
      if (sid === activeSessionIdRef.current) {
        lastHydratedSharedSessionIdRef.current = '';
        setActiveSessionIdSynced('');
        store.setSessionMessages('', []);
      }
      await refreshSessions();
    },
    [discardPendingStreamDeltas, refreshSessions, setActiveSessionIdSynced, store],
  );

  const performBatchArchive = useCallback(
    async (sessions: AgentSession[], archived: boolean) => {
      const targets = sessions.filter((s) => Boolean(s.archived) !== archived);
      if (targets.length === 0) return;
      let firstErr: unknown = null;
      for (const s of targets) {
        try {
          const updated = await AgentApi.updateSession({ sessionId: s.id, archived });
          store.patchSessionMeta(s.id, {
            archived: updated.archived,
            updatedAt: updated.updatedAt,
          });
        } catch (e) {
          if (!firstErr) firstErr = e;
        }
      }
      await refreshSessions();
      if (firstErr) throw firstErr;
    },
    [refreshSessions, store],
  );

  const performBatchUnpin = useCallback(
    async (sessions: AgentSession[]) => {
      const targets = sessions.filter((s) => Boolean(s.pinned));
      if (targets.length === 0) return;
      let firstErr: unknown = null;
      for (const s of targets) {
        try {
          const updated = await AgentApi.updateSession({ sessionId: s.id, pinned: false });
          store.patchSessionMeta(s.id, {
            pinned: updated.pinned,
            updatedAt: updated.updatedAt,
          });
        } catch (e) {
          if (!firstErr) firstErr = e;
        }
      }
      await refreshSessions();
      if (firstErr) throw firstErr;
    },
    [refreshSessions, store],
  );

  const performBatchDelete = useCallback(
    async (sessionIds: string[]) => {
      const uniqueIds = Array.from(new Set(sessionIds.filter(Boolean)));
      if (uniqueIds.length === 0) return;
      const deletingActive = uniqueIds.includes(activeSessionIdRef.current);
      if (deletingActive) {
        discardPendingStreamDeltas();
        sendEpochRef.current += 1;
        pendingNewChatSendRef.current = false;
        interruptingSendRef.current = false;
        streamingRunIdRef.current = '';
        setStreamingRunId('');
        sendingRef.current = false;
        setSending(false);
      }
      let firstErr: unknown = null;
      let activeDeleted = false;
      for (const sid of uniqueIds) {
        try {
          await AgentApi.deleteSession(sid);
          store.removeSessionMeta(sid);
          if (sid === activeSessionIdRef.current) {
            activeDeleted = true;
          }
        } catch (e) {
          if (!firstErr) firstErr = e;
        }
      }
      if (activeDeleted) {
        lastHydratedSharedSessionIdRef.current = '';
        setActiveSessionIdSynced('');
        store.setSessionMessages('', []);
      }
      await refreshSessions();
      if (firstErr) throw firstErr;
    },
    [discardPendingStreamDeltas, refreshSessions, setActiveSessionIdSynced, store],
  );

  const performExport = useCallback(
    async (sid: string, fmt: 'md' | 'json') => {
      const res = await AgentApi.exportSession(sid, fmt);
      if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
        void navigator.clipboard.writeText(res.content).catch(() => {});
      }
      showTransientBanner(
        translate(localeRef.current, 'core.agent.drawer.exportedNotice', {
          filename: res.filename,
          count: res.content.length,
        }),
      );
    },
    [showTransientBanner],
  );

  useImperativeHandle(
    ref,
    () => ({
      startNewChat,
      selectSession: (sid: string) => {
        setView('chat');
        void loadSession(sid, {
          preserveRunningOnSameSession: sid === activeSessionIdRef.current,
          preserveExistingOnError: true,
        });
      },
      togglePinSession: performPinToggle,
      renameSession: performRename,
      toggleArchiveSession: performArchiveToggle,
      deleteSession: performDelete,
      batchArchiveSessions: performBatchArchive,
      batchUnpinSessions: performBatchUnpin,
      batchDeleteSessions: performBatchDelete,
      exportSession: performExport,
      compactActiveSession: handleCompactActive,
      refreshHistorySessions: refreshSessionsWithFilter,
    }),
    [
      handleCompactActive,
      loadSession,
      performArchiveToggle,
      performBatchArchive,
      performBatchDelete,
      performBatchUnpin,
      performDelete,
      performExport,
      performPinToggle,
      performRename,
      refreshSessionsWithFilter,
      startNewChat,
    ],
  );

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
  const savedScroll = store.getSnapshot().scrollStateBySession[activeKey];

  if (!isWorkspace && !open && !hasEverOpenedRef.current) {
    return <></>;
  }

  const isHiddenDrawer = !isWorkspace && !open;

  return (
    <>
      {!isWorkspace && open && (
        <button
          type="button"
          aria-label={t('core.agent.drawer.close')}
          data-testid="agent-drawer-backdrop"
          className="rh-drawer-backdrop"
          onClick={onClose}
        />
      )}
      <aside
        className={
          isWorkspace
            ? 'rh-drawer is-primary-stage'
            : isHiddenDrawer
              ? 'rh-drawer is-hidden'
              : 'rh-drawer'
        }
        style={
          !isWorkspace
            ? ({ '--rh-drawer-live-w': `${effectiveDrawerWidthPx}px` } as React.CSSProperties)
            : undefined
        }
        hidden={isHiddenDrawer}
        aria-hidden={isHiddenDrawer || undefined}
        aria-label={t('core.agent.drawer.title')}
        data-testid={isHiddenDrawer ? 'agent-drawer-hidden' : 'agent-drawer'}
        data-mode={mode}
      >
        {!isWorkspace && !isHiddenDrawer && (
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label={t('agent.drawer.resizeHandle')}
            title={t('agent.drawer.resizeHandle')}
            data-testid="agent-drawer-resize-handle"
            data-dragging={resizingDrawer ? 'true' : 'false'}
            onPointerDown={handleResizePointerDown}
            onDoubleClick={handleResizeDoubleClick}
            className="rh-drawer-resize-handle"
          />
        )}

        <AgentDrawerHeader
          isWorkspace={isWorkspace}
          view={view}
          locale={locale}
          activeSessionId={activeSessionId}
          headerTitle={headerTitle}
          editingTitle={editingTitle}
          titleDraft={titleDraft}
          renamingTitle={renamingTitle}
          compacting={compacting}
          titleInputRef={titleInputRef}
          hideDesktopNewChat={hideDesktopNewChat}
          hideDesktopHistoryToggle={hideDesktopHistoryToggle}
          mobileHeaderLeft={mobileHeaderLeft}
          desktopHeaderLeft={desktopHeaderLeft}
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
          onCompactActive={() => void handleCompactActive()}
          onDismissExportBanner={() => showTransientBanner('')}
          onExpandToWorkspace={onExpandToWorkspace}
          onClose={onClose}
          onDismissRescueContext={() => setRescueContext(null)}
          onOpenAgentSettings={onOpenAgentSettings}
        />

        {view === 'history' ? (
          <div
            className={
              isWorkspace
                ? 'mx-auto flex min-h-0 w-full max-w-[780px] flex-1 flex-col overflow-hidden px-5 py-3'
                : 'flex min-h-0 flex-1 flex-col overflow-hidden'
            }
          >
            <Suspense fallback={null}>
              <LazyAgentHistoryView
                sessions={historySessions}
                runningRunsBySession={runningRunsBySession}
                hosts={hosts}
                activeSessionId={activeSessionId}
                unreadCronCount={unreadCron}
                categoryFilter={historyCategory}
                searchQuery={historyQuery}
                showArchived={historyShowArchived}
                busySessionId={busyHistorySessionId}
                errorMessage={historyError}
                locale={locale}
                collapsedDateGroups={collapsedDateGroups}
                onToggleDateGroup={handleToggleDateGroup}
                onDismissError={() => setHistoryError('')}
                onSelectSession={(sid) => {
                  setHistoryError('');
                  void loadSession(sid, {
                    preserveRunningOnSameSession: sid === activeSessionIdRef.current,
                    preserveExistingOnError: true,
                  });
                  setView('chat');
                }}
                onCategoryChange={(cat) => {
                  externalFilterRef.current = null;
                  setHistoryCategory(cat);
                }}
                onSearchChange={(q) => {
                  externalFilterRef.current = null;
                  setHistoryQuery(q);
                }}
                onShowArchivedChange={(show) => {
                  externalFilterRef.current = null;
                  setHistoryShowArchived(show);
                }}
                onPinToggle={(s) => {
                  if (busyHistorySessionId) return;
                  setBusyHistorySessionId(s.id);
                  setHistoryError('');
                  void performPinToggle(s)
                    .catch((e) => {
                      const msg = e instanceof Error ? e.message : String(e);
                      setHistoryError(msg);
                      setStreamError(msg);
                    })
                    .finally(() => setBusyHistorySessionId(''));
                }}
                onRename={(sid, title) => {
                  if (busyHistorySessionId) return;
                  setBusyHistorySessionId(sid);
                  setHistoryError('');
                  void performRename(sid, title)
                    .catch((e) => {
                      const msg = e instanceof Error ? e.message : String(e);
                      setHistoryError(msg);
                      setStreamError(msg);
                    })
                    .finally(() => setBusyHistorySessionId(''));
                }}
                onArchiveToggle={(s) => {
                  if (busyHistorySessionId) return;
                  setBusyHistorySessionId(s.id);
                  setHistoryError('');
                  void performArchiveToggle(s)
                    .catch((e) => {
                      const msg = e instanceof Error ? e.message : String(e);
                      setHistoryError(msg);
                      setStreamError(msg);
                    })
                    .finally(() => setBusyHistorySessionId(''));
                }}
                onDelete={(sid) => {
                  if (busyHistorySessionId) return;
                  setBusyHistorySessionId(sid);
                  setHistoryError('');
                  void performDelete(sid)
                    .catch((e) => {
                      const msg = e instanceof Error ? e.message : String(e);
                      setHistoryError(msg);
                      setStreamError(msg);
                    })
                    .finally(() => setBusyHistorySessionId(''));
                }}
                onArchiveGroup={async (grp) => {
                  if (busyHistorySessionId) return;
                  setBusyHistorySessionId(`group:${grp.id}`);
                  setHistoryError('');
                  try {
                    await performBatchArchive(grp.items, true);
                  } catch (e) {
                    const msg = e instanceof Error ? e.message : String(e);
                    setHistoryError(msg);
                    setStreamError(msg);
                  } finally {
                    setBusyHistorySessionId('');
                  }
                }}
                onUnarchiveGroup={async (grp) => {
                  if (busyHistorySessionId) return;
                  setBusyHistorySessionId(`group:${grp.id}`);
                  setHistoryError('');
                  try {
                    await performBatchArchive(grp.items, false);
                  } catch (e) {
                    const msg = e instanceof Error ? e.message : String(e);
                    setHistoryError(msg);
                    setStreamError(msg);
                  } finally {
                    setBusyHistorySessionId('');
                  }
                }}
                onUnpinGroup={async (grp) => {
                  if (busyHistorySessionId) return;
                  setBusyHistorySessionId(`group:${grp.id}`);
                  setHistoryError('');
                  try {
                    await performBatchUnpin(grp.items);
                  } catch (e) {
                    const msg = e instanceof Error ? e.message : String(e);
                    setHistoryError(msg);
                    setStreamError(msg);
                  } finally {
                    setBusyHistorySessionId('');
                  }
                }}
                onDeleteGroup={async (grp) => {
                  if (busyHistorySessionId) return;
                  setBusyHistorySessionId(`group:${grp.id}`);
                  setHistoryError('');
                  try {
                    await performBatchDelete(grp.items.map((s) => s.id));
                  } catch (e) {
                    const msg = e instanceof Error ? e.message : String(e);
                    setHistoryError(msg);
                    setStreamError(msg);
                    throw e;
                  } finally {
                    setBusyHistorySessionId('');
                  }
                }}
                onExport={async (sid, fmt) => {
                  if (busyHistorySessionId) return;
                  setBusyHistorySessionId(sid);
                  setHistoryError('');
                  try {
                    await performExport(sid, fmt);
                  } catch (e) {
                    const msg = e instanceof Error ? e.message : String(e);
                    setHistoryError(msg);
                    setStreamError(msg);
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
                  streaming={Boolean(streamingRunId) || sending}
                  streamError={streamError}
                  restoreScrollNonce={restoreScrollNonce}
                  initialScrollTop={savedScroll && !savedScroll.isAtBottom ? savedScroll.scrollTop : undefined}
                  onScrollSnapshot={handleScrollSnapshot}
                  locale={locale}
                  onCopy={handleCopyMessage}
                  onRegenerate={handleStableRegenerate}
                  onDismissStreamError={() => setStreamError('')}
                  onRetryLastTurn={
                    messages.length > 0
                      ? () => {
                          void handleRetryLastTurn();
                        }
                      : undefined
                  }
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
              onMoveQueued={handleComposerMoveQueued}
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
});

export const AgentDrawer = memo(AgentDrawerImpl);
AgentDrawer.displayName = 'AgentDrawer';
