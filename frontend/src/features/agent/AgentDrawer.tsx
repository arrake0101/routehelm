import {
  AlertTriangleIcon,
  ArrowLeftIcon,
  CheckIcon,
  HistoryIcon,
  Maximize2Icon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  Settings2Icon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  WorkflowIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Alert, Badge, Button, Checkbox, ConfirmDialog, Input } from '@/components/ui';
import { createRouteHelmChatTransport } from '@/lib/agent-transport';
import type {
  AgentContextRef,
  AgentContextSeed,
  AgentHITLState,
  AgentSession,
  AgentSessionCategory,
  AgentSessionDetail,
  AgentStreamEvent,
  AirlockHit,
  MagpieStatus,
  ModelsDevCatalog,
  ResolveSecretInputPayload,
  SecretPromptState,
  SendMessageInput,
  UIMessage,
  UIMessagePart,
} from '@/lib/agent-types';
import {
  AgentApi,
  FlowApi,
  HostsApi,
  LogsApi,
  previewPromptAirlockStandalone,
  SettingsApi,
  VaultApi,
  type AgentSessionUpdatedPayload,
  type CredentialMeta,
  type FlowRunResult,
  type HostRecord,
} from '@/lib/bridge';
import { hasCjk, translate, translateWithFallback } from '@/lib/i18n';
import { isFlowStatusFailed, isZhLocale, toStrictAsciiMono } from '@/lib/runbook-utils';
import type { AgentCapabilities, HITLApprovalCard, Settings } from '@/lib/settings-schema';
import { AgentCapabilitiesModal } from './AgentCapabilitiesModal';
import {
  AgentComposer,
  type AgentComposerSendOptions,
  type AgentQueuedPrompt,
  type CanonicalAutonomyMode,
} from './AgentComposer';
import { AgentHistoryView } from './AgentHistoryView';
import { AgentMessageList } from './AgentMessageList';
import { AgentHitlActionContext, type HitlRiskTier } from './HitlApprovalCard';
import { findPendingRunbookChoice, parseRunbookChoiceReply } from './RunbookSheetCard';
import { AgentWorkflowCardContext } from './ToolTraceCollapsible';

export interface AgentUiNavDirective {
  route?: 'hosts' | 'workflows' | 'subscriptions' | 'settings' | string;
  tab?: string;
  hostId?: string;
  workflowId?: string;
  nodeId?: string;
}

export interface AgentDrawerProps {
  open: boolean;
  mode?: 'drawer' | 'workspace';
  settings: Settings;
  locale: string;
  credentials?: CredentialMeta[];
  focusedHostId?: string;
  /** Currently selected host from the workspace sidebar; replaces previous sidebar-injected host ref */
  sidebarHost?: HostRecord | null;
  /** Hide duplicate workspace header New Chat button on desktop (`>=768px`) when left sidebar hosts it */
  hideDesktopNewChat?: boolean;
  /** Optional mobile-only leading control in workspace header (e.g. hosts drawer trigger) */
  mobileHeaderLeft?: React.ReactNode;
  /** Currently active flow in Flows workspace for implicit `@flow:<slug>` awareness & NL editing */
  activeWorkflow?: { id: string; name: string } | null;
  /** Alias for activeWorkflow using canonical Flow slug */
  activeFlow?: { slug: string; name: string } | null;
  contextSeed?: AgentContextSeed | null;
  legacyPromptSeed?: string;
  sharedSessionId?: string;
  sharedSessionSyncNonce?: number;
  initialDraft?: string;
  sharedContextRefs?: AgentContextRef[];
  externalFocusTick?: number;
  hostsRefreshTick?: number;
  onClose: () => void;
  onNewChat?: () => void;
  onClearSidebarHost?: () => void;
  onExpandToWorkspace?: () => void;
  onOpenAgentSettings: () => void;
  onJumpToHost?: (hostId: string) => boolean | void;
  onOpenSubscriptions?: () => void;
  onOpenProxy?: () => void;
  onJumpToWorkflow?: (workflowId: string, nodeId?: string) => boolean | void | Promise<boolean | void>;
  /** Alias for onJumpToWorkflow */
  onJumpToFlow?: (slug: string, stepId?: string) => boolean | void | Promise<boolean | void>;
  /** Opens run details in Flows workspace for a flow run triggered from Agent chat */
  onOpenWorkflowRun?: (workflowId: string, runId: string) => void;
  /** Alias for onOpenWorkflowRun */
  onOpenFlowRun?: (slug: string, runId: string) => void;
  onUiNav?: (directive: AgentUiNavDirective) => void;
  onUnreadCronChange?: (count: number) => void;
  onSettingsHitlRequired?: (card: HITLApprovalCard) => void;
  onActiveSessionChange?: (sessionId: string) => void;
  onDraftChange?: (draft: string) => void;
  onContextRefsChange?: (refs: AgentContextRef[]) => void;
  onConsumeSeed?: (nonce: number) => void;
  onHostsLoaded?: (hosts: HostRecord[]) => void;
}

const MAGPIE_PROBE_TTL_MS = 15_000;
const NEW_CHAT_QUEUE_KEY = '__new_chat__';

const AGENT_DRAWER_SUBSCRIBE_EVENTS = [
  'agent:stream',
  'agent:hitl',
  'agent:secret_prompt',
  'vault:updated',
  'vps:updated',
  'flow:updated',
  'agent:session',
  'agent:session_updated',
  'agent:providers',
  'sse:reconnected',
] as const;

interface ForkConfirmTarget {
  sessionId: string;
  messageId: string;
  preview: string;
}

function queueKeyForSession(sid: string): string {
  return sid || NEW_CHAT_QUEUE_KEY;
}

function hasPendingApprovalOrSecret(msgs: UIMessage[]): boolean {
  for (let i = msgs.length - 1; i >= 0; i -= 1) {
    const m = msgs[i];
    if (m.role !== 'assistant') continue;
    for (const p of m.parts) {
      if (p.type === 'approval-request' && (p.approvalStatus === 'pending' || !p.approvalStatus)) {
        return true;
      }
      if (
        p.type === 'secret-input-request' &&
        p.secretPrompt?.status === 'awaiting_secret_input'
      ) {
        return true;
      }
    }
  }
  return false;
}

