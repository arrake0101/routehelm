import {
  AlertTriangleIcon,
  DownloadIcon,
  Loader2,
  PanelLeftCloseIcon,
  PanelLeftIcon,
  PanelLeftOpenIcon,
  PlusIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Button, cn } from '@/components/ui';
import {
  FlowApi,
  HostsApi,
  LogsApi,
  SettingsApi,
  type FlowBinding,
  type FlowFullDTO,
  type FlowListItemDTO,
  type FlowRunStepRecord,
  type FlowStep,
  type FlowStepLogEvent,
  type FlowTemplateMeta,
  type HostRecord,
} from '@/lib/bridge';
import { translate, translateWithFallback } from '@/lib/i18n';
import {
  isFlowStatusSkipped,
  isFlowStatusWaitingChoice,
  isZhLocale,
  normalizeFlowStatus,
  toStrictAsciiMono,
} from '@/lib/runbook-utils';
import { FlowOverflowMenu, FlowSidebar } from './FlowHeaderMenus';
import { DeleteFlowConfirmDialog, NewFlowModal, ScheduleModal } from './FlowModals';
import type { InlineSheetTabId } from './FlowRunbookStepDetail';
import { FlowStepRow, type FlowStepRowProps } from './FlowStepRow';
import {
  RECOMMENDED_TEMPLATE_ID,
  appendStepLogChunk,
  applyChoiceRequiredToRunUi,
  applyStepRecordToRunUi,
  copyTextSafe,
  detectLocalPolicyToggle,
  emptyRunUiState,
  extractPolicyFromBinding,
  finalizeRunningStepsInRunUi,
  generateOfflineQrDataUri,
  hydrateRunDetailIntoState,
  isHostOnlineStatus,
  isStepEnabled,
  localizeFlowName,
  localizeTemplateMeta,
  mergeFlowRunResultIntoState,
  sortTemplatesWithRecommendedFirst,
  type FlowAskAgentPayload,
  type FlowWorkspaceSeed,
  type LiveRunUiState,
  type ReconcilePolicy,
} from './flowUtils';

export interface ActiveFlowMeta {
  slug: string;
  name: string;
  dirPath: string;
}

export interface FlowWorkspaceProps {
  locale: string;
  seed?: FlowWorkspaceSeed | null;
  agentDrawerOpen?: boolean;
  onActiveFlowChange?: (meta: ActiveFlowMeta | null) => void;
  onClearSeed?: () => void;
  onAskAgent: (payload: FlowAskAgentPayload) => void;
  onSchedulesChanged?: () => void;
  onJumpToHost?: (hostId: string) => boolean | void;
  onOpenSubscriptions?: () => void;
}

const FLOW_SIDEBAR_AUTO_COLLAPSE_MAX_W = 1366;

function isNarrowDesktopViewport(): boolean {
  return typeof window !== 'undefined' && window.innerWidth <= FLOW_SIDEBAR_AUTO_COLLAPSE_MAX_W;
}

const FLOW_SUBSCRIBED_EVENTS = [
  'flow:updated',
  'flow:run',
  'flow:step',
  'flow:step_log',
  'flow:artifact',
  'vps:updated',
] as const;

interface FlowElapsedClockProps {
  running: boolean;
  baseMs: number;
  startedAtMs: number;
  recordedMs: number;
  resetSeq: number;
}

const FlowElapsedClock = memo(function FlowElapsedClock({
  running,
  baseMs,
  startedAtMs,
  recordedMs,
  resetSeq,
}: FlowElapsedClockProps): React.ReactElement {
  const [liveElapsedMs, setLiveElapsedMs] = useState(baseMs);

  useEffect(() => {
    setLiveElapsedMs(baseMs);
  }, [baseMs, resetSeq]);

  useEffect(() => {
    if (!running || startedAtMs <= 0) return;
    let timerId: number | null = null;
    const syncNow = () => {
      setLiveElapsedMs(baseMs + Math.max(0, Date.now() - startedAtMs));
    };
    const startTimer = () => {
      if (timerId !== null) return;
      timerId = window.setInterval(syncNow, 100);
    };
    const stopTimer = () => {
      if (timerId !== null) {
        window.clearInterval(timerId);
        timerId = null;
      }
    };
    const onVisibilityChange = () => {
      if (typeof document !== 'undefined' && document.hidden) {
        stopTimer();
      } else {
        syncNow();
        startTimer();
      }
    };
    if (typeof document === 'undefined' || !document.hidden) {
      syncNow();
      startTimer();
    }
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', onVisibilityChange);
    }
    return () => {
      stopTimer();
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', onVisibilityChange);
      }
    };
  }, [running, baseMs, startedAtMs]);

  const shownMs = running ? liveElapsedMs : recordedMs > 0 ? recordedMs : liveElapsedMs;
  const text = `${(shownMs / 1000).toFixed(1)}s`;
  return (
    <span data-testid="flow-total-elapsed" className="mono tnum text-[12px] opacity-75">
      {toStrictAsciiMono(text)}
    </span>
  );
});

interface FlowRunningStepRowProps extends Omit<FlowStepRowProps, 'stepElapsedMs'> {
  stepStartedAtMs: number;
}

const FlowRunningStepRow = memo(function FlowRunningStepRow({
  stepStartedAtMs,
  ...rowProps
}: FlowRunningStepRowProps): React.ReactElement {
  const [stepElapsedMs, setStepElapsedMs] = useState(0);

  useEffect(() => {
    setStepElapsedMs(0);
    if (stepStartedAtMs <= 0) return;
    let timerId: number | null = null;
    const syncNow = () => {
      setStepElapsedMs(Math.max(0, Date.now() - stepStartedAtMs));
    };
    const startTimer = () => {
      if (timerId !== null) return;
      timerId = window.setInterval(syncNow, 100);
    };
    const stopTimer = () => {
      if (timerId !== null) {
        window.clearInterval(timerId);
        timerId = null;
      }
    };
    const onVisibilityChange = () => {
      if (typeof document !== 'undefined' && document.hidden) {
        stopTimer();
      } else {
        syncNow();
        startTimer();
      }
    };
    if (typeof document === 'undefined' || !document.hidden) {
      syncNow();
      startTimer();
    }
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', onVisibilityChange);
    }
    return () => {
      stopTimer();
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', onVisibilityChange);
      }
    };
  }, [stepStartedAtMs]);

  return <FlowStepRow {...rowProps} stepElapsedMs={stepElapsedMs} />;
});

