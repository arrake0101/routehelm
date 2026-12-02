import {
  AlertTriangleIcon,
  ArrowLeftIcon,
  CheckIcon,
  HistoryIcon,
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
  SettingsApi,
  VaultApi,
  type AgentSessionUpdatedPayload,
  type CredentialMeta,
  type HostRecord,
} from '@/lib/bridge';
import { hasCjk, resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';
import type { AgentCapabilities, HITLApprovalCard, Settings } from '@/lib/settings-schema';
import { AgentCapabilitiesModal } from './AgentCapabilitiesModal';
import {
  AgentComposer,
  type AgentQueuedPrompt,
  type CanonicalAutonomyMode,
} from './AgentComposer';
import { AgentHistoryView } from './AgentHistoryView';
import { AgentMessageList } from './AgentMessageList';
import { AgentHitlActionContext, type HitlRiskTier } from './HitlApprovalCard';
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
  settings: Settings;
  locale: string;
  credentials?: CredentialMeta[];
  focusedHostId?: string;
  /** Wave 25/29: Currently active flow in Flows workspace for implicit `@flow:<slug>` awareness & NL editing */
  activeWorkflow?: { id: string; name: string } | null;
  /** Wave 29 alias for activeWorkflow using canonical Flow v2 slug */
  activeFlow?: { slug: string; name: string } | null;
  contextSeed?: AgentContextSeed | null;
  legacyPromptSeed?: string;
  onClose: () => void;
  onOpenAgentSettings: () => void;
  onJumpToHost?: (hostId: string) => boolean | void;
  onJumpToWorkflow?: (workflowId: string, nodeId?: string) => boolean | void | Promise<boolean | void>;
  /** Wave 29 alias for onJumpToWorkflow */
  onJumpToFlow?: (slug: string, stepId?: string) => boolean | void | Promise<boolean | void>;
  /** Wave 25/29: Opens run details in Flows workspace for a flow run triggered from Agent chat */
  onOpenWorkflowRun?: (workflowId: string, runId: string) => void;
  /** Wave 29 alias for onOpenWorkflowRun */
  onOpenFlowRun?: (slug: string, runId: string) => void;
  onUiNav?: (directive: AgentUiNavDirective) => void;
  onUnreadCronChange?: (count: number) => void;
  onSettingsHitlRequired?: (card: HITLApprovalCard) => void;
}

const MAGPIE_PROBE_TTL_MS = 15_000;
const NEW_CHAT_QUEUE_KEY = '__new_chat__';

const AGENT_DRAWER_SUBSCRIBE_EVENTS = [
  'agent:stream',
  'agent:hitl',
  'agent:secret_prompt',
  'vault:updated',
  'flow:updated',
  'agent:session',
  'agent:session_updated',
  'agent:providers',
  'agent:ui_nav',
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

function tFallback(
  locale: string,
  key: string,
  zhFallback: string,
  enFallback: string,
  vars?: Record<string, string | number>,
): string {
  const resolved = translate(locale, key, vars);
  if (resolved !== key) return resolved;
  let out = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh') ? zhFallback : enFallback;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      out = out.replaceAll(`{{${k}}}`, String(v)).replaceAll(`{${k}}`, String(v));
    }
  }
  return out;
}