function buildMessageSnippet(msgs: UIMessage[], idx: number): string {
  const extract = (m?: UIMessage): string => {
    if (!m) return '';
    const raw = (
      m.plainText ||
      m.parts
        .filter((p) => p.type === 'text' && p.text)
        .map((p) => p.text)
        .join(' ')
    )
      .replace(/\s+/g, ' ')
      .trim();
    return raw.length > 96 ? `${raw.slice(0, 93)}...` : raw;
  };
  const primary = extract(msgs[idx]);
  if (primary) return primary;
  for (let i = idx - 1; i >= 0; i -= 1) {
    const fallback = extract(msgs[i]);
    if (fallback) return fallback;
  }
  return '';
}

const DISTILLABLE_OPS_TOOLS = new Set([
  'ssh_exec',
  'sftp_write',
  'sftp_chmod',
  'vps_direct_nic_probe',
  'probe_hub_manage',
  'sub_profile_publish',
  'sub_source_manage',
  'sub_node_manage',
  'sub_routing_save',
  'flow_run',
  'connector_http_call',
  'vps_create_host',
  'vps_update_host_credentials',
]);

type ExtendedHitlPart = UIMessagePart & {
  riskTier?: HitlRiskTier;
  canGrantSessionHost?: boolean;
};

type AgentApiWave25 = typeof AgentApi & {
  approveHitlWithScope?: (
    approvalId: string,
    editedCommand?: string,
    grantSessionHost?: boolean,
  ) => Promise<AgentHITLState>;
  approveHitlBatch?: (
    approvalIds: string[],
    grantSessionHost?: boolean,
  ) => Promise<AgentHITLState[]>;
  rejectHitlBatch?: (
    approvalIds: string[],
    reason?: string,
  ) => Promise<AgentHITLState[]>;
};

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
  const [batchExcludedIds, setBatchExcludedIds] = useState<Set<string>>(() => new Set());
  const [batchBusy, setBatchBusy] = useState(false);

  const [forkConfirmTarget, setForkConfirmTarget] = useState<ForkConfirmTarget | null>(null);
  const [forkBusy, setForkBusy] = useState(false);
  const [forkError, setForkError] = useState('');
  const [queuesBySession, setQueuesBySession] = useState<Record<string, AgentQueuedPrompt[]>>({});
  const [pausedQueueSessions, setPausedQueueSessions] = useState<Record<string, boolean>>({});
  const [truncatedNotice, setTruncatedNotice] = useState<{
    sessionId: string;
    stopReason: string;
  } | null>(null);

  const activeSessionIdRef = useRef(activeSessionId);
  activeSessionIdRef.current = activeSessionId;
  const messagesRef = useRef(messages);
  messagesRef.current = messages;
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
  const pendingStreamDeltasRef = useRef<AgentStreamEvent[]>([]);
  const streamRafIdRef = useRef<number | null>(null);

  const applyStreamEventsBatch = useCallback((batch: AgentStreamEvent[]) => {
    if (batch.length === 0) return;
    setMessages((prev) => {
      let next = prev;
      let copied = false;
      const ensureCopy = () => {
        if (!copied) {
          next = [...prev];
          copied = true;
        }
      };

      for (const se of batch) {
        const part = se.part;
        if (!part) continue;
        if (!se.messageId) {
          if (part.type === 'data-progress') {
            for (let i = next.length - 1; i >= 0; i--) {
              if (next[i].role === 'assistant') {
                ensureCopy();
                next[i] = { ...next[i], parts: mergeStreamPart(next[i].parts, part) };
                break;
              }
            }
          }
          continue;
        }

        const idx = next.findIndex((m) => m.id === se.messageId);
        if (idx < 0) {
          ensureCopy();
          const nextMsg: UIMessage = {
            id: se.messageId,
            sessionId: se.sessionId,
            seq: next.length + 1,
            role: 'assistant',
            parts: [part],
            plainText: part.type === 'text' ? part.text ?? '' : '',
            providerId: se.providerId,
            modelId: se.modelId,
            createdAt: new Date().toISOString(),
          };
          next.push(nextMsg);
        } else {
          ensureCopy();
          const cur = next[idx];
          const nextParts = mergeStreamPart(cur.parts, part);
          const nextText =
            part.type === 'text' && part.text ? cur.plainText + part.text : cur.plainText;
          next[idx] = { ...cur, parts: nextParts, plainText: nextText };
        }
      }

      return next;
    });
  }, []);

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
        discardPendingStreamDeltas();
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
    [discardPendingStreamDeltas, refreshUnread, setActiveSessionIdSynced],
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

  const needsCatalogFallback = useMemo(
    () =>
      Object.values(settings.agent.providers).some(
        (p) => p.enabled && p.kind !== 'magpie' && (!p.models || p.models.length === 0),
      ),
    [settings.agent.providers],
  );

  useEffect(() => {
    if (!open) return;
    setComposerFocusTick((v) => v + 1);
    const isFirstOpen = !hasInitialDiscoveryRef.current;
    hasInitialDiscoveryRef.current = true;
    const now = Date.now();
    const shouldProbeMagpie = isFirstOpen || now - lastMagpieProbeAtRef.current >= MAGPIE_PROBE_TTL_MS;
    const shouldFetchWorkflows = isFirstOpen || dirtyWorkflowsRef.current;
    const shouldRefreshUnread = isFirstOpen || dirtyUnreadRef.current;

    if (shouldProbeMagpie) {
      lastMagpieProbeAtRef.current = now;
    }
    if (shouldFetchWorkflows) {
      dirtyWorkflowsRef.current = false;
    }
    if (shouldRefreshUnread) {
      dirtyUnreadRef.current = false;
    }

    void (async () => {
      try {
        const [hostList, mp, flowList] = await Promise.all([
          HostsApi.list(),
          shouldProbeMagpie ? AgentApi.probeMagpie() : Promise.resolve(null),
          shouldFetchWorkflows ? FlowApi.listFlows().catch(() => []) : Promise.resolve(null),
        ]);
        hasLoadedHostsRef.current = true;
        setHosts(hostList);
        onHostsLoadedRef.current?.(hostList);
        if (flowList !== null) {
          setWorkflows(flowList.map((f) => ({ id: f.slug, name: f.name })));
        }
        if (mp !== null) {
          setMagpie(mp);
        }
      } catch {
      }
      if (shouldRefreshUnread) {
        await refreshUnreadRef.current();
      }
    })();
  }, [open]);

  useEffect(() => {
    if (!open || hostsRefreshTick <= 0) return;
    let cancelled = false;
    void HostsApi.list()
      .then((hostList) => {
        if (cancelled) return;
        hasLoadedHostsRef.current = true;
        setHosts(hostList);
        onHostsLoadedRef.current?.(hostList);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [open, hostsRefreshTick]);

  useEffect(() => {
    if (!open) return;
    if (!sharedSessionId) {
      lastHydratedSharedSessionIdRef.current = '';
      return;
    }
    const nonceChanged =
      sharedSessionSyncNonce > 0 &&
      sharedSessionSyncNonce !== lastHydratedSharedSyncNonceRef.current;
    if (
      nonceChanged ||
      (sharedSessionId !== activeSessionIdRef.current &&
        sharedSessionId !== lastHydratedSharedSessionIdRef.current)
    ) {
      lastHydratedSharedSessionIdRef.current = sharedSessionId;
      lastHydratedSharedSyncNonceRef.current = sharedSessionSyncNonce;
      if (nonceChanged) {
        setView('chat');
      }
      void loadSessionRef.current(sharedSessionId, { preserveRunningOnSameSession: true });
    }
  }, [open, sharedSessionId, sharedSessionSyncNonce]);

  useEffect(() => {
    const prev = lastSyncedContextRefsRef.current;
    const same =
      prev.length === contextRefs.length &&
      prev.every((item, idx) => {
        const cur = contextRefs[idx];
        return cur && item.id === cur.id && item.label === cur.label && item.hostId === cur.hostId;
      });
    if (same) return;
    lastSyncedContextRefsRef.current = contextRefs;
    onContextRefsChangeRef.current?.(contextRefs);
  }, [contextRefs]);

  useEffect(() => {
    if (!open || externalFocusTick <= 0) return;
    setView('chat');
    setComposerFocusTick((v) => v + 1);
  }, [open, externalFocusTick]);

  useEffect(() => {
    if (!open || !needsCatalogFallback || catalog !== null) return;
    let cancelled = false;
    void AgentApi.listCatalogProviders()
      .then((cat) => {
        if (!cancelled) setCatalog(cat);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [open, needsCatalogFallback, catalog]);

  useEffect(() => {
    if (!open || hasExternalCredentials) return;
    if (hasLoadedLocalVaultRef.current && !dirtyVaultRef.current) return;
    hasLoadedLocalVaultRef.current = true;
    dirtyVaultRef.current = false;
    void VaultApi.list().then(setLocalCredentials).catch(() => {});
  }, [open, hasExternalCredentials]);

  useEffect(() => {
    if (!open) return;
    const filterKey = `${historyCategory}|${historyQuery}|${historyShowArchived ? '1' : '0'}`;
    if (
      hasLoadedSessionsRef.current &&
      !dirtySessionsRef.current &&
      lastSessionsFilterKeyRef.current === filterKey
    ) {
      return;
    }
    hasLoadedSessionsRef.current = true;
    dirtySessionsRef.current = false;
    lastSessionsFilterKeyRef.current = filterKey;
    void refreshSessions();
  }, [open, refreshSessions, historyCategory, historyQuery, historyShowArchived]);

  useEffect(() => {
    if (!open) {
      setView('chat');
      setCapsModalOpen(false);
      setForkConfirmTarget(null);
      setForkError('');
    }
  }, [open]);

  useEffect(() => {
    if (legacyPromptSeed) {
      setPendingSeedCard(legacyPromptSeed);
      applyDraftSeed(legacyPromptSeed);
    }
  }, [legacyPromptSeed, applyDraftSeed]);

  useLayoutEffect(() => {
    if (!contextSeed) return;
    if (lastAppliedSeedNonceRef.current === contextSeed.nonce) return;
    lastAppliedSeedNonceRef.current = contextSeed.nonce;
    setView('chat');
    if (contextSeed.startNewChat) {
      discardPendingStreamDeltas();
      setEditingTitle(false);
      sendEpochRef.current += 1;
      pendingNewChatSendRef.current = false;
      lastHydratedSharedSessionIdRef.current = sharedSessionIdRef.current;
      setActiveSessionIdSynced('');
      streamingRunIdRef.current = '';
      setStreamingRunId('');
      setMessages([]);
      setStreamError('');
      setPendingSeedCard('');
      setRescueContext(null);
      setContextRefs([]);
      sidebarInjectedHostRefIdRef.current = null;
      setDismissedFocusedHostIds(new Set());
      if (!contextSeed.prompt) {
        applyDraftSeed('');
      }
    }
    if (contextSeed.flowSlug && (contextSeed.flowRunId || contextSeed.flowStepId)) {
      setRescueContext({
        flowSlug: contextSeed.flowSlug,
        flowRunId: contextSeed.flowRunId,
        flowStepId: contextSeed.flowStepId,
      });
    } else if (contextSeed.startNewChat) {
      setRescueContext(null);
    }
    if (contextSeed.prompt) {
      setPendingSeedCard(contextSeed.suppressSeedCard ? '' : contextSeed.prompt);
      applyDraftSeed(contextSeed.prompt);
    }
    setComposerFocusTick((v) => v + 1);
    if (
      contextSeed.contextRefs.length > 0 ||
      contextSeed.hostIds.length > 0 ||
      Boolean(contextSeed.flowSlug)
    ) {
      setContextRefs((prev) => {
        const map = new Map(prev.map((r) => [r.id, r]));
        if (contextSeed.contextRefs.some((r) => r.type === 'subscription_profile')) {
          for (const [k, v] of map.entries()) {
            if (v.type === 'subscription_profile') map.delete(k);
          }
        }
        for (const r of contextSeed.contextRefs) {
          map.set(r.id, r);
        }
        if (contextSeed.flowSlug) {
          const slug = contextSeed.flowSlug.trim();
          const flowRefId = `flow:${slug}`;
          const alreadyHasFlow = Array.from(map.values()).some(
            (r) =>
              (r.type === 'flow' || r.type === 'workflow') &&
              (r.slug === slug || r.id === flowRefId || r.id === slug || r.path === slug),
          );
          if (slug && !alreadyHasFlow) {
            map.set(flowRefId, {
              type: 'flow',
              id: flowRefId,
              label: flowRefId,
              slug,
              path: slug,
            });
          }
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
  }, [contextSeed, hosts, applyDraftSeed, discardPendingStreamDeltas, setActiveSessionIdSynced]);

  useEffect(() => {
    if (!contextSeed) return;
    if (lastAppliedSeedNonceRef.current === contextSeed.nonce) {
      onConsumeSeedRef.current?.(contextSeed.nonce);
    }
  }, [contextSeed]);

  useLayoutEffect(() => {
    if (sidebarHost === undefined) return;
    const prevInjectedId = sidebarInjectedHostRefIdRef.current;
    const nextId = sidebarHost ? `host:${sidebarHost.id}` : null;
    if (prevInjectedId === nextId) return;
    sidebarInjectedHostRefIdRef.current = nextId;
    setContextRefs((prev) => {
      const withoutPrev = prevInjectedId
        ? prev.filter((r) => r.id !== prevInjectedId)
        : prev;
      if (!sidebarHost || !nextId) return withoutPrev;
      if (withoutPrev.some((r) => r.id === nextId || r.hostId === sidebarHost.id)) {
        return withoutPrev;
      }
      return [
        ...withoutPrev,
        {
          type: 'host',
          id: nextId,
          label: sidebarHost.name,
          hostId: sidebarHost.id,
        },
      ];
    });
    if (sidebarHost) {
      setComposerFocusTick((v) => v + 1);
    }
  }, [sidebarHost]);

  useEffect(() => {
    if (!hasLoadedHostsRef.current) return;
    const validIds = new Set(hosts.map((h) => h.id));
    const hostNameById = new Map(hosts.map((h) => [h.id, h.name]));
    const injectedId = sidebarInjectedHostRefIdRef.current;
    if (injectedId && injectedId.startsWith('host:')) {
      const injectedHostId = injectedId.slice('host:'.length);
      if (!validIds.has(injectedHostId)) {
        sidebarInjectedHostRefIdRef.current = null;
        onClearSidebarHostRef.current?.();
      }
    }
    setContextRefs((prev) => {
      let changed = false;
      const next: AgentContextRef[] = [];
      for (const r of prev) {
        if (r.type === 'host' && r.hostId) {
          if (!validIds.has(r.hostId)) {
            changed = true;
            continue;
          }
          const matchedName = hostNameById.get(r.hostId);
          if (matchedName && matchedName !== r.label) {
            changed = true;
            next.push({ ...r, label: matchedName });
            continue;
          }
        }
        next.push(r);
      }
      return changed ? next : prev;
    });
  }, [hosts]);

  useEffect(() => {
    if (workflows.length === 0) return;
    setContextRefs((prev) => {
      let changed = false;
      const next = prev.map((r) => {
        if (r.type === 'workflow' && r.path && r.label === r.path) {
          const match = workflows.find((w) => w.id === r.path);
          if (match && match.name && match.name !== r.label) {
            changed = true;
            return { ...r, label: match.name };
          }
        }
        return r;
      });
      return changed ? next : prev;
    });
  }, [workflows]);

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

  const dispatchNextQueuedRef = useRef<((targetSessionId: string) => void) | null>(null);

  useEffect(() => {
    const unsub = LogsApi.subscribe((ev, data) => {
      if (ev === 'sse:reconnected') {
        const sid = activeSessionIdRef.current;
        if (sid) {
          void loadSessionRef.current(sid, { preserveRunningOnSameSession: true });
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
        if (!matchesSession && !matchesRun && !matchesPendingNewSend) {
          return;
        }
        const isStaleRun = Boolean(
          se.runId &&
            ((curRun !== '' && se.runId !== curRun) || finishedRunsRef.current.has(se.runId)),
        );
        const awaitingInterruptedNewRun = interruptingSendRef.current && curRun === '';
        if (se.eventType === 'start') {
          if (se.runId && finishedRunsRef.current.has(se.runId)) {
            return;
          }
          interruptingSendRef.current = false;
          flushPendingStreamDeltas();
          setStreamError('');
          setTruncatedNotice(null);
          if (se.sessionId && curSid === '' && pendingNewChatSendRef.current) {
            pendingNewChatSendRef.current = false;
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
            se.truncated || stopReason === 'length' || stopReason === 'max_tool_rounds',
          );
          const isAwaitingUserAction =
            stopReason === 'waiting_hitl' || stopReason === 'awaiting_secret_input';
          const targetSid = se.sessionId || curSid;
          const qKey = queueKeyForSession(targetSid);

          if (isTruncated && targetSid) {
            setTruncatedNotice({ sessionId: targetSid, stopReason });
          } else {
            setTruncatedNotice((prev) => (prev && prev.sessionId === targetSid ? null : prev));
          }

          const shouldAutoDispatch =
            se.eventType === 'finish' &&
            !isTruncated &&
            !isAwaitingUserAction &&
            stopReason !== 'aborted' &&
            stopReason !== 'error';

          if (!shouldAutoDispatch && (queuesBySessionRef.current[qKey]?.length ?? 0) > 0) {
            setPausedQueueSessions((prev) => ({ ...prev, [qKey]: true }));
          }

          const reloadPromise: Promise<AgentSessionDetail | null> = se.sessionId
            ? (() => {
                setActiveSessionIdSynced(se.sessionId);
                return loadSessionRef.current(se.sessionId);
              })()
            : Promise.resolve(null);

          if (shouldAutoDispatch && targetSid) {
            void reloadPromise.then((detail) => {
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
          setStreamError(se.error || translate(localeRef.current, 'core.agent.drawer.execFailed'));
          const targetSid = se.sessionId || curSid;
          const qKey = queueKeyForSession(targetSid);
          if ((queuesBySessionRef.current[qKey]?.length ?? 0) > 0) {
            setPausedQueueSessions((prev) => ({ ...prev, [qKey]: true }));
          }
          if (se.sessionId) {
            setActiveSessionIdSynced(se.sessionId);
            void loadSessionRef.current(se.sessionId);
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
          if (typeof upd.title === 'string') {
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
              if (openRef.current) {
                void refreshSessionsRef.current();
              } else {
                dirtySessionsRef.current = true;
              }
            }
          }
          if (
            upd.sessionId === activeSessionIdRef.current &&
            openRef.current &&
            !streamingRunIdRef.current &&
            !sendingRef.current
          ) {
            void loadSessionRef.current(upd.sessionId, { preserveRunningOnSameSession: true });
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
    }, { events: AGENT_DRAWER_SUBSCRIBE_EVENTS });
    return () => {
      discardPendingStreamDeltas();
      unsub();
    };
  }, [
    applyStreamEventsBatch,
    discardPendingStreamDeltas,
    flushPendingStreamDeltas,
    migrateNewChatQueue,
    setActiveSessionIdSynced,
  ]);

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

  const handleResolveSecretInput = useCallback(
    async (sid: string, reqId: string, payload: ResolveSecretInputPayload) => {
      const targetSid = sid || activeSessionIdRef.current;
      const next = await transport.resolveSecretInput(targetSid, reqId, payload);
      setMessages((prev) =>
        prev.map((m) =>
          m.parts.some(
            (p) => p.type === 'secret-input-request' && p.secretPrompt?.requestId === reqId,
          )
            ? {
                ...m,
                parts: m.parts.map((p) =>
                  p.type === 'secret-input-request' && p.secretPrompt?.requestId === reqId
                    ? { ...p, secretPrompt: { ...p.secretPrompt, ...next } }
                    : p,
                ),
              }
            : m,
        ),
      );
    },
    [transport],
  );

  const handleApproveHitl = useCallback(
    async (
      aid: string,
      cmd?: string,
      md?: 'canary' | 'serial' | 'parallel',
      fp?: 'stop_on_error' | 'continue_on_error',
    ) => {
      try {
        const next = await transport.approveHitl(aid, cmd, md, fp);
        setMessages((prev) =>
          prev.map((m) =>
            m.parts.some((p) => p.type === 'approval-request' && p.approvalId === aid)
              ? {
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
                }
              : m,
          ),
        );
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
        throw e;
      }
    },
    [transport],
  );

  const handleRejectHitl = useCallback(
    async (aid: string) => {
      try {
        const next = await transport.rejectHitl(aid);
        setMessages((prev) =>
          prev.map((m) =>
            m.parts.some((p) => p.type === 'approval-request' && p.approvalId === aid)
              ? {
                  ...m,
                  parts: m.parts.map((p) =>
                    p.type === 'approval-request' && p.approvalId === aid
                      ? { ...p, approvalStatus: next.status }
                      : p,
                  ),
                }
              : m,
          ),
        );
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
        throw e;
      }
    },
    [transport],
  );

  const handleRetryHost = useCallback(
    async (aid: string, hid: string) => {
      try {
        const next = await transport.retryHost(aid, hid);
        setMessages((prev) =>
          prev.map((m) =>
            m.parts.some((p) => p.type === 'approval-request' && p.approvalId === aid)
              ? {
                  ...m,
                  parts: m.parts.map((p) =>
                    p.type === 'approval-request' && p.approvalId === aid
                      ? { ...p, matrix: next.matrix ?? p.matrix }
                      : p,
                  ),
                }
              : m,
          ),
        );
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
        throw e;
      }
    },
    [transport],
  );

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

  const applyHitlStatesToMessages = useCallback((states: AgentHITLState[]) => {
    if (states.length === 0) return;
    const byId = new Map(states.map((st) => [st.approvalId, st]));
    setMessages((prev) =>
      prev.map((m) =>
        m.parts.some((p) => p.type === 'approval-request' && p.approvalId && byId.has(p.approvalId))
          ? {
              ...m,
              parts: m.parts.map((p) => {
                if (p.type !== 'approval-request' || !p.approvalId) return p;
                const next = byId.get(p.approvalId);
                if (!next) return p;
                return {
                  ...p,
                  approvalStatus: next.status,
                  editedCommand: next.editedCommand ?? p.editedCommand,
                  mode: next.mode ?? p.mode,
                  failPolicy: next.failPolicy ?? p.failPolicy,
                  matrix: next.matrix ?? p.matrix,
                };
              }),
            }
          : m,
      ),
    );
  }, []);

  const handleApproveHitlWithScope = useCallback(
    async (aid: string, cmd?: string, grantSessionHost = false) => {
      try {
        const api = AgentApi as AgentApiWave25;
        const next =
          typeof api.approveHitlWithScope === 'function'
            ? await api.approveHitlWithScope(aid, cmd, grantSessionHost)
            : await transport.approveHitl(aid, cmd);
        applyHitlStatesToMessages([next]);
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
        throw e;
      }
    },
    [transport, applyHitlStatesToMessages],
  );

  const handleBatchApproveHitl = useCallback(
    async (approvalIds: string[], grantSessionHost = false) => {
      if (approvalIds.length === 0) return;
      setBatchBusy(true);
      setStreamError('');
      try {
        const api = AgentApi as AgentApiWave25;
        let results: AgentHITLState[];
        if (typeof api.approveHitlBatch === 'function') {
          results = await api.approveHitlBatch(approvalIds, grantSessionHost);
        } else {
          results = await Promise.all(approvalIds.map((id) => transport.approveHitl(id)));
        }
        applyHitlStatesToMessages(results);
        setBatchExcludedIds(new Set());
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
      } finally {
        setBatchBusy(false);
      }
    },
    [transport, applyHitlStatesToMessages],
  );

  const handleBatchRejectHitl = useCallback(
    async (approvalIds: string[]) => {
      if (approvalIds.length === 0) return;
      setBatchBusy(true);
      setStreamError('');
      try {
        const api = AgentApi as AgentApiWave25;
        let results: AgentHITLState[];
        if (typeof api.rejectHitlBatch === 'function') {
          results = await api.rejectHitlBatch(approvalIds, 'rejected_by_user');
        } else {
          results = await Promise.all(approvalIds.map((id) => transport.rejectHitl(id)));
        }
        applyHitlStatesToMessages(results);
        setBatchExcludedIds(new Set());
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
      } finally {
        setBatchBusy(false);
      }
    },
    [transport, applyHitlStatesToMessages],
  );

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

  const canDistillSession = useMemo(() => {
    let hasOpsOk = false;
    let lastAssistantDistilled = false;
    for (let i = 0; i < messages.length; i += 1) {
      const msg = messages[i];
      if (msg.role !== 'assistant') continue;
      let msgDistilled = false;
      for (const p of msg.parts) {
        if (
          p.type === 'tool-result' &&
          p.status !== 'error' &&
          p.toolName &&
          DISTILLABLE_OPS_TOOLS.has(p.toolName)
        ) {
          hasOpsOk = true;
        }
        if (
          p.type === 'tool-result' &&
          p.status !== 'error' &&
          (p.toolName === 'workflow_distill_from_chat' ||
            (p.toolName === 'flow_upsert' && Boolean(p.toolCallId?.startsWith('flow_distill_'))))
        ) {
          msgDistilled = true;
        }
      }
      lastAssistantDistilled = msgDistilled;
    }
    return hasOpsOk && !lastAssistantDistilled;
  }, [messages]);

  const { pendingBatchApprovals, displayMessages } = useMemo(() => {
    let targetMsgIdx = -1;
    let pendingParts: ExtendedHitlPart[] = [];
    for (let i = messages.length - 1; i >= 0; i -= 1) {
      const m = messages[i];
      if (m.role !== 'assistant') continue;
      const pending = m.parts.filter(
        (p): p is ExtendedHitlPart =>
          p.type === 'approval-request' &&
          Boolean(p.approvalId) &&
          (p.approvalStatus === 'pending' || !p.approvalStatus),
      );
      if (pending.length >= 2) {
        targetMsgIdx = i;
        pendingParts = pending;
        break;
      }
    }
    if (targetMsgIdx < 0) {
      return { pendingBatchApprovals: [] as ExtendedHitlPart[], displayMessages: messages };
    }
    const suppressedIds = new Set(pendingParts.map((p) => p.approvalId));
    const filtered = messages.map((m, idx) =>
      idx === targetMsgIdx
        ? {
            ...m,
            parts: m.parts.filter(
              (p) => !(p.type === 'approval-request' && p.approvalId && suppressedIds.has(p.approvalId)),
            ),
          }
        : m,
    );
    return { pendingBatchApprovals: pendingParts, displayMessages: filtered };
  }, [messages]);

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

    const baseRefs = opts?.contextRefsOverride ?? contextRefs;
    const effectiveRefs = [...baseRefs];
    if (
      !opts?.contextRefsOverride &&
      resolvedActiveFlow &&
      !effectiveRefs.some(
        (r) =>
          (r.type === 'flow' || r.type === 'workflow') &&
          (r.slug === resolvedActiveFlow.id ||
            r.id === resolvedActiveFlow.id ||
            r.id === `flow:${resolvedActiveFlow.id}` ||
            r.id === `workflow:${resolvedActiveFlow.id}` ||
            r.path === resolvedActiveFlow.id),
      )
    ) {
      effectiveRefs.unshift({
        type: 'flow',
        id: `flow:${resolvedActiveFlow.id}`,
        label: `flow:${resolvedActiveFlow.id}`,
        slug: resolvedActiveFlow.id,
        path: resolvedActiveFlow.id,
      });
    }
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
      const baseForMask =
        opts?.previewDisplayText && opts.previewDisplayText !== text
          ? opts.previewDisplayText
          : text;
      const airlock = previewPromptAirlockStandalone(baseForMask, {
        promoteSuspicious: Boolean(opts?.sealSuspicious),
      });
      const localHighHits = airlock.hits.filter((h) => h.confidence === 'high');
      const seenHitKeys = new Set<string>();
      const sealedHits: AirlockHit[] = [];
      for (const h of [...(opts?.previewAirlockHits ?? []), ...localHighHits]) {
        const key = `${h.kind}:${h.hint}`;
        if (!seenHitKeys.has(key)) {
          seenHitKeys.add(key);
          sealedHits.push(h);
        }
      }
      const optimisticText =
        airlock.hasSecrets || baseForMask !== text ? airlock.displayText : text;
      const optimisticUser: UIMessage = {
        id: tempUserId,
        sessionId: activeSessionIdRef.current || '',
        seq: messagesRef.current.length + 1,
        role: 'user',
        parts: [
          {
            type: 'text',
            text: optimisticText,
            ...(sealedHits.length > 0 ? { airlockHits: sealedHits } : {}),
          },
        ],
        plainText: optimisticText,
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
    void handleSend(trimmed, { ...opts, interrupt: true });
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
    void handleSend(target.text, {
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
    void handleSend(head.text, {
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
      <div
        className={
          isWorkspace
            ? 'flex h-[48px] shrink-0 items-center justify-between gap-3 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] px-5'
            : 'flex h-[40px] shrink-0 items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-3'
        }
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
          ) : isWorkspace ? (
            mobileHeaderLeft ?? null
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
              className={`truncate ${
                isWorkspace
                  ? 'text-[14px] font-medium text-[var(--rh-text-primary)]'
                  : 'text-[13px] font-medium text-[var(--rh-text-primary)]'
              } ${view === 'chat' && activeSessionId ? 'cursor-text' : ''}`}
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
          ) : isWorkspace ? (
            <div className="flex shrink-0 items-center gap-2">
              <button
                type="button"
                aria-label={t('core.agent.drawer.newChat')}
                data-testid="agent-new-chat-btn"
                onClick={startNewChat}
                className={`${
                  hideDesktopNewChat ? 'md:hidden ' : ''
                }inline-flex h-7 cursor-pointer items-center gap-1 rounded-md border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2.5 text-[12px] font-normal text-[var(--rh-text-primary)] transition-colors hover:bg-[var(--rh-bg-subtle)]`}
              >
                <PlusIcon className="h-3.5 w-3.5" aria-hidden="true" />
                <span>{t('core.agent.drawer.newChat')}</span>
              </button>
              <button
                type="button"
                aria-label={t('core.agent.drawer.history')}
                data-testid="agent-history-toggle-btn"
                onClick={() => setView((v) => (v === 'history' ? 'chat' : 'history'))}
                className={`relative inline-flex h-7 cursor-pointer items-center gap-1 rounded-md border px-2.5 text-[12px] font-normal transition-colors ${
                  view === 'history'
                    ? 'border-[var(--rh-border-strong)] bg-[var(--rh-bg-muted)] text-[var(--rh-text-primary)]'
                    : 'border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]'
                }`}
              >
                <HistoryIcon className="h-3.5 w-3.5" aria-hidden="true" />
                <span>{t('core.agent.drawer.history')}</span>
                {unreadCron > 0 && (
                  <span
                    aria-label={translate(locale, 'core.agent.drawer.unreadCronAria', { count: unreadCron })}
                    data-testid="agent-cron-unread-dot"
                    className="h-2 w-2 rounded-full bg-[var(--rh-warning)]"
                  />
                )}
              </button>
            </div>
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
              {onExpandToWorkspace && (
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t('core.agent.drawer.expandWorkspace')}
                  title={t('core.agent.drawer.expandWorkspace')}
                  data-testid="agent-expand-workspace-btn"
                  onClick={onExpandToWorkspace}
                >
                  <Maximize2Icon className="h-3.5 w-3.5" />
                </Button>
              )}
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

      {!isWorkspace && view === 'chat' && resolvedActiveFlow && (
        <div
          className="flex shrink-0 items-center justify-between gap-1.5 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-3 py-1 text-[11px] text-[var(--rh-text-secondary)]"
          data-testid="agent-active-workflow-pill"
        >
          <span className="flex min-w-0 flex-1 items-center gap-1.5">
            <WorkflowIcon className="h-3 w-3 shrink-0 text-[var(--rh-primary)]" />
            <span className="shrink-0 text-[11px] text-[var(--rh-text-muted)]">
              {t('agent.flow.contextBadge')}:
            </span>
            <span className="min-w-0 truncate font-medium text-[var(--rh-text-primary)]">
              {resolvedActiveFlow.name}
            </span>
          </span>
          <Badge variant="neutral" className="mono shrink-0 px-1.5 py-0 text-[10px]">
            @{toStrictAsciiMono(`flow:${resolvedActiveFlow.id}`)}
          </Badge>
        </div>
      )}

      {view === 'chat' && rescueContext && (
        <div
          className="flex shrink-0 items-center justify-between gap-1.5 border-b border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/50 px-3 py-1.5 text-[11px] text-[var(--rh-text-primary)]"
          data-testid="agent-flow-rescue-banner"
        >
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
            <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
            <span className="font-medium">{t('agent.flow.rescueSeedTitle')}</span>
            <Badge variant="warning" className="mono shrink-0 px-1.5 py-0 text-[10px]">
              @{toStrictAsciiMono(`flow:${rescueContext.flowSlug}`)}
            </Badge>
            {rescueContext.flowStepId && (
              <Badge variant="neutral" className="mono shrink-0 px-1.5 py-0 text-[10px]">
                {toStrictAsciiMono(rescueContext.flowStepId)}
              </Badge>
            )}
          </div>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setRescueContext(null)}
            className="h-5 w-5 shrink-0"
          >
            <XIcon className="h-3 w-3" />
          </Button>
        </div>
      )}

      {exportBanner && (
        <div className={isWorkspace ? 'mx-auto w-full max-w-[680px] shrink-0 px-5 pt-2' : 'shrink-0 px-2.5 pt-2'}>
          <Alert variant="success" className="py-1 text-[11px]" data-testid="agent-export-alert">
            {exportBanner}
          </Alert>
        </div>
      )}

      {view === 'chat' && showOfflineModelBanner && (
        <div
          className={isWorkspace ? 'mx-auto w-full max-w-[680px] shrink-0 px-5 pt-2' : 'shrink-0 px-2.5 pt-2'}
          data-testid="agent-offline-model-banner"
        >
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
        <div
          className={
            isWorkspace
              ? 'mx-auto flex min-h-0 w-full max-w-[680px] flex-1 flex-col overflow-hidden px-5 py-3'
              : 'flex min-h-0 flex-1 flex-col overflow-hidden'
          }
        >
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
                onChoiceResolved={handleRunbookChoiceResolved}
                onResolveSecretInput={handleResolveSecretInput}
                onApproveHitl={handleApproveHitl}
                onRejectHitl={handleRejectHitl}
                onRetryHost={handleRetryHost}
              />
            </AgentHitlActionContext.Provider>
          </AgentWorkflowCardContext.Provider>

          {pendingBatchApprovals.length >= 2 && (() => {
            const selectedItems = pendingBatchApprovals.filter(
              (p) => p.approvalId && !batchExcludedIds.has(p.approvalId),
            );
            const selectedIds = selectedItems
              .map((p) => p.approvalId)
              .filter((id): id is string => Boolean(id));
            const allSelectedAreL1SessionGrantable =
              selectedItems.length > 0 &&
              selectedItems.every(
                (p) => p.riskTier === 'L1' && Boolean(p.canGrantSessionHost),
              );
            const hasAnyL2 = pendingBatchApprovals.some((p) => p.riskTier === 'L2');

            return (
              <div
                data-testid="agent-batch-hitl-card"
                className={
                  isWorkspace
                    ? 'mx-auto mb-2 flex w-full max-w-[680px] shrink-0 flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-agent-border)] bg-[var(--rh-bg-surface)] p-2.5 text-[12px] shadow-[var(--rh-shadow-card)]'
                    : 'mx-2.5 mb-1.5 flex shrink-0 flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-agent-border)] bg-[var(--rh-bg-surface)] p-2.5 text-[12px] shadow-[var(--rh-shadow-card)]'
                }
              >
                <div className="flex min-w-0 items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-1.5 font-medium text-[var(--rh-text-primary)]">
                    <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-agent)]" />
                    <span className="truncate">
                      {translateWithFallback(
                        locale,
                        'core.agent.hitl.batchTitle',
                        '本轮待执行清单（{count} 项）',
                        'Pending Action Queue ({count})',
                        { count: pendingBatchApprovals.length },
                      )}
                    </span>
                  </div>
                  <Badge variant={hasAnyL2 ? 'danger' : 'warning'} className="mono shrink-0 text-[10px]">
                    {selectedIds.length}/{pendingBatchApprovals.length}
                  </Badge>
                </div>

                <div className="flex max-h-[156px] flex-col gap-1 overflow-y-auto pr-0.5">
                  {pendingBatchApprovals.map((item) => {
                    const aid = item.approvalId ?? '';
                    const checked = !batchExcludedIds.has(aid);
                    const tier = item.riskTier;
                    const cmdPreview = (item.editedCommand || item.command || item.remotePath || '').trim();
                    const cmdHasCjk = hasCjk(cmdPreview);
                    return (
                      <label
                        key={aid}
                        data-testid={`agent-batch-hitl-item-${aid}`}
                        className="flex min-w-0 cursor-pointer items-start gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 px-2 py-1.5"
                      >
                        <Checkbox
                          checked={checked}
                          disabled={batchBusy}
                          aria-label={item.summary || aid}
                          data-testid={`agent-batch-hitl-check-${aid}`}
                          onCheckedChange={(next) => {
                            setBatchExcludedIds((prev) => {
                              const copy = new Set(prev);
                              if (next) copy.delete(aid);
                              else copy.add(aid);
                              return copy;
                            });
                          }}
                          className="mt-0.5 shrink-0"
                        />
                        <div className="min-w-0 flex-1">
                          <div className="flex min-w-0 items-center justify-between gap-1.5">
                            <span className="min-w-0 flex-1 truncate font-medium text-[var(--rh-text-primary)]">
                              {item.summary || String(item.approvalKind || aid)}
                            </span>
                            {(tier === 'L1' || tier === 'L2') && (
                              <Badge
                                variant={tier === 'L2' ? 'danger' : 'warning'}
                                className="mono shrink-0 px-1 py-0 text-[10px]"
                              >
                                {tier}
                              </Badge>
                            )}
                          </div>
                          {cmdPreview && (
                            <div
                              className={
                                cmdHasCjk
                                  ? 'mt-0.5 truncate text-[11px] text-[var(--rh-text-muted)]'
                                  : 'mono mt-0.5 truncate text-[11px] text-[var(--rh-text-muted)]'
                              }
                            >
                              {cmdHasCjk ? cmdPreview : toStrictAsciiMono(cmdPreview)}
                            </div>
                          )}
                        </div>
                      </label>
                    );
                  })}
                </div>

                <div className="flex flex-wrap items-center justify-end gap-1.5 border-t border-[var(--rh-border-subtle)] pt-2">
                  <Button
                    type="button"
                    size="xs"
                    variant="danger"
                    disabled={batchBusy || selectedIds.length === 0}
                    data-testid="agent-batch-hitl-reject-btn"
                    onClick={() => void handleBatchRejectHitl(selectedIds)}
                  >
                    <XIcon className="h-3 w-3" />
                    <span>
                      {translateWithFallback(locale, 'core.agent.hitl.rejectAll', '全部拒绝', 'Reject All')}
                    </span>
                  </Button>
                  {allSelectedAreL1SessionGrantable ? (
                    <>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        disabled={batchBusy || selectedIds.length === 0}
                        data-testid="agent-batch-hitl-approve-btn"
                        data-cta-tier="secondary"
                        onClick={() => void handleBatchApproveHitl(selectedIds, false)}
                      >
                        <CheckIcon className="h-3 w-3" />
                        <span>{t('core.agent.hitl.approveOnceSecondary')}</span>
                      </Button>
                      <Button
                        type="button"
                        size="xs"
                        variant="primary"
                        disabled={batchBusy || selectedIds.length === 0}
                        data-testid="agent-batch-hitl-grant-session-btn"
                        data-cta-tier="primary"
                        onClick={() => void handleBatchApproveHitl(selectedIds, true)}
                      >
                        <ShieldCheckIcon className="h-3 w-3" />
                        <span>{t('core.agent.hitl.grantSessionHostPrimary')}</span>
                      </Button>
                    </>
                  ) : (
                    <Button
                      type="button"
                      size="xs"
                      variant="agent"
                      disabled={batchBusy || selectedIds.length === 0}
                      data-testid="agent-batch-hitl-approve-btn"
                      data-cta-tier="primary"
                      onClick={() => void handleBatchApproveHitl(selectedIds, false)}
                    >
                      <CheckIcon className="h-3 w-3" />
                      <span>
                        {translateWithFallback(locale, 'core.agent.hitl.approveAll', '全部批准', 'Approve All')}
                      </span>
                    </Button>
                  )}
                </div>
              </div>
            );
          })()}

          {showTruncatedBanner && truncatedNotice && (
            <div
              data-testid="agent-truncated-banner"
              className={
                isWorkspace
                  ? 'mx-auto mb-2 flex w-full max-w-[680px] shrink-0 items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/55 px-2.5 py-1.5 text-[11px] text-[var(--rh-text-primary)]'
                  : 'mx-2.5 mb-1.5 flex shrink-0 items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/55 px-2.5 py-1.5 text-[11px] text-[var(--rh-text-primary)]'
              }
            >
              <div className="flex min-w-0 flex-1 items-center gap-1.5">
                <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
                <span className="min-w-0 flex-1 leading-snug">
                  {truncatedNotice.stopReason === 'max_tool_rounds'
                    ? t('agent.truncated.maxRoundsTitle')
                    : t('agent.truncated.lengthTitle')}
                </span>
              </div>
              <div className="flex shrink-0 items-center gap-1">
                <Button
                  type="button"
                  size="xs"
                  variant="primary"
                  data-testid="agent-continue-truncated-btn"
                  onClick={() => {
                    setTruncatedNotice(null);
                    void handleSend(
                      isZhLocaleFlag
                        ? '请继续刚才未完成的内容。'
                        : 'Please continue from where you left off.',
                    );
                  }}
                >
                  <PlayIcon className="h-2.5 w-2.5" />
                  <span>{t('agent.truncated.continueBtn')}</span>
                </Button>
                <Button
                  type="button"
                  size="icon"
                  variant="ghost"
                  aria-label={t('core.agent.drawer.close')}
                  onClick={() => setTruncatedNotice(null)}
                  className="h-5 w-5"
                >
                  <XIcon className="h-3 w-3" />
                </Button>
              </div>
            </div>
          )}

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

      <AgentCapabilitiesModal
        open={capsModalOpen}
        settings={settings}
        locale={locale}
        onOpenChange={setCapsModalOpen}
        onToggleCapability={handleToggleCapability}
        onOpenFullSettings={onOpenAgentSettings}
      />
    </aside>

    <ConfirmDialog
      open={Boolean(forkConfirmTarget)}
      onOpenChange={(nextOpen) => {
        if (!nextOpen && !forkBusy) {
          setForkConfirmTarget(null);
          setForkError('');
        }
      }}
      title={t('agent.fork.confirmTitle')}
      description={t('agent.fork.confirmDesc')}
      detail={
        forkConfirmTarget ? (
          <div
            data-testid="agent-fork-confirm-preview"
            className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-2.5 text-[12px]"
          >
            {forkConfirmTarget.preview && (
              <p className="m-0 line-clamp-3 break-words leading-relaxed text-[var(--rh-text-primary)]">
                {forkConfirmTarget.preview}
              </p>
            )}
            <div className="text-[11px] text-[var(--rh-text-muted)]">
              {t('agent.fork.keptHint')}
            </div>
          </div>
        ) : undefined
      }
      confirmLabel={t('agent.fork.confirmBtn')}
      cancelLabel={t('core.confirm.cancel')}
      confirmVariant="primary"
      busy={forkBusy}
      error={forkError || null}
      testId="agent-fork-confirm-dialog"
      onConfirm={async () => {
        if (!forkConfirmTarget) return;
        await executeConfirmedFork(forkConfirmTarget.sessionId, forkConfirmTarget.messageId);
      }}
    />
    </>
  );
}

export const AgentDrawer = memo(AgentDrawerImpl);
AgentDrawer.displayName = 'AgentDrawer';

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
    let replacedResult = false;
    const next = existing.map((p) => {
      if (p.type === 'tool-call' && p.toolCallId === incoming.toolCallId) {
        return { ...p, status: resolvedStatus, durationMs: incoming.durationMs ?? p.durationMs };
      }
      if (p.type === 'tool-result' && p.toolCallId === incoming.toolCallId) {
        replacedResult = true;
        return incoming;
      }
      return p;
    });
    return replacedResult ? next : [...next, incoming];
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