function FlowWorkspaceImpl({
  locale,
  seed = null,
  agentDrawerOpen = false,
  onActiveFlowChange,
  onClearSeed,
  onAskAgent,
  onSchedulesChanged,
  onJumpToHost,
  onOpenSubscriptions,
}: FlowWorkspaceProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const isZh = isZhLocale(locale);

  const [flows, setFlows] = useState<FlowListItemDTO[]>([]);
  const [templates, setTemplates] = useState<FlowTemplateMeta[]>([]);
  const [hosts, setHosts] = useState<HostRecord[]>([]);
  const [activeSlug, setActiveSlug] = useState('');
  const [activeFlow, setActiveFlow] = useState<FlowFullDTO | null>(null);
  const [selectedHostId, setSelectedHostId] = useState('');
  const [reconcilePolicy, setReconcilePolicy] = useState<ReconcilePolicy>('auto');
  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState('');
  const [mobileSidebarOpen, setMobileSidebarOpen] = useState(false);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(
    () => Boolean(agentDrawerOpen) && isNarrowDesktopViewport(),
  );
  const [pendingScrollStepId, setPendingScrollStepId] = useState('');

  const [runUi, setRunUi] = useState<LiveRunUiState>(emptyRunUiState);
  const [running, setRunning] = useState(false);
  const [runningStepId, setRunningStepId] = useState('');
  const [totalClockState, setTotalClockState] = useState<{
    baseMs: number;
    startedAtMs: number;
    resetSeq: number;
  }>({ baseMs: 0, startedAtMs: 0, resetSeq: 0 });
  const [stepStartedAtMs, setStepStartedAtMs] = useState(0);
  const [expandedSteps, setExpandedSteps] = useState<Record<string, boolean>>({});
  const [stepSheetTabs, setStepSheetTabs] = useState<Record<string, InlineSheetTabId>>({});
  const [resolvingChoice, setResolvingChoice] = useState<{
    stepId: string;
    choice: 'reuse' | 'reinstall';
  } | null>(null);
  const [choiceError, setChoiceError] = useState('');

  const [aiPromptOpen, setAiPromptOpen] = useState(false);
  const [aiPromptDraft, setAiPromptDraft] = useState('');
  const [aiUpdatedHint, setAiUpdatedHint] = useState(false);
  const aiPromptInputRef = useRef<HTMLInputElement | null>(null);
  const aiPromptToggleBtnRef = useRef<HTMLButtonElement | null>(null);
  const mobileSidebarBtnRef = useRef<HTMLButtonElement | null>(null);

  const [newModalOpen, setNewModalOpen] = useState(false);
  const [scheduleModalOpen, setScheduleModalOpen] = useState(false);
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false);
  const [deletingFlow, setDeletingFlow] = useState(false);
  const [creatingOnboarding, setCreatingOnboarding] = useState(false);

  const [singBoxMissingPrompt, setSingBoxMissingPrompt] = useState(false);
  const [downloadingSingBox, setDownloadingSingBox] = useState(false);
  const [copiedStepId, setCopiedStepId] = useState('');
  const [inlineQrStepId, setInlineQrStepId] = useState('');
  const [inlineQrDataUri, setInlineQrDataUri] = useState('');

  const runTokenRef = useRef(0);
  const loadSeqRef = useRef(0);
  const qrSeqRef = useRef(0);
  const runningRef = useRef(false);
  const resolvingRef = useRef(false);
  const lastRunWasSingleStepRef = useRef(false);
  const activeSlugRef = useRef(activeSlug);
  const prevLoadedSlugRef = useRef('');
  const activeRunIdRef = useRef('');
  const ignoredRunIdsRef = useRef<Set<string>>(new Set());
  const effectiveHostIdRef = useRef('');
  const hostsRef = useRef(hosts);
  hostsRef.current = hosts;
  const runUiRef = useRef(runUi);
  runUiRef.current = runUi;
  const localeRef = useRef(locale);
  localeRef.current = locale;
  const initialLoadDoneRef = useRef(false);
  const pendingSeedRef = useRef<FlowWorkspaceSeed | null>(seed);
  const seedChainRef = useRef<Promise<void>>(Promise.resolve());
  const lastSeedNonceRef = useRef<number | null>(null);
  const sidebarCollapsedRef = useRef(sidebarCollapsed);
  sidebarCollapsedRef.current = sidebarCollapsed;
  const autoCollapsedByDrawerRef = useRef(
    Boolean(agentDrawerOpen) && isNarrowDesktopViewport(),
  );
  const userExpandedWhileDrawerOpenRef = useRef(false);
  const onActiveFlowChangeRef = useRef(onActiveFlowChange);
  onActiveFlowChangeRef.current = onActiveFlowChange;
  const onClearSeedRef = useRef(onClearSeed);
  onClearSeedRef.current = onClearSeed;
  const onSchedulesChangedRef = useRef(onSchedulesChanged);
  onSchedulesChangedRef.current = onSchedulesChanged;
  const aiHintTimerRef = useRef<number | null>(null);
  const copiedTimerRef = useRef<number | null>(null);

  const flashAiUpdatedHint = useCallback(() => {
    setAiUpdatedHint(true);
    if (aiHintTimerRef.current !== null) window.clearTimeout(aiHintTimerRef.current);
    aiHintTimerRef.current = window.setTimeout(() => {
      aiHintTimerRef.current = null;
      setAiUpdatedHint(false);
    }, 2400);
  }, []);

  useEffect(
    () => () => {
      if (aiHintTimerRef.current !== null) window.clearTimeout(aiHintTimerRef.current);
      if (copiedTimerRef.current !== null) window.clearTimeout(copiedTimerRef.current);
    },
    [],
  );

  useEffect(() => {
    if (aiPromptOpen) window.setTimeout(() => aiPromptInputRef.current?.focus(), 0);
  }, [aiPromptOpen]);

  const clearTransientArtifactsUi = useCallback(() => {
    qrSeqRef.current += 1;
    if (copiedTimerRef.current !== null) {
      window.clearTimeout(copiedTimerRef.current);
      copiedTimerRef.current = null;
    }
    setCopiedStepId('');
    setInlineQrStepId('');
    setInlineQrDataUri('');
  }, []);

  const resetRunState = useCallback(() => {
    runTokenRef.current += 1;
    if (activeRunIdRef.current) {
      ignoredRunIdsRef.current.add(activeRunIdRef.current);
      if (ignoredRunIdsRef.current.size > 32) {
        const first = ignoredRunIdsRef.current.values().next().value;
        if (first) ignoredRunIdsRef.current.delete(first);
      }
      activeRunIdRef.current = '';
    }
    runningRef.current = false;
    resolvingRef.current = false;
    lastRunWasSingleStepRef.current = false;
    setRunning(false);
    setResolvingChoice(null);
    setRunUi(emptyRunUiState());
    setExpandedSteps({});
    setStepSheetTabs({});
    setTotalClockState((prev) => ({ baseMs: 0, startedAtMs: 0, resetSeq: prev.resetSeq + 1 }));
    setStepStartedAtMs(0);
    setRunningStepId('');
    setChoiceError('');
    clearTransientArtifactsUi();
  }, [clearTransientArtifactsUi]);

  const loadFlowDetail = useCallback(
    async (
      slug: string,
      opts?: { hostList?: HostRecord[]; preferredHostId?: string },
    ) => {
      const seq = ++loadSeqRef.current;
      if (!slug) {
        activeSlugRef.current = '';
        prevLoadedSlugRef.current = '';
        setActiveSlug('');
        setActiveFlow(null);
        return null;
      }
      try {
        const full = await FlowApi.getFlow(slug);
        if (seq !== loadSeqRef.current) return null;
        if (activeSlugRef.current && activeSlugRef.current !== slug) return null;
        const loadedSlug = full.detail.summary.slug;
        const isSameSlug = Boolean(
          prevLoadedSlugRef.current && prevLoadedSlugRef.current === loadedSlug,
        );
        activeSlugRef.current = loadedSlug;
        prevLoadedSlugRef.current = loadedSlug;
        setActiveFlow(full);
        setActiveSlug(loadedSlug);
        setReconcilePolicy(extractPolicyFromBinding(full.binding));
        const availHosts = opts?.hostList ?? hostsRef.current;
        const hasHost = (id: string) => Boolean(id && availHosts.some((h) => h.id === id));
        const preferredHost = opts?.preferredHostId ?? '';
        const boundHost = full.binding?.hostIds?.[0] ?? '';

        if (preferredHost && (availHosts.length === 0 || hasHost(preferredHost))) {
          effectiveHostIdRef.current = preferredHost;
          setSelectedHostId(preferredHost);
        } else if (isSameSlug) {
          setSelectedHostId((cur) => {
            const next =
              cur && hasHost(cur)
                ? cur
                : boundHost && hasHost(boundHost)
                  ? boundHost
                  : (availHosts[0]?.id ?? '');
            effectiveHostIdRef.current = next;
            return next;
          });
        } else if (boundHost && hasHost(boundHost)) {
          effectiveHostIdRef.current = boundHost;
          setSelectedHostId(boundHost);
        } else {
          setSelectedHostId((cur) => {
            const next = cur && hasHost(cur) ? cur : (availHosts[0]?.id ?? '');
            effectiveHostIdRef.current = next;
            return next;
          });
        }
        return full;
      } catch (err) {
        if (seq === loadSeqRef.current) {
          setErrorMsg(err instanceof Error ? err.message : String(err));
        }
        return null;
      }
    },
    [],
  );

  const hydrateRunFromDetail = useCallback(
    async (
      runId: string,
      opts?: { preferredHostId?: string; hostList?: HostRecord[] },
    ) => {
      if (!runId) return;
      const token = runTokenRef.current;
      try {
        const det = await FlowApi.getRunDetail(runId);
        if (token !== runTokenRef.current) return;
        const {
          state,
          totalDurMs,
          runningStepId: hydratedRunningStepId,
        } = hydrateRunDetailIntoState(det, localeRef.current);
        if (state.runId) ignoredRunIdsRef.current.delete(state.runId);
        activeRunIdRef.current = state.runId;
        const isRunActive = state.status === 'running';
        runningRef.current = isRunActive;
        setRunning(isRunActive);
        setRunningStepId(isRunActive ? hydratedRunningStepId : '');
        setExpandedSteps({});
        setStepSheetTabs({});
        clearTransientArtifactsUi();
        setRunUi(state);
        const nowMs = isRunActive ? Date.now() : 0;
        setTotalClockState((prev) => ({
          baseMs: totalDurMs > 0 ? totalDurMs : 0,
          startedAtMs: nowMs,
          resetSeq: prev.resetSeq + 1,
        }));
        setStepStartedAtMs(nowMs);

        const availHosts = opts?.hostList ?? hostsRef.current;
        const preferredHost = opts?.preferredHostId ?? '';
        const runHost = det.run.hostIds?.[0] ?? '';
        if (
          !preferredHost &&
          runHost &&
          (availHosts.length === 0 || availHosts.some((h) => h.id === runHost))
        ) {
          effectiveHostIdRef.current = runHost;
          setSelectedHostId(runHost);
        }
      } catch {
      }
    },
    [clearTransientArtifactsUi],
  );

  const applySeed = useCallback(
    async (
      nextSeed: FlowWorkspaceSeed,
      opts?: {
        flowList?: FlowListItemDTO[];
        hostList?: HostRecord[];
        isInitialMount?: boolean;
      },
    ) => {
      try {
        let targetSlug = nextSeed.slug || '';
        if (nextSeed.templateId && !targetSlug) {
          const curList = opts?.flowList ?? (await FlowApi.listFlows().catch(() => []));
          const existing = curList.find((f) => f.slug === nextSeed.templateId);
          if (existing) {
            targetSlug = existing.slug;
          } else {
            const created = await FlowApi.createFlow({
              templateId: nextSeed.templateId,
              slug: nextSeed.templateId,
            });
            targetSlug = created.detail.summary.slug;
            const refreshed = await FlowApi.listFlows().catch(() => null);
            if (refreshed) setFlows(refreshed);
          }
        }
        if (!targetSlug && opts?.isInitialMount && opts.flowList) {
          const onboarding = opts.flowList.find((f) => f.slug === RECOMMENDED_TEMPLATE_ID);
          targetSlug = onboarding?.slug ?? opts.flowList[0]?.slug ?? '';
        }

        const preferredHostId = nextSeed.hostIds?.[0] ?? '';
        const switchingSlug = Boolean(
          targetSlug && activeSlugRef.current && activeSlugRef.current !== targetSlug,
        );
        const switchingHostWithoutRun = Boolean(
          !opts?.isInitialMount &&
            preferredHostId &&
            effectiveHostIdRef.current &&
            preferredHostId !== effectiveHostIdRef.current &&
            !nextSeed.runId,
        );
        const loadingDifferentRun = Boolean(
          nextSeed.runId && activeRunIdRef.current && nextSeed.runId !== activeRunIdRef.current,
        );

        if (switchingSlug || switchingHostWithoutRun || loadingDifferentRun) {
          resetRunState();
          setAiPromptOpen(false);
          setAiPromptDraft('');
          setSingBoxMissingPrompt(false);
          setErrorMsg('');
        }

        if (preferredHostId) {
          effectiveHostIdRef.current = preferredHostId;
          setSelectedHostId(preferredHostId);
          if (targetSlug) {
            await FlowApi.updateBinding({
              slug: targetSlug,
              mode: 'static',
              hostIds: nextSeed.hostIds ?? [preferredHostId],
              canaryFirst: (nextSeed.hostIds?.length ?? 0) > 1,
            }).catch(() => {});
          }
        }

        if (targetSlug) {
          activeSlugRef.current = targetSlug;
          setActiveSlug(targetSlug);
          await loadFlowDetail(targetSlug, {
            hostList: opts?.hostList,
            preferredHostId: preferredHostId || undefined,
          });
        } else if (opts?.isInitialMount) {
          activeSlugRef.current = '';
          prevLoadedSlugRef.current = '';
          setActiveSlug('');
          setActiveFlow(null);
          const fallbackHost = preferredHostId || opts.hostList?.[0]?.id || '';
          effectiveHostIdRef.current = fallbackHost;
          setSelectedHostId(fallbackHost);
        }

        if (nextSeed.runId) {
          await hydrateRunFromDetail(nextSeed.runId, {
            preferredHostId: preferredHostId || undefined,
            hostList: opts?.hostList,
          });
        }

        if (nextSeed.stepId) {
          const targetStepId = nextSeed.stepId;
          setExpandedSteps((prev) => ({ ...prev, [targetStepId]: true }));
          setPendingScrollStepId(targetStepId);
        }
      } finally {
        onClearSeedRef.current?.();
      }
    },
    [loadFlowDetail, hydrateRunFromDetail, resetRunState],
  );

  const reloadAll = useCallback(async () => {
    setLoading(true);
    try {
      const [flowList, tplList, hostList] = await Promise.all([
        FlowApi.listFlows().catch(() => []),
        FlowApi.listTemplates().catch(() => []),
        HostsApi.list().catch(() => []),
      ]);
      hostsRef.current = hostList;
      setFlows(flowList);
      setTemplates(tplList);
      setHosts(hostList);

      let loadedViaSeed = false;
      while (
        pendingSeedRef.current &&
        lastSeedNonceRef.current !== pendingSeedRef.current.nonce
      ) {
        const nextSeed = pendingSeedRef.current;
        pendingSeedRef.current = null;
        lastSeedNonceRef.current = nextSeed.nonce;
        await applySeed(nextSeed, {
          flowList,
          hostList,
          isInitialMount: !loadedViaSeed,
        });
        loadedViaSeed = true;
      }

      if (!loadedViaSeed) {
        const cur = activeSlugRef.current;
        const onboarding = flowList.find((f) => f.slug === RECOMMENDED_TEMPLATE_ID);
        const chosen =
          cur && flowList.some((f) => f.slug === cur)
            ? cur
            : (onboarding?.slug ?? flowList[0]?.slug ?? '');
        if (chosen) {
          activeSlugRef.current = chosen;
          setActiveSlug(chosen);
          await loadFlowDetail(chosen, { hostList });
        } else {
          activeSlugRef.current = '';
          prevLoadedSlugRef.current = '';
          setActiveSlug('');
          setActiveFlow(null);
          effectiveHostIdRef.current = hostList[0]?.id ?? '';
          setSelectedHostId(hostList[0]?.id ?? '');
        }
      }

      while (
        pendingSeedRef.current &&
        lastSeedNonceRef.current !== pendingSeedRef.current.nonce
      ) {
        const nextSeed = pendingSeedRef.current;
        pendingSeedRef.current = null;
        lastSeedNonceRef.current = nextSeed.nonce;
        await applySeed(nextSeed, { hostList });
      }
      initialLoadDoneRef.current = true;
    } catch (err) {
      initialLoadDoneRef.current = true;
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [loadFlowDetail, applySeed]);

  useEffect(() => {
    void reloadAll();
    let active = true;
    let hostsTimer: number | null = null;
    const clearExpandKey = (sid: string) =>
      setExpandedSteps((prev) => {
        if (!(sid in prev)) return prev;
        const next = { ...prev };
        delete next[sid];
        return next;
      });
    const isStaleRunId = (runId?: string) => {
      if (!runId) return false;
      if (ignoredRunIdsRef.current.has(runId)) return true;
      if (runningRef.current && activeRunIdRef.current && activeRunIdRef.current !== runId) {
        return true;
      }
      return false;
    };
    const isOtherHost = (hostId?: string) => {
      if (!hostId || hostId === '__aggregate__') return false;
      return Boolean(effectiveHostIdRef.current && hostId !== effectiveHostIdRef.current);
    };

    const unsub = LogsApi.subscribe(
      (ev, data) => {
        if (!active) return;
        if (ev === 'flow:updated') {
          const payload = (data && typeof data === 'object' ? data : {}) as {
            slug?: string;
            action?: string;
          };
          void FlowApi.listFlows()
            .then((list) => {
              if (!active) return;
              setFlows(list);
              if (payload.slug && payload.slug === activeSlugRef.current) {
                if (payload.action === 'deleted') {
                  resetRunState();
                  const nextSlug = list[0]?.slug ?? '';
                  activeSlugRef.current = nextSlug;
                  if (!nextSlug) prevLoadedSlugRef.current = '';
                  setActiveSlug(nextSlug);
                  if (nextSlug) void loadFlowDetail(nextSlug);
                  else setActiveFlow(null);
                } else {
                  void loadFlowDetail(payload.slug);
                  if (
                    payload.action === 'updated' ||
                    payload.action === 'file_written' ||
                    payload.action === 'upsert' ||
                    payload.action === 'undo'
                  ) {
                    flashAiUpdatedHint();
                  }
                }
              } else if (!activeSlugRef.current && list[0]?.slug) {
                activeSlugRef.current = list[0].slug;
                setActiveSlug(list[0].slug);
                void loadFlowDetail(list[0].slug);
              }
            })
            .catch(() => {});
          if (payload.action === 'schedule_updated' || payload.action === 'schedule_deleted') {
            onSchedulesChangedRef.current?.();
          }
        } else if (ev === 'flow:run' && data && typeof data === 'object') {
          const raw = data as {
            event?: string;
            eventType?: string;
            runId?: string;
            slug?: string;
            hostId?: string;
            stepId?: string;
            status?: string;
            summary?: string;
            output?: Record<string, unknown> | null;
          };
          if (raw.slug && activeSlugRef.current && raw.slug !== activeSlugRef.current) return;
          const evtKind = raw.event || raw.eventType || '';
          if (evtKind === 'flow:run_started' && raw.runId) {
            if (ignoredRunIdsRef.current.has(raw.runId) || isOtherHost(raw.hostId)) return;
            activeRunIdRef.current = raw.runId;
            runningRef.current = true;
            setRunning(true);
            setChoiceError('');
            setRunUi((prev) => ({ ...prev, runId: raw.runId || prev.runId, status: 'running' }));
          } else if (evtKind === 'flow:canary_paused') {
            if (isStaleRunId(raw.runId) || isOtherHost(raw.hostId)) return;
            runningRef.current = false;
            setRunning(false);
            setRunUi((prev) => ({
              ...prev,
              runId: raw.runId || prev.runId,
              status: 'paused',
              canaryPaused: true,
            }));
          } else if (evtKind === 'flow:choice_required') {
            if (isStaleRunId(raw.runId) || isOtherHost(raw.hostId)) return;
            if (raw.runId) activeRunIdRef.current = raw.runId;
            runningRef.current = false;
            setRunning(false);
            setRunningStepId('');
            clearExpandKey(raw.stepId || '03-reconcile-singbox');
            setRunUi((prev) => applyChoiceRequiredToRunUi(prev, raw, activeSlugRef.current));
          } else if (evtKind === 'flow:run_finished') {
            if (isStaleRunId(raw.runId) || isOtherHost(raw.hostId)) return;
            runningRef.current = false;
            setRunning(false);
            setRunningStepId('');
            setRunUi((prev) => ({
              ...prev,
              runId: raw.runId || prev.runId,
              status: normalizeFlowStatus(raw.status || 'passed'),
              summary: raw.summary || prev.summary,
              canaryPaused: false,
            }));
            if (activeSlugRef.current) void loadFlowDetail(activeSlugRef.current);
          }
        } else if (ev === 'flow:step' && data && typeof data === 'object') {
          const rec = data as FlowRunStepRecord;
          if (rec.slug && activeSlugRef.current && rec.slug !== activeSlugRef.current) return;
          if (isStaleRunId(rec.runId) || isOtherHost(rec.hostId)) return;
          if (rec.runId) activeRunIdRef.current = rec.runId;
          const norm = normalizeFlowStatus(rec.status);
          if (norm === 'running') {
            setRunningStepId((prevId) => {
              if (prevId !== rec.stepId) setStepStartedAtMs(Date.now());
              return rec.stepId;
            });
          } else if (norm === 'waiting_choice') {
            runningRef.current = false;
            setRunning(false);
            setRunningStepId('');
            clearExpandKey(rec.stepId);
          } else if (norm === 'failed') {
            clearExpandKey(rec.stepId);
          }
          setRunUi((prev) => applyStepRecordToRunUi(prev, rec));
        } else if (ev === 'flow:step_log' && data && typeof data === 'object') {
          const logEv = data as FlowStepLogEvent;
          if (logEv.slug && activeSlugRef.current && logEv.slug !== activeSlugRef.current) return;
          if (isStaleRunId(logEv.runId) || isOtherHost(logEv.hostId)) return;
          if (!logEv.stepId || (!logEv.chunk && !logEv.line)) return;
          setRunUi((prev) => ({
            ...prev,
            logsByStep: {
              ...prev.logsByStep,
              [logEv.stepId]: appendStepLogChunk(
                prev.logsByStep[logEv.stepId] || '',
                logEv.chunk,
                logEv.line,
              ),
            },
          }));
        } else if (ev === 'flow:artifact' && data && typeof data === 'object') {
          const art = data as Record<string, unknown>;
          const artSlug = typeof art.slug === 'string' ? art.slug : '';
          const artRunId = typeof art.runId === 'string' ? art.runId : '';
          const artHostId = typeof art.hostId === 'string' ? art.hostId : '';
          if (artSlug && activeSlugRef.current && artSlug !== activeSlugRef.current) return;
          if (isStaleRunId(artRunId) || isOtherHost(artHostId)) return;
          setRunUi((prev) => ({ ...prev, artifacts: [...prev.artifacts, art] }));
        } else if (ev === 'vps:updated' && hostsTimer === null) {
          hostsTimer = window.setTimeout(() => {
            hostsTimer = null;
            if (!active) return;
            void HostsApi.list()
              .then((list) => {
                if (!active) return;
                hostsRef.current = list;
                const prevEffectiveHostId = effectiveHostIdRef.current;
                const activeHostRemoved = Boolean(
                  prevEffectiveHostId && !list.some((h) => h.id === prevEffectiveHostId),
                );
                const curRun = runUiRef.current;
                const runMatchesRemovedHost =
                  activeHostRemoved &&
                  (curRun.hostIds.includes(prevEffectiveHostId) ||
                    prevEffectiveHostId in curRun.stepsByHost ||
                    prevEffectiveHostId in curRun.hostStatus);
                if (runMatchesRemovedHost) {
                  if (runningRef.current && activeRunIdRef.current) {
                    void FlowApi.cancelRun(activeRunIdRef.current).catch(() => {});
                  }
                  resetRunState();
                }
                setHosts(list);
                setSelectedHostId((cur) => {
                  const next = cur && list.some((h) => h.id === cur) ? cur : (list[0]?.id ?? '');
                  effectiveHostIdRef.current = next;
                  return next;
                });
              })
              .catch(() => {});
          }, 150);
        }
      },
      { events: FLOW_SUBSCRIBED_EVENTS },
    );
    return () => {
      active = false;
      if (hostsTimer !== null) window.clearTimeout(hostsTimer);
      unsub();
    };
  }, [reloadAll, loadFlowDetail, flashAiUpdatedHint, resetRunState]);

  useEffect(() => {
    if (!seed || lastSeedNonceRef.current === seed.nonce) return;
    if (!initialLoadDoneRef.current) {
      pendingSeedRef.current = seed;
      return;
    }
    lastSeedNonceRef.current = seed.nonce;
    const queuedSeed = seed;
    seedChainRef.current = seedChainRef.current.then(() => applySeed(queuedSeed));
  }, [seed, applySeed]);

  useEffect(() => {
    if (!pendingScrollStepId || !activeFlow) return;
    const escaped = pendingScrollStepId.replace(/["\\]/g, '\\$&');
    const el = document.querySelector(`[data-testid="flow-step-row-${escaped}"]`);
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }
    setPendingScrollStepId('');
  }, [pendingScrollStepId, activeFlow]);

  useEffect(() => {
    if (!agentDrawerOpen) {
      userExpandedWhileDrawerOpenRef.current = false;
      if (autoCollapsedByDrawerRef.current) {
        autoCollapsedByDrawerRef.current = false;
        setSidebarCollapsed(false);
      }
      return;
    }

    const syncForDrawer = () => {
      if (isNarrowDesktopViewport()) {
        if (!sidebarCollapsedRef.current && !userExpandedWhileDrawerOpenRef.current) {
          autoCollapsedByDrawerRef.current = true;
          setSidebarCollapsed(true);
        }
      } else if (autoCollapsedByDrawerRef.current) {
        autoCollapsedByDrawerRef.current = false;
        setSidebarCollapsed(false);
      }
    };

    syncForDrawer();
    if (typeof window === 'undefined') return;
    window.addEventListener('resize', syncForDrawer);
    return () => window.removeEventListener('resize', syncForDrawer);
  }, [agentDrawerOpen]);

  const handleToggleDesktopSidebar = useCallback(() => {
    setSidebarCollapsed((prev) => {
      const next = !prev;
      autoCollapsedByDrawerRef.current = false;
      userExpandedWhileDrawerOpenRef.current = Boolean(agentDrawerOpen && !next);
      return next;
    });
  }, [agentDrawerOpen]);

  useEffect(() => {
    if (activeFlow) {
      onActiveFlowChangeRef.current?.({
        slug: activeFlow.detail.summary.slug,
        name: localizeFlowName(activeFlow.detail.summary.slug, activeFlow.detail.spec.name, locale),
        dirPath: activeFlow.detail.summary.dirPath,
      });
    } else {
      onActiveFlowChangeRef.current?.(null);
    }
  }, [activeFlow, locale]);
  useEffect(() => () => onActiveFlowChangeRef.current?.(null), []);

  const steps = useMemo(
    () => (activeFlow?.detail.spec.steps ?? []).filter(isStepEnabled),
    [activeFlow],
  );
  const currentBinding: FlowBinding = useMemo(
    () =>
      activeFlow?.binding ?? {
        slug: activeFlow?.detail.summary.slug ?? '',
        mode: 'static',
        hostIds: selectedHostId ? [selectedHostId] : [],
        params: { reconcile_action: reconcilePolicy },
        canaryFirst: false,
      },
    [activeFlow, selectedHostId, reconcilePolicy],
  );

  const selectedHost = useMemo(() => {
    if (selectedHostId) {
      const found = hosts.find((h) => h.id === selectedHostId);
      if (found) return found;
    }
    const boundId = currentBinding.hostIds[0];
    if (boundId) {
      const bound = hosts.find((h) => h.id === boundId);
      if (bound) return bound;
    }
    return hosts[0] ?? null;
  }, [hosts, selectedHostId, currentBinding.hostIds]);

  const effectiveHostId = selectedHost?.id ?? '';
  effectiveHostIdRef.current = effectiveHostId;

  const hostDotTone = !selectedHost
    ? 'bg-[var(--rh-text-muted)]/45'
    : isHostOnlineStatus(selectedHost.status)
      ? 'bg-[var(--rh-success)]'
      : 'bg-[var(--rh-danger)]';

  const activePriorStepSet = useMemo(
    () => new Set(runUi.priorStepsByHost[effectiveHostId] ?? []),
    [runUi.priorStepsByHost, effectiveHostId],
  );

  const getStepRunRec = useCallback(
    (step: FlowStep): FlowRunStepRecord | null => {
      if (step.kind === 'agent' && step.agentScope === 'aggregate') {
        return runUi.stepsByHost.__aggregate__?.[step.id] ?? null;
      }
      return (
        runUi.stepsByHost[effectiveHostId]?.[step.id] ??
        runUi.stepsByHost.__aggregate__?.[step.id] ??
        null
      );
    },
    [runUi.stepsByHost, effectiveHostId],
  );

  const flowDisplayTitle = activeFlow
    ? localizeFlowName(activeFlow.detail.summary.slug, activeFlow.detail.spec.name, locale)
    : translateWithFallback(
        locale,
        'flow.runbook.onboardingDefaultName',
        '新主机四步上线',
        '4-Step Host Onboarding',
      );

  const {
    nextCursorIndex,
    firstFailedStepId,
    hasWaitingChoice,
    allStepsDone,
    hasRunActivity,
    recordedTotalMs,
  } = useMemo(() => {
    let nextIdx = -1;
    let failedId = '';
    const hostScopedStatus = effectiveHostId ? runUi.hostStatus[effectiveHostId] : '';
    const runTargetsActiveHost =
      !effectiveHostId ||
      runUi.hostIds.length === 0 ||
      runUi.hostIds.includes(effectiveHostId);
    let waiting =
      isFlowStatusWaitingChoice(hostScopedStatus) ||
      (runTargetsActiveHost && isFlowStatusWaitingChoice(runUi.status));
    let anyActivity = (runTargetsActiveHost && runUi.status !== 'idle') || running;
    let sumMs = 0;

    steps.forEach((s, idx) => {
      const rec = getStepRunRec(s);
      const isPrior = activePriorStepSet.has(s.id);
      const norm = rec?.status ? normalizeFlowStatus(rec.status) : isPrior ? 'checkpoint' : 'idle';
      if (rec || isPrior) anyActivity = true;
      if (rec?.durationMs && rec.durationMs > 0) sumMs += rec.durationMs;
      if (norm === 'waiting_choice') waiting = true;
      if (!failedId && norm === 'failed') failedId = s.id;
      const done =
        norm === 'passed' ||
        norm === 'checkpoint' ||
        norm === 'partial' ||
        isFlowStatusSkipped(norm);
      if (nextIdx === -1 && !done) nextIdx = idx;
    });

    return {
      nextCursorIndex: nextIdx,
      firstFailedStepId: failedId,
      hasWaitingChoice: waiting,
      allStepsDone: steps.length > 0 && nextIdx === -1 && !waiting && !failedId,
      hasRunActivity: anyActivity,
      recordedTotalMs: sumMs,
    };
  }, [
    steps,
    getStepRunRec,
    activePriorStepSet,
    runUi.status,
    runUi.hostStatus,
    runUi.hostIds,
    effectiveHostId,
    running,
  ]);

  const persistBindingPatch = useCallback(
    async (patch: Partial<FlowBinding>) => {
      if (!activeFlow) return;
      try {
        const saved = await FlowApi.updateBinding({
          ...currentBinding,
          ...patch,
          slug: activeFlow.detail.summary.slug,
        });
        setActiveFlow((prev) =>
          prev && prev.detail.summary.slug === saved.slug ? { ...prev, binding: saved } : prev,
        );
        setFlows((prev) => prev.map((f) => (f.slug === saved.slug ? { ...f, binding: saved } : f)));
      } catch {
      }
    },
    [activeFlow, currentBinding],
  );

  const handleSelectFlow = (slug: string) => {
    if (runningRef.current && activeRunIdRef.current) {
      void FlowApi.cancelRun(activeRunIdRef.current).catch(() => {});
    }
    activeSlugRef.current = slug;
    setActiveSlug(slug);
    resetRunState();
    setAiPromptOpen(false);
    setAiPromptDraft('');
    setSingBoxMissingPrompt(false);
    setErrorMsg('');
    void loadFlowDetail(slug);
  };

  const handleHostChange = (nextHostId: string) => {
    if (nextHostId === effectiveHostId) return;
    if (runningRef.current && activeRunIdRef.current) {
      void FlowApi.cancelRun(activeRunIdRef.current).catch(() => {});
    }
    effectiveHostIdRef.current = nextHostId;
    setSelectedHostId(nextHostId);
    resetRunState();
    setErrorMsg('');
    if (activeFlow && nextHostId) {
      void persistBindingPatch({ mode: 'static', hostIds: [nextHostId] });
    }
  };

  const handlePolicyChange = (nextPolicy: ReconcilePolicy) => {
    setReconcilePolicy(nextPolicy);
    if (!runningRef.current && (hasWaitingChoice || allStepsDone || hasRunActivity)) {
      resetRunState();
    }
    if (activeFlow) {
      void persistBindingPatch({
        params: { ...(currentBinding.params ?? {}), reconcile_action: nextPolicy },
      });
    }
  };

  const executeFlowRun = async (opts?: {
    onlyStepId?: string;
    startFromStepId?: string;
    resetBefore?: boolean;
  }) => {
    if (!activeFlow || runningRef.current || resolvingRef.current) return;
    if (!effectiveHostId) {
      setErrorMsg(t('flow.hosts.noneSelected'));
      return;
    }

    runningRef.current = true;
    lastRunWasSingleStepRef.current = Boolean(opts?.onlyStepId);
    const token = ++runTokenRef.current;
    const preserveSteps = Boolean(
      !opts?.resetBefore && (opts?.onlyStepId || opts?.startFromStepId),
    );
    const startingStepId = opts?.onlyStepId || opts?.startFromStepId || steps[0]?.id || '';
    const startIdx = steps.findIndex((s) => s.id === startingStepId);
    const downstreamIds =
      opts?.startFromStepId && startIdx >= 0
        ? steps.slice(startIdx).map((s) => s.id)
        : startingStepId
          ? [startingStepId]
          : [];

    activeRunIdRef.current = '';
    setErrorMsg('');
    setChoiceError('');
    setSingBoxMissingPrompt(false);
    const runStartMs = Date.now();
    setRunning(true);
    setRunningStepId(startingStepId);
    setStepStartedAtMs(runStartMs);

    if (!preserveSteps) {
      setTotalClockState((prev) => ({
        baseMs: 0,
        startedAtMs: runStartMs,
        resetSeq: prev.resetSeq + 1,
      }));
      setExpandedSteps({});
      setStepSheetTabs({});
    } else {
      setTotalClockState((prev) => ({
        baseMs: recordedTotalMs,
        startedAtMs: runStartMs,
        resetSeq: prev.resetSeq + 1,
      }));
      if (downstreamIds.length > 0) {
        setStepSheetTabs((prev) => {
          const next = { ...prev };
          for (const sid of downstreamIds) delete next[sid];
          return next;
        });
      }
    }

    setRunUi((prev) => {
      const base = preserveSteps ? prev : emptyRunUiState();
      const nextLogs = { ...base.logsByStep };
      for (const sid of downstreamIds) delete nextLogs[sid];

      const prevHostMap = preserveSteps ? { ...(base.stepsByHost[effectiveHostId] ?? {}) } : {};
      if (opts?.startFromStepId && startIdx >= 0) {
        for (const sid of downstreamIds) delete prevHostMap[sid];
      }
      if (startingStepId) {
        prevHostMap[startingStepId] = {
          runId: '',
          slug: activeFlow.detail.summary.slug,
          hostId: effectiveHostId,
          stepId: startingStepId,
          stepIndex: Math.max(0, startIdx),
          kind: steps.find((s) => s.id === startingStepId)?.kind ?? 'script',
          status: 'running',
          summary: '',
          durationMs: 0,
          startedAt: new Date().toISOString(),
        };
      }

      return {
        ...base,
        runId: '',
        status: 'running',
        hostIds: [effectiveHostId],
        hostStatus: { ...base.hostStatus, [effectiveHostId]: 'running' },
        logsByStep: nextLogs,
        stepsByHost: {
          ...base.stepsByHost,
          [effectiveHostId]: prevHostMap,
        },
      };
    });

    try {
      const resp = await FlowApi.runFlow({
        slug: activeFlow.detail.summary.slug,
        hostIdsOverride: [effectiveHostId],
        params: { ...(currentBinding.params ?? {}), reconcile_action: reconcilePolicy },
        onlyStepId: opts?.onlyStepId,
        startFromStepId: opts?.startFromStepId,
        triggerSource: opts?.onlyStepId ? 'step_test' : 'manual',
      });
      if (token !== runTokenRef.current) return;
      if (resp.singBoxMissing) setSingBoxMissingPrompt(true);

      if (resp.result) {
        const nextResult = resp.result;
        activeRunIdRef.current = nextResult.run.id;
        setRunUi((prev) =>
          mergeFlowRunResultIntoState(prev, nextResult, [effectiveHostId], locale, preserveSteps),
        );
        setExpandedSteps({});
        await loadFlowDetail(activeFlow.detail.summary.slug);
      } else if (resp.error) {
        setErrorMsg(resp.error);
        setRunUi((prev) => finalizeRunningStepsInRunUi(prev, 'failed', resp.error));
      } else {
        setRunUi((prev) => finalizeRunningStepsInRunUi(prev, 'paused'));
      }
    } catch (err) {
      if (token !== runTokenRef.current) return;
      const msg = err instanceof Error ? err.message : String(err);
      if (/sing-box/i.test(msg)) setSingBoxMissingPrompt(true);
      setErrorMsg(msg);
      setRunUi((prev) => finalizeRunningStepsInRunUi(prev, 'failed', msg));
    } finally {
      if (token === runTokenRef.current) {
        runningRef.current = false;
        setRunning(false);
        setRunningStepId('');
      }
    }
  };

  const handleStepClick = () => {
    if (
      !activeFlow ||
      runningRef.current ||
      resolvingRef.current ||
      hasWaitingChoice ||
      steps.length === 0
    ) {
      return;
    }
    if (allStepsDone) {
      void executeFlowRun({ onlyStepId: steps[0].id, resetBefore: true });
      return;
    }
    const target = steps[nextCursorIndex >= 0 ? nextCursorIndex : 0];
    if (target) void executeFlowRun({ onlyStepId: target.id });
  };

  const handleRunClick = () => {
    if (!activeFlow) return;
    if (runningRef.current) {
      runTokenRef.current += 1;
      const cancelId = activeRunIdRef.current || runUi.runId;
      if (cancelId) {
        ignoredRunIdsRef.current.add(cancelId);
        void FlowApi.cancelRun(cancelId).catch(() => {});
      }
      runningRef.current = false;
      setRunning(false);
      setRunningStepId('');
      setRunUi((prev) => finalizeRunningStepsInRunUi(prev, 'paused'));
      return;
    }
    if (hasWaitingChoice || resolvingRef.current) return;
    if (allStepsDone) void executeFlowRun({ resetBefore: true });
    else if (firstFailedStepId) void executeFlowRun({ startFromStepId: firstFailedStepId });
    else if (nextCursorIndex > 0 && steps[nextCursorIndex]) {
      void executeFlowRun({ startFromStepId: steps[nextCursorIndex].id });
    } else void executeFlowRun({ resetBefore: true });
  };

  const handleResolveChoice = async (stepId: string, choice: 'reuse' | 'reinstall') => {
    if (!activeFlow || resolvingRef.current || runningRef.current) return;
    resolvingRef.current = true;
    runningRef.current = true;
    const token = ++runTokenRef.current;
    const slug = activeFlow.detail.summary.slug;
    setChoiceError('');
    setResolvingChoice({ stepId, choice });
    const resolveStartMs = Date.now();
    setRunning(true);
    setRunningStepId(stepId);
    setStepStartedAtMs(resolveStartMs);
    setTotalClockState((prev) => ({
      baseMs: recordedTotalMs,
      startedAtMs: resolveStartMs,
      resetSeq: prev.resetSeq + 1,
    }));
    try {
      const resp = await FlowApi.resolveFlowChoice({
        slug,
        runId: runUi.runId,
        hostId: effectiveHostId || undefined,
        stepId,
        onlyStepId: lastRunWasSingleStepRef.current || undefined,
        choice,
      });
      if (token !== runTokenRef.current) return;
      if (resp.singBoxMissing) setSingBoxMissingPrompt(true);
      if (resp.result) {
        const nextResult = resp.result;
        activeRunIdRef.current = nextResult.run.id;
        setRunUi((prev) =>
          mergeFlowRunResultIntoState(
            prev,
            nextResult,
            effectiveHostId ? [effectiveHostId] : prev.hostIds,
            locale,
            true,
          ),
        );
        setExpandedSteps({});
        await loadFlowDetail(slug);
      } else if (resp.error) {
        setChoiceError(resp.error);
      }
    } catch (err) {
      if (token === runTokenRef.current) {
        setChoiceError(err instanceof Error ? err.message : String(err));
      }
    } finally {
      if (token === runTokenRef.current) {
        resolvingRef.current = false;
        runningRef.current = false;
        setResolvingChoice(null);
        setRunning(false);
        setRunningStepId('');
      }
    }
  };

  const handleApplyAiPrompt = () => {
    const val = aiPromptDraft.trim();
    if (!val || !activeFlow) return;
    setAiPromptOpen(false);
    setAiPromptDraft('');
    const policyMatch = detectLocalPolicyToggle(val);
    if (policyMatch) {
      handlePolicyChange(policyMatch.policy);
      if (policyMatch.purePolicyOnly) {
        flashAiUpdatedHint();
        return;
      }
    }
    onAskAgent({
      hostIds: effectiveHostId ? [effectiveHostId] : [],
      flowSlug: activeFlow.detail.summary.slug,
      flowName: flowDisplayTitle,
      prompt: val,
    });
  };

  const handleQuickCreateOnboarding = async () => {
    if (creatingOnboarding) return;
    setCreatingOnboarding(true);
    setErrorMsg('');
    try {
      const tpl =
        templates.find((x) => x.id === RECOMMENDED_TEMPLATE_ID) ??
        sortTemplatesWithRecommendedFirst(templates)[0];
      const loc = tpl
        ? localizeTemplateMeta(tpl, locale)
        : {
            name: translateWithFallback(
              locale,
              'flow.runbook.onboardingDefaultName',
              '新主机四步上线',
              '4-Step Host Onboarding',
            ),
            description: '',
          };
      const created = await FlowApi.createFlow({
        templateId: tpl?.id || RECOMMENDED_TEMPLATE_ID,
        slug: tpl?.defaultSlug || RECOMMENDED_TEMPLATE_ID,
        name: loc.name,
        description: loc.description || undefined,
      });
      activeSlugRef.current = created.detail.summary.slug;
      prevLoadedSlugRef.current = created.detail.summary.slug;
      setActiveFlow(created);
      setActiveSlug(created.detail.summary.slug);
      resetRunState();
      const list = await FlowApi.listFlows().catch(() => null);
      if (list) setFlows(list);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setCreatingOnboarding(false);
    }
  };

  const handleUndoAiChange = async () => {
    if (!activeFlow) return;
    try {
      setActiveFlow(await FlowApi.undoLastAIChange(activeFlow.detail.summary.slug));
      const list = await FlowApi.listFlows().catch(() => null);
      if (list) setFlows(list);
      flashAiUpdatedHint();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const handleDeleteActiveFlow = async () => {
    if (!activeFlow || deletingFlow) return;
    setDeletingFlow(true);
    try {
      await FlowApi.deleteFlow(activeFlow.detail.summary.slug);
      setDeleteConfirmOpen(false);
      resetRunState();
      const list = await FlowApi.listFlows().catch(() => []);
      setFlows(list);
      if (list[0]?.slug) {
        activeSlugRef.current = list[0].slug;
        setActiveSlug(list[0].slug);
        await loadFlowDetail(list[0].slug);
      } else {
        activeSlugRef.current = '';
        prevLoadedSlugRef.current = '';
        setActiveSlug('');
        setActiveFlow(null);
      }
      onSchedulesChangedRef.current?.();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setDeletingFlow(false);
    }
  };

  const handleDownloadSingBoxInline = async () => {
    if (downloadingSingBox) return;
    setDownloadingSingBox(true);
    try {
      await SettingsApi.downloadManagedSingBox('');
      setSingBoxMissingPrompt(false);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setDownloadingSingBox(false);
    }
  };

  const handleCopyStepUri = useCallback((stepId: string, uri: string) => {
    void copyTextSafe(uri);
    setCopiedStepId(stepId);
    if (copiedTimerRef.current !== null) window.clearTimeout(copiedTimerRef.current);
    copiedTimerRef.current = window.setTimeout(() => {
      copiedTimerRef.current = null;
      setCopiedStepId('');
    }, 1500);
  }, []);

  const handleToggleStepQr = useCallback(
    (stepId: string, uri: string) => {
      if (inlineQrStepId === stepId) {
        qrSeqRef.current += 1;
        setInlineQrStepId('');
        setInlineQrDataUri('');
        return;
      }
      const seq = ++qrSeqRef.current;
      setInlineQrStepId(stepId);
      setInlineQrDataUri('');
      void generateOfflineQrDataUri(uri).then((dataUri) => {
        if (seq === qrSeqRef.current) setInlineQrDataUri(dataUri);
      });
    },
    [inlineQrStepId],
  );

  const runBtnLabel = running
    ? translateWithFallback(locale, 'flow.runbook.stopBtn', '停止', 'Stop')
    : hasWaitingChoice
      ? translateWithFallback(locale, 'flow.runbook.waitingChoiceBtn', '等待选择', 'Awaiting Choice')
      : allStepsDone
        ? translateWithFallback(locale, 'flow.runbook.rerunBtn', '重新运行', 'Re-run')
        : firstFailedStepId ||
            runUi.status === 'paused' ||
            runUi.status === 'canceled' ||
            runUi.status === 'aborted' ||
            nextCursorIndex > 0
          ? translateWithFallback(locale, 'flow.runbook.continueBtn', '继续', 'Resume')
          : translateWithFallback(locale, 'flow.runbook.runBtn', '运行', 'Run');

  return (
    <div
      data-testid="flow-workspace"
      data-agent-drawer-open={agentDrawerOpen ? 'true' : 'false'}
      data-sidebar-collapsed={sidebarCollapsed ? 'true' : 'false'}
      className="rh-flow-workspace flex min-h-0 min-w-0 flex-1 overflow-hidden bg-[var(--rh-bg-canvas)] text-[13px] text-[var(--rh-text-primary)]"
    >
      <FlowSidebar
        locale={locale}
        flows={flows}
        activeSlug={activeSlug}
        activeRunStatus={runUi.status}
        desktopCollapsed={sidebarCollapsed}
        mobileOpen={mobileSidebarOpen}
        onCloseMobile={() => {
          setMobileSidebarOpen(false);
          window.setTimeout(() => mobileSidebarBtnRef.current?.focus(), 0);
        }}
        onSelectFlow={handleSelectFlow}
        onOpenNewModal={() => setNewModalOpen(true)}
      />

      <main className="rh-flow-stage min-h-0 min-w-0 flex-1 overflow-y-auto">
        <div className="rh-flow-stage-inner mx-auto max-w-[680px] px-6 pt-9 pb-20">
          <header
            data-testid="flow-topbar"
            className="rh-flow-topbar flex items-center justify-between gap-4"
          >
            <div className="flex min-w-0 items-center gap-2">
              <button
                ref={mobileSidebarBtnRef}
                type="button"
                aria-label={translateWithFallback(
                  locale,
                  'flow.runbook.toggleListAria',
                  '打开流程列表',
                  'Toggle flow list',
                )}
                data-testid="flow-mobile-sidebar-btn"
                onClick={() => setMobileSidebarOpen(true)}
                className="inline-flex h-7 w-7 shrink-0 cursor-pointer items-center justify-center rounded-md border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)] md:hidden"
              >
                <PanelLeftIcon className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
              <button
                type="button"
                aria-label={translateWithFallback(
                  locale,
                  'flow.sidebar.toggle',
                  '展开或收起流程列表',
                  'Toggle flows sidebar',
                )}
                aria-expanded={!sidebarCollapsed}
                aria-controls="flow-sidebar-panel"
                data-testid="flow-sidebar-toggle-btn"
                onClick={handleToggleDesktopSidebar}
                className={cn(
                  'hidden h-7 w-7 shrink-0 cursor-pointer items-center justify-center rounded-md border transition-colors md:inline-flex',
                  sidebarCollapsed
                    ? 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-secondary)] hover:border-[var(--rh-border-strong)] hover:text-[var(--rh-text-primary)]'
                    : 'border-transparent text-[var(--rh-text-muted)] hover:border-[var(--rh-border-subtle)] hover:bg-[var(--rh-bg-surface)] hover:text-[var(--rh-text-primary)]',
                )}
              >
                {sidebarCollapsed ? (
                  <PanelLeftOpenIcon className="h-3.5 w-3.5" aria-hidden="true" />
                ) : (
                  <PanelLeftCloseIcon className="h-3.5 w-3.5" aria-hidden="true" />
                )}
              </button>
              <h1
                data-testid="flow-title"
                className="m-0 truncate text-[17px] font-medium tracking-[-0.015em] text-[var(--rh-text-primary)]"
              >
                {flowDisplayTitle}
              </h1>
            </div>

            <div className="flex shrink-0 items-center gap-2">
              {activeFlow && (
                <>
                  <button
                    type="button"
                    data-testid="flow-step-btn"
                    disabled={
                      running || Boolean(resolvingChoice) || hasWaitingChoice || steps.length === 0
                    }
                    onClick={handleStepClick}
                    className="h-8 cursor-pointer rounded-lg border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-3 text-[13px] font-medium text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-border-strong)] hover:text-[var(--rh-text-primary)] disabled:cursor-not-allowed disabled:opacity-45"
                  >
                    {translateWithFallback(locale, 'flow.runbook.stepBtn', '单步', 'Step')}
                  </button>

                  <button
                    type="button"
                    data-testid="flow-run-btn"
                    disabled={hasWaitingChoice || Boolean(resolvingChoice) || steps.length === 0}
                    onClick={handleRunClick}
                    className="inline-flex h-8 min-w-[96px] cursor-pointer items-center justify-center gap-2 rounded-lg bg-[var(--rh-text-primary)] px-3.5 text-[13px] font-medium text-[var(--rh-bg-canvas)] transition-opacity hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    <span data-testid="flow-run-btn-label">{runBtnLabel}</span>
                    {hasRunActivity && (
                      <FlowElapsedClock
                        running={running}
                        baseMs={totalClockState.baseMs}
                        startedAtMs={totalClockState.startedAtMs}
                        recordedMs={recordedTotalMs}
                        resetSeq={totalClockState.resetSeq}
                      />
                    )}
                  </button>
                </>
              )}

              <FlowOverflowMenu
                locale={locale}
                activeFlow={activeFlow}
                onOpenScheduleModal={() => setScheduleModalOpen(true)}
                onUndoAiChange={() => void handleUndoAiChange()}
                onOpenDeleteConfirm={() => setDeleteConfirmOpen(true)}
              />
            </div>
          </header>

          {activeFlow && (
            <div
              data-testid="flow-hosts-bar"
              className="mt-2.5 mb-5 flex flex-wrap items-center justify-between gap-y-2 text-[12px] text-[var(--rh-text-muted)]"
            >
              <div className="flex flex-wrap items-center gap-2">
                <label className="inline-flex items-center gap-1.5">
                  <span
                    className={cn('h-1.5 w-1.5 shrink-0 rounded-full', hostDotTone)}
                    aria-hidden="true"
                  />
                  <select
                    data-testid="flow-host-select"
                    aria-label={t('flow.hosts.label')}
                    value={effectiveHostId}
                    onChange={(e) => handleHostChange(e.target.value)}
                    className="rh-inline-select h-7 max-w-[260px] cursor-pointer rounded-md border border-[var(--rh-border-subtle)] pl-2 text-[12px] font-medium text-[var(--rh-text-primary)] focus:border-[var(--rh-border-strong)]"
                  >
                    {hosts.length === 0 ? (
                      <option value="">{t('flow.hosts.noneSelected')}</option>
                    ) : (
                      hosts.map((h) => (
                        <option key={h.id} value={h.id}>
                          {h.host ? `${h.name} · ${h.host}` : h.name}
                        </option>
                      ))
                    )}
                  </select>
                </label>

                <span className="opacity-40" aria-hidden="true">
                  ·
                </span>

                <label className="inline-flex items-center gap-1.5">
                  <span>
                    {translateWithFallback(
                      locale,
                      'flow.runbook.policyLabel',
                      '遇已有服务',
                      'If service exists',
                    )}
                  </span>
                  <select
                    data-testid="flow-policy-select"
                    aria-label={translateWithFallback(
                      locale,
                      'flow.runbook.policyLabel',
                      '遇已有服务',
                      'If service exists',
                    )}
                    value={reconcilePolicy}
                    onChange={(e) =>
                      handlePolicyChange(e.target.value === 'unattended' ? 'unattended' : 'auto')
                    }
                    className="rh-inline-select h-7 cursor-pointer rounded-md border border-[var(--rh-border-subtle)] pl-2 text-[12px] text-[var(--rh-text-primary)] focus:border-[var(--rh-border-strong)]"
                  >
                    <option value="auto">
                      {translateWithFallback(locale, 'flow.runbook.policyAsk', '询问我', 'Ask me')}
                    </option>
                    <option value="unattended">
                      {translateWithFallback(
                        locale,
                        'flow.runbook.policyReuse',
                        '直接测速',
                        'Reuse & Speedtest',
                      )}
                    </option>
                  </select>
                </label>
              </div>

              <div className="flex items-center gap-2.5">
                {aiUpdatedHint && (
                  <span
                    data-testid="flow-ai-updated-hint"
                    className="text-[12px] text-[var(--rh-success)]"
                  >
                    {translateWithFallback(
                      locale,
                      'flow.runbook.aiUpdatedHint',
                      '已更新步骤',
                      'Steps updated',
                    )}
                  </span>
                )}
                <button
                  ref={aiPromptToggleBtnRef}
                  type="button"
                  data-testid="flow-toggle-ai-prompt-btn"
                  onClick={() => setAiPromptOpen((v) => !v)}
                  className="cursor-pointer rounded text-[12px] text-[var(--rh-text-muted)] transition-colors hover:text-[var(--rh-text-primary)]"
                >
                  {translateWithFallback(
                    locale,
                    'flow.runbook.aiEditBtn',
                    '让 AI 修改流程',
                    'Edit with AI',
                  )}
                </button>
              </div>
            </div>
          )}

          {activeFlow && aiPromptOpen && (
            <div
              data-testid="flow-ai-prompt-drawer"
              className="mb-4 rounded-xl border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-2.5"
            >
              <div className="flex items-center gap-2">
                <input
                  ref={aiPromptInputRef}
                  type="text"
                  value={aiPromptDraft}
                  onChange={(e) => setAiPromptDraft(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      handleApplyAiPrompt();
                    } else if (e.key === 'Escape') {
                      e.preventDefault();
                      setAiPromptOpen(false);
                      window.setTimeout(() => aiPromptToggleBtnRef.current?.focus(), 0);
                    }
                  }}
                  aria-label={translateWithFallback(
                    locale,
                    'flow.runbook.aiEditBtn',
                    '让 AI 修改流程',
                    'Edit with AI',
                  )}
                  placeholder={translateWithFallback(
                    locale,
                    'flow.runbook.aiPromptPlaceholder',
                    '例如：加上流媒体解锁检测，或者已有协议直接测速不询问…',
                    'e.g. Add streaming unlock check, or reuse existing protocols without prompting…',
                  )}
                  data-testid="flow-ai-prompt-input"
                  className="flex-1 rounded bg-transparent px-1.5 py-0.5 text-[13px] text-[var(--rh-text-primary)] placeholder:text-[var(--rh-text-muted)]"
                />
                <button
                  type="button"
                  disabled={!aiPromptDraft.trim()}
                  data-testid="flow-apply-ai-prompt-btn"
                  onClick={handleApplyAiPrompt}
                  className="h-7 shrink-0 cursor-pointer rounded-md bg-[var(--rh-text-primary)] px-3 text-[12px] font-medium text-[var(--rh-bg-canvas)] transition-opacity hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-45"
                >
                  {translateWithFallback(locale, 'flow.runbook.aiApplyBtn', '更新', 'Apply')}
                </button>
              </div>
            </div>
          )}

          {errorMsg && (
            <Alert variant="danger" data-testid="flow-error-banner" className="mb-3.5 py-2">
              <AlertTriangleIcon className="h-4 w-4 shrink-0" />
              <span className="min-w-0 flex-1 text-[12px]">{errorMsg}</span>
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('core.agent.drawer.close')}
                onClick={() => setErrorMsg('')}
                className="h-6 w-6"
              >
                <XIcon className="h-3.5 w-3.5" />
              </Button>
            </Alert>
          )}

          {singBoxMissingPrompt && (
            <Alert variant="warning" data-testid="flow-singbox-missing-banner" className="mb-3.5">
              <div className="flex min-w-0 flex-1 flex-wrap items-center justify-between gap-2 text-[12px]">
                <span>{t('storage.singBoxMissing')}</span>
                <Button
                  type="button"
                  size="xs"
                  variant="primary"
                  disabled={downloadingSingBox}
                  data-testid="flow-inline-download-singbox-btn"
                  onClick={() => void handleDownloadSingBoxInline()}
                >
                  {downloadingSingBox ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : (
                    <DownloadIcon className="h-3 w-3" />
                  )}
                  <span>
                    {downloadingSingBox
                      ? t('storage.singBoxDownloading')
                      : t('storage.singBoxDownloadBtn')}
                  </span>
                </Button>
              </div>
            </Alert>
          )}

          {!loading && !activeFlow ? (
            <div
              data-testid="flow-empty-workspace"
              className="mt-6 flex flex-col items-center justify-center gap-4 rounded-xl border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-6 py-12 text-center"
            >
              <div className="space-y-1.5">
                <div className="text-[14px] font-medium text-[var(--rh-text-primary)]">
                  {translateWithFallback(
                    locale,
                    'flow.runbook.quickStartTitle',
                    '推荐从四步标准上线流程开始',
                    'Start with 4-Step Host Onboarding',
                  )}
                </div>
                <p className="m-0 max-w-[440px] text-[13px] leading-relaxed text-[var(--rh-text-muted)]">
                  {isZh
                    ? '采集主机环境 · 评估 IP 与解锁 · 检查与部署 sing-box · 本机直连测速'
                    : 'Inspect Host Environment · Assess IP & Unlock · Reconcile & Provision sing-box · Local Direct Speedtest'}
                </p>
              </div>
              <div className="flex flex-wrap items-center justify-center gap-2">
                <button
                  type="button"
                  disabled={creatingOnboarding}
                  data-testid="flow-empty-create-onboarding-btn"
                  onClick={() => void handleQuickCreateOnboarding()}
                  className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-[var(--rh-text-primary)] px-3.5 text-[13px] font-medium text-[var(--rh-bg-canvas)] hover:opacity-90 disabled:opacity-50"
                >
                  {creatingOnboarding ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <PlusIcon className="h-3.5 w-3.5" />
                  )}
                  <span>
                    {translateWithFallback(
                      locale,
                      'flow.runbook.quickStartBtn',
                      '一键创建四步上线流程',
                      'Create 4-Step Onboarding Flow',
                    )}
                  </span>
                </button>
                <button
                  type="button"
                  onClick={() => setNewModalOpen(true)}
                  className="h-8 cursor-pointer rounded-lg border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-3 text-[13px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                >
                  {translateWithFallback(locale, 'flow.runbook.newFlowTitle', '新建流程', 'New Flow')}
                </button>
              </div>
            </div>
          ) : (
            <>
              <section
                data-testid="flow-steps-list"
                aria-label={translateWithFallback(
                  locale,
                  'flow.runbook.stepsRegionAria',
                  '执行步骤',
                  'Runbook Steps',
                )}
                className="divide-y divide-[var(--rh-border-subtle)] overflow-hidden rounded-xl border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]"
              >
                {loading && steps.length === 0 ? (
                  <div className="flex items-center justify-center py-12 text-[var(--rh-text-muted)]">
                    <Loader2 className="h-4 w-4 animate-spin" />
                  </div>
                ) : (
                  activeFlow &&
                  steps.map((step) => {
                    const stepRec = getStepRunRec(step);
                    const jumpHostId =
                      stepRec?.hostId && stepRec.hostId !== '__aggregate__'
                        ? stepRec.hostId
                        : effectiveHostId;
                    const isThisRunning = running && runningStepId === step.id;
                    const isRowClockActive =
                      running &&
                      (isThisRunning ||
                        (stepRec?.status ? normalizeFlowStatus(stepRec.status) === 'running' : false));
                    const commonRowProps: Omit<FlowStepRowProps, 'stepElapsedMs'> = {
                      locale,
                      slug: activeFlow.detail.summary.slug,
                      step,
                      stepRec,
                      isPriorCheckpoint: activePriorStepSet.has(step.id),
                      isThisRunning,
                      liveLogs: runUi.logsByStep[step.id] ?? '',
                      artifacts: runUi.artifacts,
                      allFiles: activeFlow.detail.files,
                      expandedOverride:
                        step.id in expandedSteps ? expandedSteps[step.id] : undefined,
                      sheetTabOverride: stepSheetTabs[step.id],
                      copiedUri: copiedStepId === step.id,
                      inlineQrOpen: inlineQrStepId === step.id,
                      inlineQrDataUri: inlineQrStepId === step.id ? inlineQrDataUri : '',
                      running,
                      resolvingChoice:
                        resolvingChoice?.stepId === step.id ? resolvingChoice.choice : '',
                      choiceError,
                      onToggleExpand: (nextOpen) =>
                        setExpandedSteps((prev) => ({ ...prev, [step.id]: nextOpen })),
                      onChangeTab: (nextTab) =>
                        setStepSheetTabs((prev) => ({ ...prev, [step.id]: nextTab })),
                      onResolveChoice: (choice) => void handleResolveChoice(step.id, choice),
                      onCopyUri: (uri) => handleCopyStepUri(step.id, uri),
                      onToggleQr: (uri) => handleToggleStepQr(step.id, uri),
                      onRetryStep: () => void executeFlowRun({ startFromStepId: step.id }),
                      onJumpToHost:
                        onJumpToHost && jumpHostId
                          ? () => {
                              onJumpToHost(jumpHostId);
                            }
                          : undefined,
                      onOpenSubscriptions,
                      onApplyRescue: (stepTitle, diagnosis) => {
                        onAskAgent({
                          hostIds: effectiveHostId ? [effectiveHostId] : [],
                          flowSlug: activeFlow.detail.summary.slug,
                          flowName: flowDisplayTitle,
                          flowRunId: runUi.runId || undefined,
                          flowStepId: step.id,
                          stepTitle,
                          errorExcerpt:
                            diagnosis.stderrTail ||
                            stepRec?.logText ||
                            stepRec?.summary ||
                            '',
                          prompt: isZh
                            ? `流程 @flow:${activeFlow.detail.summary.slug} 在步骤「${stepTitle}」执行失败。${diagnosis.fixNote} 请帮我适配并从该步骤继续执行。`
                            : `Flow @flow:${activeFlow.detail.summary.slug} failed at step "${stepTitle}". ${diagnosis.fixNote} Please adapt this step and resume.`,
                        });
                      },
                    };
                    return isRowClockActive ? (
                      <FlowRunningStepRow
                        key={step.id}
                        {...commonRowProps}
                        stepStartedAtMs={stepStartedAtMs}
                      />
                    ) : (
                      <FlowStepRow key={step.id} {...commonRowProps} stepElapsedMs={0} />
                    );
                  })
                )}
              </section>

              <div
                data-testid="flow-footnote"
                className="mt-3 flex items-center justify-between gap-3 px-1 text-[12px] text-[var(--rh-text-muted)]"
              >
                <span>
                  {translateWithFallback(
                    locale,
                    'flow.runbook.footnote',
                    '全程复用单条 SSH 连接，本机直连测速绕过系统代理',
                    'Reuses a single SSH connection; local direct speedtest bypasses system proxy',
                  )}
                </span>
                {hasRunActivity && (
                  <button
                    type="button"
                    data-testid="flow-reset-btn"
                    onClick={resetRunState}
                    className="shrink-0 cursor-pointer rounded text-[var(--rh-text-muted)] transition-colors hover:text-[var(--rh-text-primary)]"
                  >
                    {translateWithFallback(locale, 'flow.runbook.resetBtn', '重置状态', 'Reset')}
                  </button>
                )}
              </div>
            </>
          )}
        </div>
      </main>

      <NewFlowModal
        open={newModalOpen}
        onOpenChange={setNewModalOpen}
        locale={locale}
        templates={templates}
        onCreated={(created) => {
          activeSlugRef.current = created.detail.summary.slug;
          prevLoadedSlugRef.current = created.detail.summary.slug;
          setActiveFlow(created);
          setActiveSlug(created.detail.summary.slug);
          setReconcilePolicy(extractPolicyFromBinding(created.binding));
          resetRunState();
          void FlowApi.listFlows().then(setFlows).catch(() => {});
        }}
        onAskAiCreate={(prompt) =>
          onAskAgent({ hostIds: effectiveHostId ? [effectiveHostId] : [], prompt })
        }
      />

      {activeFlow && (
        <>
          <ScheduleModal
            open={scheduleModalOpen}
            onOpenChange={setScheduleModalOpen}
            locale={locale}
            slug={activeFlow.detail.summary.slug}
            flowName={flowDisplayTitle}
            schedules={activeFlow.schedules}
            onUpdated={async () => {
              await loadFlowDetail(activeFlow.detail.summary.slug);
              const list = await FlowApi.listFlows().catch(() => null);
              if (list) setFlows(list);
              onSchedulesChangedRef.current?.();
            }}
          />
          <DeleteFlowConfirmDialog
            open={deleteConfirmOpen}
            onOpenChange={setDeleteConfirmOpen}
            locale={locale}
            flowName={flowDisplayTitle}
            busy={deletingFlow}
            onConfirm={handleDeleteActiveFlow}
          />
        </>
      )}
    </div>
  );
}

export const FlowWorkspace = memo(FlowWorkspaceImpl);
FlowWorkspace.displayName = 'FlowWorkspace';
