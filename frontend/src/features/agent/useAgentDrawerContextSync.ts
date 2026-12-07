import type * as React from 'react';
import { useEffect, useLayoutEffect, useMemo } from 'react';
import type {
  AgentContextRef,
  AgentContextSeed,
  AgentSessionCategory,
  AgentSessionDetail,
  MagpieStatus,
  ModelsDevCatalog,
  UIMessage,
} from '@/lib/agent-types';
import {
  AgentApi,
  FlowApi,
  HostsApi,
  VaultApi,
  type CredentialMeta,
  type HostRecord,
} from '@/lib/bridge';
import type { Settings } from '@/lib/settings-schema';
import { MAGPIE_PROBE_TTL_MS, type ForkConfirmTarget } from './agentDrawerHelpers';
import type { AgentSessionStore, TruncatedNoticeState } from './agentSessionStore';

export interface UseAgentDrawerContextSyncParams {
  store: AgentSessionStore;
  open: boolean;
  settings: Settings;
  hosts: HostRecord[];
  workflows: Array<{ id: string; name: string }>;
  catalog: ModelsDevCatalog | null;
  contextRefs: AgentContextRef[];
  hasExternalCredentials: boolean;
  hostsRefreshTick: number;
  sharedSessionId: string;
  sharedSessionSyncNonce: number;
  externalFocusTick: number;
  historyCategory: 'all' | AgentSessionCategory;
  historyQuery: string;
  historyShowArchived: boolean;
  legacyPromptSeed?: string;
  contextSeed?: AgentContextSeed | null;
  sidebarHost?: HostRecord | null;
  view: 'chat' | 'history';
  activeSessionId: string;
  editingTitle: boolean;
  titleInputRef: React.RefObject<HTMLInputElement | null>;
  activeSessionIdRef: React.MutableRefObject<string>;
  sharedSessionIdRef: React.MutableRefObject<string>;
  streamingRunIdRef: React.MutableRefObject<string>;
  sendingRef: React.MutableRefObject<boolean>;
  interruptingSendRef: React.MutableRefObject<boolean>;
  pendingNewChatSendRef: React.MutableRefObject<boolean>;
  sendEpochRef: React.MutableRefObject<number>;
  lastAppliedSeedNonceRef: React.MutableRefObject<number | null>;
  sidebarInjectedHostRefIdRef: React.MutableRefObject<string | null>;
  hasLoadedHostsRef: React.MutableRefObject<boolean>;
  lastHydratedSharedSessionIdRef: React.MutableRefObject<string>;
  lastHydratedSharedSyncNonceRef: React.MutableRefObject<number>;
  lastSyncedContextRefsRef: React.MutableRefObject<AgentContextRef[]>;
  lastMagpieProbeAtRef: React.MutableRefObject<number>;
  hasInitialDiscoveryRef: React.MutableRefObject<boolean>;
  hasLoadedLocalVaultRef: React.MutableRefObject<boolean>;
  hasLoadedSessionsRef: React.MutableRefObject<boolean>;
  lastSessionsFilterKeyRef: React.MutableRefObject<string>;
  dirtyWorkflowsRef: React.MutableRefObject<boolean>;
  dirtySessionsRef: React.MutableRefObject<boolean>;
  dirtyUnreadRef: React.MutableRefObject<boolean>;
  dirtyVaultRef: React.MutableRefObject<boolean>;
  onContextRefsChangeRef: React.MutableRefObject<((refs: AgentContextRef[]) => void) | undefined>;
  onConsumeSeedRef: React.MutableRefObject<((nonce: number) => void) | undefined>;
  onHostsLoadedRef: React.MutableRefObject<((hosts: HostRecord[]) => void) | undefined>;
  onClearSidebarHostRef: React.MutableRefObject<(() => void) | undefined>;
  refreshUnreadRef: React.MutableRefObject<() => Promise<void>>;
  loadSessionRef: React.MutableRefObject<
    (
      sid: string,
      opts?: { preserveRunningOnSameSession?: boolean; preserveExistingOnError?: boolean },
    ) => Promise<AgentSessionDetail | null>
  >;
  refreshSessions: () => Promise<void>;
  applyDraftSeed: (text: string) => void;
  discardPendingStreamDeltas: () => void;
  resetBatchExcludedIds: () => void;
  setActiveSessionIdSynced: (nextId: string) => void;
  setView: React.Dispatch<React.SetStateAction<'chat' | 'history'>>;
  setCapsModalOpen: React.Dispatch<React.SetStateAction<boolean>>;
  setComposerFocusTick: React.Dispatch<React.SetStateAction<number>>;
  setHosts: (hosts: HostRecord[]) => void;
  setLocalCredentials: React.Dispatch<React.SetStateAction<CredentialMeta[]>>;
  setWorkflows: React.Dispatch<React.SetStateAction<Array<{ id: string; name: string }>>>;
  setMagpie: React.Dispatch<React.SetStateAction<MagpieStatus | null>>;
  setCatalog: React.Dispatch<React.SetStateAction<ModelsDevCatalog | null>>;
  setMessages: (updater: UIMessage[] | ((prev: UIMessage[]) => UIMessage[])) => void;
  setStreamingRunId: React.Dispatch<React.SetStateAction<string>>;
  setSending: React.Dispatch<React.SetStateAction<boolean>>;
  setStreamError: (err: string, targetSessionId?: string) => void;
  setTruncatedNotice: (notice: TruncatedNoticeState | null, targetSessionId?: string) => void;
  setPendingSeedCard: React.Dispatch<React.SetStateAction<string>>;
  setRescueContext: (
    ctx: { flowSlug: string; flowRunId?: string; flowStepId?: string } | null,
  ) => void;
  setContextRefs: (
    updater: AgentContextRef[] | ((prev: AgentContextRef[]) => AgentContextRef[]),
  ) => void;
  setDismissedFocusedHostIds: (updater: string[] | ((prev: string[]) => string[])) => void;
  setEditingTitle: React.Dispatch<React.SetStateAction<boolean>>;
  setForkConfirmTarget: React.Dispatch<React.SetStateAction<ForkConfirmTarget | null>>;
  setForkError: React.Dispatch<React.SetStateAction<string>>;
}