function AgentDrawerImpl({
  open,
  settings,
  locale,
  credentials,
  focusedHostId = '',
  activeWorkflow = null,
  activeFlow = null,
  contextSeed,
  legacyPromptSeed,
  onClose,
  onOpenAgentSettings,
  onJumpToHost,
  onJumpToWorkflow,
  onJumpToFlow,
  onOpenWorkflowRun,
  onOpenFlowRun,
  onUiNav,
  onUnreadCronChange,
  onSettingsHitlRequired,
}: AgentDrawerProps): React.ReactElement {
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
    legacyPromptSeed ? { nonce: 1, text: legacyPromptSeed } : null,
  );
  const draftSeedNonceRef = useRef(1);
  const applyDraftSeed = useCallback((text: string) => {
    draftSeedNonceRef.current += 1;
    setDraftSeed({ nonce: draftSeedNonceRef.current, text });
  }, []);
  const [pendingSeedCard, setPendingSeedCard] = useState(legacyPromptSeed || '');
  const [rescueContext, setRescueContext] = useState<{
    flowSlug: string;
    flowRunId?: string;
    flowStepId?: string;
  } | null>(null);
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
  const [batchExcludedIds, setBatchExcludedIds] = useState<Set<string>>(() => new Set());
  const [batchBusy, setBatchBusy] = useState(false);

  // Wave 28: Fork confirmation dialog, per-session AGY message queue, and truncated continue notice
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
  const localeRef = useRef(locale);
  localeRef.current = locale;
  const onUiNavRef = useRef(onUiNav);
  onUiNavRef.current = onUiNav;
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
        activeSessionIdRef.current = '';
        setActiveSessionId('');
        setMessages([]);
        setTruncatedNotice(null);
        return null;
      }
      try {
        const detail = await AgentApi.getSession(sid);
        if (epoch !== sendEpochRef.current) return null;
        activeSessionIdRef.current = detail.session.id;
        setActiveSessionId(detail.session.id);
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
          activeSessionIdRef.current = '';
          setActiveSessionId('');
          setMessages([]);
        }
        return null;
      }
    },
    [discardPendingStreamDeltas, refreshUnread],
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

  // Discovery effect: decoupled from history filter/search state, external credentials churn, and 10k-model catalog IPC.
  // Wave 27: enforces 15s TTL on probeMagpie and flushes deferred workflow/unread dirty flags once on open.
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
        setHosts(hostList);
        if (flowList !== null) {
          setWorkflows(flowList.map((f) => ({ id: f.slug, name: f.name })));
        }
        if (mp !== null) {
          setMagpie(mp);
        }
      } catch {
        // ignore transient discovery failure
      }
      if (shouldRefreshUnread) {
        await refreshUnreadRef.current();
      }
    })();
  }, [open]);

  // Lazily fetch models.dev catalog ONLY when an enabled configured non-Magpie provider has an empty models list (#236)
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

  // Fetch Vault credentials locally only when parent does not provide them (and flush deferred vault dirty flag on open)
  useEffect(() => {
    if (!open || hasExternalCredentials) return;
    if (hasLoadedLocalVaultRef.current && !dirtyVaultRef.current) return;
    hasLoadedLocalVaultRef.current = true;
    dirtyVaultRef.current = false;
    void VaultApi.list().then(setLocalCredentials).catch(() => {});
  }, [open, hasExternalCredentials]);

  // History list effect: runs on first open, filter change, or when closed-drawer dirty flag is set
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

  // Reset to Chat view whenever the drawer closes so re-opening via Ctrl+J always lands on Chat
  useEffect(() => {
    if (!open) {
      setView('chat');
      setCapsModalOpen(false);
      setForkConfirmTarget(null);
      setForkError('');
    }
  }, [open]);

  // Apply incoming M2 context seeds (SSH/SFTP/VPS tree/LogBar)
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
      activeSessionIdRef.current = '';
      setActiveSessionId('');
      streamingRunIdRef.current = '';
      setStreamingRunId('');
      setMessages([]);
      setStreamError('');
      setPendingSeedCard('');
      setRescueContext(null);
      setContextRefs([]);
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
  }, [contextSeed, hosts, applyDraftSeed, discardPendingStreamDeltas]);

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

  // Enrich workflow capsule labels asynchronously when only a raw workflow ID was provided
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

  // Subscribe once to real-time agent:* events so activeSessionId changes never tear down SSE EventSource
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
        // Wave 28: Strict runId isolation — never let an older/canceled/stale run interfere with active run,
        // and while an interrupt:true steer request is awaiting the new run's start/ack, ignore trailing
        // part/finish/aborted/error events from any background run being canceled on the backend.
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
            activeSessionIdRef.current = se.sessionId;
            setActiveSessionId(se.sessionId);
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
          // Re-latch streamingRunId if a start event was missed (e.g. fast reconnect)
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
          // Strict runId isolation: trailing finish/aborted from an older or canceled run MUST NOT interfere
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
                activeSessionIdRef.current = se.sessionId;
                setActiveSessionId(se.sessionId);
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
          // Strict runId isolation: stale run errors never terminate a newer active run or steer request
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
            activeSessionIdRef.current = se.sessionId;
            setActiveSessionId(se.sessionId);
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
        if (hasExternalCredentialsRef.current) return;
        if (!openRef.current) {
          dirtyVaultRef.current = true;
          return;
        }
        void VaultApi.list().then(setLocalCredentials).catch(() => {});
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
            if (openRef.current) {
              void refreshSessionsRef.current();
            } else {
              dirtySessionsRef.current = true;
            }
          }
        }
      } else if (ev === 'agent:providers' && data && typeof data === 'object') {
        const payload = data as { magpie?: MagpieStatus; catalog?: ModelsDevCatalog };
        if (payload.magpie) {
          lastMagpieProbeAtRef.current = Date.now();
          setMagpie(payload.magpie);
        }
        if (payload.catalog) setCatalog(payload.catalog);
      } else if (ev === 'agent:ui_nav' && data && typeof data === 'object') {
        const raw = data as Record<string, unknown>;
        const directive: AgentUiNavDirective = {
          route: typeof raw.route === 'string' && raw.route.trim() ? raw.route.trim() : undefined,
          tab: typeof raw.tab === 'string' && raw.tab.trim() ? raw.tab.trim() : undefined,
          hostId: typeof raw.hostId === 'string' && raw.hostId.trim() ? raw.hostId.trim() : undefined,
          workflowId:
            typeof raw.workflowId === 'string' && raw.workflowId.trim()
              ? raw.workflowId.trim()
              : undefined,
          nodeId: typeof raw.nodeId === 'string' && raw.nodeId.trim() ? raw.nodeId.trim() : undefined,
        };
        if (directive.route || directive.tab || directive.hostId || directive.workflowId) {
          onUiNavRef.current?.(directive);
        }
      }
    }, { events: AGENT_DRAWER_SUBSCRIBE_EVENTS });
    return () => {
      discardPendingStreamDeltas();
      unsub();
    };
  }, [applyStreamEventsBatch, discardPendingStreamDeltas, flushPendingStreamDeltas, migrateNewChatQueue]);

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
        opts?: {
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
  const handleQueuePromptRef = useRef<((draftText: string) => void) | null>(null);
  const handleSteerNowRef = useRef<((draftText: string) => void) | null>(null);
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

  const handleComposerQueue = useCallback((draftText: string) => {
    handleQueuePromptRef.current?.(draftText);
  }, []);

  const handleComposerSteerNow = useCallback((draftText: string) => {
    handleSteerNowRef.current?.(draftText);
  }, []);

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

  const handleRemoveContextRef = useCallback((id: string) => {
    setContextRefs((prev) => prev.filter((x) => x.id !== id));
  }, []);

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

  const handleComposerSend = useCallback((draftText?: string) => {
    void handleSendRef.current?.(draftText);
  }, []);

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

  // Wave 25/29: Show lightweight `/flow` distill pill when current session has successful ops tools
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

  // Wave 25 D8: Same-turn batch merge when >= 2 pending approval requests exist in the same assistant turn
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
    opts?: {
      skipUserBubble?: boolean;
      retryFromMessageId?: string;
      contextRefsOverride?: AgentContextRef[];
      interrupt?: boolean;
    },
  ) => {
    if (sendingRef.current && !opts?.interrupt) return;
    const text = (overridePrompt ?? '').trim();
    if (!text) return;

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
      const optimisticUser: UIMessage = {
        id: tempUserId,
        sessionId: activeSessionIdRef.current || '',
        seq: messagesRef.current.length + 1,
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
      const sendPayload: SendMessageInput = {
        sessionId: activeSessionIdRef.current || undefined,
        prompt: text,
        contextRefs: effectiveRefs,
        hostIds,
        providerId: hasManualModelOverride ? selectedProviderId : undefined,
        modelId: hasManualModelOverride ? selectedModelId : undefined,
        retryFromMessageId: opts?.retryFromMessageId,
        ...(opts?.interrupt ? { interrupt: true } : {}),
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
      activeSessionIdRef.current = ack.sessionId;
      setActiveSessionId(ack.sessionId);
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
      // Run may have already terminated right before Stop clicked; never throw unhandled error
    } finally {
      finishedRunsRef.current.add(rid);
      interruptingSendRef.current = false;
      streamingRunIdRef.current = '';
      setStreamingRunId('');
      sendingRef.current = false;
      setSending(false);
    }
  };

  const handleQueuePrompt = (draftText: string) => {
    const trimmed = draftText.trim();
    if (!trimmed) return;
    const qKey = queueKeyForSession(activeSessionIdRef.current);
    const snapshotRefs = [...contextRefs];
    const entry: AgentQueuedPrompt = {
      id: `q-${Date.now()}-${Math.random().toString(16).slice(2, 6)}`,
      text: trimmed,
      contextRefs: snapshotRefs,
      createdAt: Date.now(),
    };
    updateQueues((prev) => ({
      ...prev,
      [qKey]: [...(prev[qKey] ?? []), entry],
    }));
    setPausedQueueSessions((prev) => (prev[qKey] ? { ...prev, [qKey]: false } : prev));
  };

  const handleSteerNow = (draftText: string) => {
    const trimmed = draftText.trim();
    if (!trimmed) return;
    void handleSend(trimmed, { interrupt: true });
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
      activeSessionIdRef.current = forked.session.id;
      setActiveSessionId(forked.session.id);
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
    activeSessionIdRef.current = '';
    setActiveSessionId('');
    streamingRunIdRef.current = '';
    setStreamingRunId('');
    setMessages([]);
    setStreamError('');
    setTruncatedNotice(null);
    setPendingSeedCard('');
    setRescueContext(null);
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
  const isZhLocaleFlag = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');

  return (
    <>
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

      {view === 'chat' && resolvedActiveFlow && (
        <div
          className="flex shrink-0 items-center justify-between gap-1.5 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-3 py-1 text-[11px] text-[var(--rh-text-secondary)]"
          data-testid="agent-active-workflow-pill"
        >
          <span className="flex min-w-0 flex-1 items-center gap-1.5">
            <WorkflowIcon className="h-3 w-3 shrink-0 text-[var(--rh-primary)]" />
            <span className="shrink-0 text-[10.5px] text-[var(--rh-text-muted)]">
              {t('agent.flow.contextBadge')}:
            </span>
            <span className="min-w-0 truncate font-medium text-[var(--rh-text-primary)]">
              {resolvedActiveFlow.name}
            </span>
          </span>
          <Badge variant="neutral" className="mono shrink-0 px-1.5 py-0 text-[10px]">
            @{stripCjkInMono(`flow:${resolvedActiveFlow.id}`)}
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
              @{stripCjkInMono(`flow:${rescueContext.flowSlug}`)}
            </Badge>
            {rescueContext.flowStepId && (
              <Badge variant="neutral" className="mono shrink-0 px-1.5 py-0 text-[10px]">
                {stripCjkInMono(rescueContext.flowStepId)}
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
                  activeSessionIdRef.current = '';
                  setActiveSessionId('');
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
      ) : (
        <>
          <AgentWorkflowCardContext.Provider value={workflowCardActions}>
            <AgentHitlActionContext.Provider value={hitlCardActions}>
              <AgentMessageList
                sessionId={activeSessionId}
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
                onResolveSecretInput={handleResolveSecretInput}
                onApproveHitl={handleApproveHitl}
                onRejectHitl={handleRejectHitl}
                onRetryHost={handleRetryHost}
              />
            </AgentHitlActionContext.Provider>
          </AgentWorkflowCardContext.Provider>

          {/* Wave 25 D8: Same-turn merged Batch Approval Card when >= 2 pending approvals */}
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
                className="mx-2.5 mb-1.5 flex shrink-0 flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-agent-border)] bg-[var(--rh-bg-surface)] p-2.5 text-[11.5px] shadow-[var(--rh-shadow-card)]"
              >
                <div className="flex min-w-0 items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-1.5 font-semibold text-[var(--rh-text-primary)]">
                    <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-agent)]" />
                    <span className="truncate">
                      {tFallback(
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
                                className="mono shrink-0 px-1 py-0 text-[9.5px]"
                              >
                                {tier}
                              </Badge>
                            )}
                          </div>
                          {cmdPreview && (
                            <div
                              className={
                                cmdHasCjk
                                  ? 'mt-0.5 truncate text-[10.5px] text-[var(--rh-text-muted)]'
                                  : 'mono mt-0.5 truncate text-[10.5px] text-[var(--rh-text-muted)]'
                              }
                            >
                              {cmdHasCjk ? cmdPreview : stripCjkInMono(cmdPreview)}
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
                      {tFallback(locale, 'core.agent.hitl.rejectAll', '全部拒绝', 'Reject All')}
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
                        {tFallback(locale, 'core.agent.hitl.approveAll', '全部批准', 'Approve All')}
                      </span>
                    </Button>
                  )}
                </div>
              </div>
            );
          })()}

          {/* Wave 28: Explicit Truncated Reply Banner with 1-Click Continue */}
          {showTruncatedBanner && truncatedNotice && (
            <div
              data-testid="agent-truncated-banner"
              className="mx-2.5 mb-1.5 flex shrink-0 items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/55 px-2.5 py-1.5 text-[11px] text-[var(--rh-text-primary)]"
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

    {/* Wave 28: Route A Fork-from-here Confirmation Dialog */}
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
            className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-2.5 text-[11.5px]"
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