export function useAgentDrawerContextSync({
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
  discardPendingStreamDeltas,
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
}: UseAgentDrawerContextSyncParams): void {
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
  }, [
    dirtyUnreadRef,
    dirtyWorkflowsRef,
    hasInitialDiscoveryRef,
    hasLoadedHostsRef,
    lastMagpieProbeAtRef,
    onHostsLoadedRef,
    open,
    refreshUnreadRef,
    setComposerFocusTick,
    setHosts,
    setMagpie,
    setWorkflows,
  ]);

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
  }, [hasLoadedHostsRef, hostsRefreshTick, onHostsLoadedRef, open, setHosts]);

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
      void loadSessionRef.current(sharedSessionId, {
        preserveRunningOnSameSession: true,
        preserveExistingOnError: true,
      });
    }
  }, [
    activeSessionIdRef,
    lastHydratedSharedSessionIdRef,
    lastHydratedSharedSyncNonceRef,
    loadSessionRef,
    open,
    setView,
    sharedSessionId,
    sharedSessionSyncNonce,
  ]);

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
  }, [contextRefs, lastSyncedContextRefsRef, onContextRefsChangeRef]);

  useEffect(() => {
    if (!open || externalFocusTick <= 0) return;
    setView('chat');
    setComposerFocusTick((v) => v + 1);
  }, [externalFocusTick, open, setComposerFocusTick, setView]);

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
  }, [catalog, needsCatalogFallback, open, setCatalog]);

  useEffect(() => {
    if (!open || hasExternalCredentials) return;
    if (hasLoadedLocalVaultRef.current && !dirtyVaultRef.current) return;
    hasLoadedLocalVaultRef.current = true;
    dirtyVaultRef.current = false;
    void VaultApi.list().then(setLocalCredentials).catch(() => {});
  }, [dirtyVaultRef, hasExternalCredentials, hasLoadedLocalVaultRef, open, setLocalCredentials]);

  useEffect(() => {
    if (!open) return;
    const filterKey = `${historyCategory}|${historyQuery}|${historyShowArchived ? '1' : '0'}`;
    const prevKey = lastSessionsFilterKeyRef.current;
    if (hasLoadedSessionsRef.current && !dirtySessionsRef.current && prevKey === filterKey) {
      return;
    }
    const prevParts = prevKey.split('|');
    const queryOnlyChanged =
      hasLoadedSessionsRef.current &&
      !dirtySessionsRef.current &&
      prevParts[0] === historyCategory &&
      prevParts[2] === (historyShowArchived ? '1' : '0') &&
      prevParts[1] !== historyQuery &&
      historyQuery.trim() !== '';

    const run = () => {
      hasLoadedSessionsRef.current = true;
      dirtySessionsRef.current = false;
      lastSessionsFilterKeyRef.current = filterKey;
      void refreshSessions();
    };

    if (queryOnlyChanged) {
      const timer = setTimeout(run, 180);
      return () => clearTimeout(timer);
    }
    run();
    return undefined;
  }, [
    dirtySessionsRef,
    hasLoadedSessionsRef,
    historyCategory,
    historyQuery,
    historyShowArchived,
    lastSessionsFilterKeyRef,
    open,
    refreshSessions,
  ]);

  useEffect(() => {
    if (!open) {
      setView('chat');
      setCapsModalOpen(false);
      setForkConfirmTarget(null);
      setForkError('');
    }
  }, [open, setCapsModalOpen, setForkConfirmTarget, setForkError, setView]);

  useEffect(() => {
    if (legacyPromptSeed) {
      setPendingSeedCard(legacyPromptSeed);
      applyDraftSeed(legacyPromptSeed);
    }
  }, [legacyPromptSeed, applyDraftSeed, setPendingSeedCard]);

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
      interruptingSendRef.current = false;
      sendingRef.current = false;
      setSending(false);
      lastHydratedSharedSessionIdRef.current = sharedSessionIdRef.current;
      store.setLoadingSessionId('');
      setActiveSessionIdSynced('');
      streamingRunIdRef.current = '';
      setStreamingRunId('');
      store.clearNewChatTransientState();
      setMessages([]);
      setStreamError('', '');
      setTruncatedNotice(null, '');
      setForkConfirmTarget(null);
      setForkError('');
      resetBatchExcludedIds();
      setPendingSeedCard('');
      setRescueContext(null);
      setContextRefs([]);
      sidebarInjectedHostRefIdRef.current = null;
      setDismissedFocusedHostIds([]);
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
  }, [
    applyDraftSeed,
    contextSeed,
    discardPendingStreamDeltas,
    hosts,
    interruptingSendRef,
    lastAppliedSeedNonceRef,
    lastHydratedSharedSessionIdRef,
    pendingNewChatSendRef,
    resetBatchExcludedIds,
    sendEpochRef,
    sendingRef,
    setActiveSessionIdSynced,
    setComposerFocusTick,
    setContextRefs,
    setDismissedFocusedHostIds,
    setEditingTitle,
    setForkConfirmTarget,
    setForkError,
    setMessages,
    setPendingSeedCard,
    setRescueContext,
    setSending,
    setStreamError,
    setStreamingRunId,
    setTruncatedNotice,
    setView,
    sharedSessionIdRef,
    sidebarInjectedHostRefIdRef,
    store,
    streamingRunIdRef,
  ]);

  useEffect(() => {
    if (!contextSeed) return;
    if (lastAppliedSeedNonceRef.current === contextSeed.nonce) {
      onConsumeSeedRef.current?.(contextSeed.nonce);
    }
  }, [contextSeed, lastAppliedSeedNonceRef, onConsumeSeedRef]);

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
  }, [setComposerFocusTick, setContextRefs, sidebarHost, sidebarInjectedHostRefIdRef]);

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
  }, [hasLoadedHostsRef, hosts, onClearSidebarHostRef, setContextRefs, sidebarInjectedHostRefIdRef]);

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
  }, [setContextRefs, workflows]);

  useEffect(() => {
    if (!open || view !== 'chat' || !activeSessionId) {
      setEditingTitle(false);
    }
  }, [open, view, activeSessionId, setEditingTitle]);

  useEffect(() => {
    if (!editingTitle) return;
    titleInputRef.current?.focus();
    titleInputRef.current?.select();
  }, [editingTitle, titleInputRef]);
}
