import {
  AlertTriangleIcon,
  BotIcon,
  CheckIcon,
  ChevronRightIcon,
  ClockIcon,
  CopyIcon,
  DownloadIcon,
  FolderOpenIcon,
  Loader2,
  PanelLeftCloseIcon,
  PanelLeftOpenIcon,
  PlayIcon,
  PlusIcon,
  QrCodeIcon,
  RotateCcwIcon,
  SearchIcon,
  ServerIcon,
  SquareIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Badge, Button, Checkbox, Input, cn } from '@/components/ui';
import {
  FlowApi,
  HostsApi,
  LogsApi,
  SettingsApi,
  getHostDisplayTags,
  type CredentialMeta,
  type FlowBinding,
  type FlowFullDTO,
  type FlowListItemDTO,
  type FlowRunStepRecord,
  type FlowStep,
  type FlowStepLogEvent,
  type FlowStepPatch,
  type FlowTemplateMeta,
  type HostRecord,
  type TrustDiffReport,
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import {
  AddStepModal,
  DeleteFlowConfirmDialog,
  DiskDirInspectorModal,
  NewOrImportFlowModal,
  ScheduleModal,
  TrustDiffModal,
} from './FlowModals';
import { FlowStepInspector, type InspectorTabId } from './FlowStepInspector';
import {
  copyTextSafe,
  extractStepUri,
  formatScheduleLabel,
  formatStepKindBadge,
  generateOfflineQrDataUri,
  isFlowStatusFailed,
  isFlowStatusPassed,
  isFlowStatusPaused,
  isHostOnlineStatus,
  isStepEnabled,
  isStepMutating,
  isZhLocale,
  localizeFlowName,
  localizeStepDisplay,
  normalizeFlowStatus,
  resolveBindingHosts,
  type FlowAskAgentPayload,
  type FlowWorkspaceSeed,
} from './flowUtils';

export interface ActiveFlowMeta {
  slug: string;
  name: string;
  dirPath: string;
}

export interface FlowWorkspaceProps {
  locale: string;
  credentials?: CredentialMeta[];
  seed?: FlowWorkspaceSeed | null;
  agentDrawerOpen?: boolean;
  onToggleAgentDrawer?: () => void;
  onCloseAgentDrawer?: () => void;
  onActiveFlowChange?: (meta: ActiveFlowMeta | null) => void;
  onClearSeed?: () => void;
  onAskAgent: (payload: FlowAskAgentPayload) => void;
  onSchedulesChanged?: () => void;
}

const FLOW_SUBSCRIBED_EVENTS = [
  'flow:updated',
  'flow:run',
  'flow:step',
  'flow:step_log',
  'flow:artifact',
  'vps:updated',
] as const;

interface LiveRunUiState {
  runId: string;
  status: string;
  summary: string;
  reusedPrior?: boolean;
  canaryPaused?: boolean;
  canaryHostId?: string;
  canaryHostName?: string;
  hostIds: string[];
  hostStatus: Record<string, string>;
  stepsByHost: Record<string, Record<string, FlowRunStepRecord>>;
  logsByStep: Record<string, string>;
  artifacts: Array<Record<string, unknown>>;
}

function emptyRunUiState(): LiveRunUiState {
  return {
    runId: '',
    status: 'idle',
    summary: '',
    hostIds: [],
    hostStatus: {},
    stepsByHost: {},
    logsByStep: {},
    artifacts: [],
  };
}

function FlowWorkspaceImpl({
  locale,
  credentials = [],
  seed = null,
  agentDrawerOpen = false,
  onToggleAgentDrawer,
  onActiveFlowChange,
  onClearSeed,
  onAskAgent,
  onSchedulesChanged,
}: FlowWorkspaceProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const isZh = isZhLocale(locale);

  // Core state
  const [flows, setFlows] = useState<FlowListItemDTO[]>([]);
  const [templates, setTemplates] = useState<FlowTemplateMeta[]>([]);
  const [hosts, setHosts] = useState<HostRecord[]>([]);
  const [activeSlug, setActiveSlug] = useState<string>('');
  const [activeFlow, setActiveFlow] = useState<FlowFullDTO | null>(null);
  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState('');
  const [noticeMsg, setNoticeMsg] = useState('');

  // Layout state
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [titleDraft, setTitleDraft] = useState('');
  const [inspectorStepId, setInspectorStepId] = useState<string | null>(null);
  const [inspectorTab, setInspectorTab] = useState<InspectorTabId>('params');

  // Inline Host Picker Popover state
  const [hostPopoverOpen, setHostPopoverOpen] = useState(false);
  const [hostPickerTab, setHostPickerTab] = useState<'static' | 'dynamic'>('static');
  const [hostSearch, setHostSearch] = useState('');
  const [hostTagFilter, setHostTagFilter] = useState('');

  // Focused Modals
  const [newModalOpen, setNewModalOpen] = useState(false);
  const [trustModalOpen, setTrustModalOpen] = useState(false);
  const [trustModalReport, setTrustModalReport] = useState<TrustDiffReport | null>(null);
  const [pendingRunOpts, setPendingRunOpts] = useState<{
    onlyStepId?: string;
    startFromStepId?: string;
  } | null>(null);
  const [trustBusy, setTrustBusy] = useState(false);
  const [trustError, setTrustError] = useState('');
  const [dirModalOpen, setDirModalOpen] = useState(false);
  const [addStepModalOpen, setAddStepModalOpen] = useState(false);
  const [scheduleModalOpen, setScheduleModalOpen] = useState(false);
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false);
  const [deletingFlow, setDeletingFlow] = useState(false);

  // Live run state & inline QR popover
  const [runUi, setRunUi] = useState<LiveRunUiState>(emptyRunUiState);
  const [selectedMatrixHostId, setSelectedMatrixHostId] = useState<string>('');
  const [running, setRunning] = useState(false);
  const [singBoxMissingPrompt, setSingBoxMissingPrompt] = useState(false);
  const [downloadingSingBox, setDownloadingSingBox] = useState(false);
  const [copiedStepId, setCopiedStepId] = useState('');
  const [inlineQrStepId, setInlineQrStepId] = useState('');
  const [inlineQrDataUri, setInlineQrDataUri] = useState('');

  // Refs for race-safe callbacks
  const activeSlugRef = useRef(activeSlug);
  activeSlugRef.current = activeSlug;
  const hostsRef = useRef(hosts);
  hostsRef.current = hosts;
  const lastSeedNonceRef = useRef<number | null>(null);
  const onActiveFlowChangeRef = useRef(onActiveFlowChange);
  onActiveFlowChangeRef.current = onActiveFlowChange;
  const onClearSeedRef = useRef(onClearSeed);
  onClearSeedRef.current = onClearSeed;
  const onSchedulesChangedRef = useRef(onSchedulesChanged);
  onSchedulesChangedRef.current = onSchedulesChanged;

  const showNotice = useCallback((msg: string) => {
    setNoticeMsg(msg);
    window.setTimeout(() => {
      setNoticeMsg((cur) => (cur === msg ? '' : cur));
    }, 3000);
  }, []);

  const loadFlowDetail = useCallback(async (slug: string) => {
    if (!slug) {
      setActiveFlow(null);
      return null;
    }
    try {
      const full = await FlowApi.getFlow(slug);
      setActiveFlow(full);
      setActiveSlug(full.detail.summary.slug);
      setTitleDraft(localizeFlowName(full.detail.summary.slug, full.detail.spec.name, locale));
      return full;
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
      return null;
    }
  }, [locale]);

  const hydrateRunFromDetail = useCallback(async (runId: string) => {
    if (!runId) return;
    try {
      const det = await FlowApi.getRunDetail(runId);
      const stepsByHost: Record<string, Record<string, FlowRunStepRecord>> = {};
      const hostStatus: Record<string, string> = {};
      for (const hid of det.run.hostIds ?? []) {
        hostStatus[hid] = normalizeFlowStatus(det.run.status);
      }
      for (const st of det.steps ?? []) {
        const hid = st.hostId || '__aggregate__';
        if (!stepsByHost[hid]) stepsByHost[hid] = {};
        stepsByHost[hid][st.stepId] = st;
        if (isFlowStatusFailed(st.status)) {
          hostStatus[hid] = 'failed';
        } else if (hostStatus[hid] !== 'failed' && isFlowStatusPassed(st.status)) {
          hostStatus[hid] = 'passed';
        }
      }
      setRunUi({
        runId: det.run.id,
        status: normalizeFlowStatus(det.run.status),
        summary: det.run.summary || det.run.errorMessage || '',
        canaryPaused: isFlowStatusPaused(det.run.status),
        hostIds: det.run.hostIds ?? [],
        hostStatus,
        stepsByHost,
        logsByStep: {},
        artifacts: [],
      });
      if (det.run.hostIds?.[0]) {
        setSelectedMatrixHostId(det.run.hostIds[0]);
      }
    } catch {
      // ignore missing run
    }
  }, []);

  const reloadAll = useCallback(async () => {
    setLoading(true);
    try {
      const [flowList, tplList, hostList] = await Promise.all([
        FlowApi.listFlows().catch(() => []),
        FlowApi.listTemplates().catch(() => []),
        HostsApi.list().catch(() => []),
      ]);
      setFlows(flowList);
      setTemplates(tplList);
      setHosts(hostList);

      const cur = activeSlugRef.current;
      const chosenSlug =
        cur && flowList.some((f) => f.slug === cur) ? cur : (flowList[0]?.slug ?? '');
      if (chosenSlug) {
        await loadFlowDetail(chosenSlug);
      } else {
        setActiveSlug('');
        setActiveFlow(null);
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [loadFlowDetail]);

  // Initial load + topic-filtered SSE subscription
  useEffect(() => {
    void reloadAll();
    let active = true;
    let hostsTimer: number | null = null;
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
                  const nextSlug = list[0]?.slug ?? '';
                  if (nextSlug) {
                    void loadFlowDetail(nextSlug);
                  } else {
                    setActiveSlug('');
                    setActiveFlow(null);
                  }
                } else {
                  void loadFlowDetail(payload.slug);
                }
              } else if (!activeSlugRef.current && list[0]?.slug) {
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
            runId?: string;
            slug?: string;
            status?: string;
            summary?: string;
            canaryHostId?: string;
            canaryHostName?: string;
          };
          if (raw.slug && activeSlugRef.current && raw.slug !== activeSlugRef.current) return;
          if (raw.event === 'flow:run_started' && raw.runId) {
            setRunning(true);
            setRunUi((prev) => ({
              ...emptyRunUiState(),
              runId: raw.runId || prev.runId,
              status: 'running',
              hostIds: prev.hostIds,
            }));
          } else if (raw.event === 'flow:canary_paused') {
            setRunUi((prev) => ({
              ...prev,
              runId: raw.runId || prev.runId,
              status: 'paused',
              canaryPaused: true,
              canaryHostId: raw.canaryHostId,
              canaryHostName: raw.canaryHostName,
            }));
          } else if (raw.event === 'flow:run_finished') {
            setRunning(false);
            setRunUi((prev) => ({
              ...prev,
              runId: raw.runId || prev.runId,
              status: normalizeFlowStatus(raw.status || 'passed'),
              summary: raw.summary || prev.summary,
              canaryPaused: false,
            }));
            if (activeSlugRef.current) {
              void loadFlowDetail(activeSlugRef.current);
            }
          }
        } else if (ev === 'flow:step' && data && typeof data === 'object') {
          const rec = data as FlowRunStepRecord;
          if (rec.slug && activeSlugRef.current && rec.slug !== activeSlugRef.current) return;
          const hid = rec.hostId || '__aggregate__';
          setRunUi((prev) => {
            const nextStepsByHost = {
              ...prev.stepsByHost,
              [hid]: {
                ...(prev.stepsByHost[hid] ?? {}),
                [rec.stepId]: rec,
              },
            };
            const nextHostStatus = { ...prev.hostStatus };
            if (isFlowStatusFailed(rec.status)) nextHostStatus[hid] = 'failed';
            else if (rec.status === 'running') nextHostStatus[hid] = 'running';
            else if (nextHostStatus[hid] !== 'failed' && isFlowStatusPassed(rec.status)) {
              nextHostStatus[hid] = 'passed';
            }
            return {
              ...prev,
              runId: rec.runId || prev.runId,
              stepsByHost: nextStepsByHost,
              hostStatus: nextHostStatus,
            };
          });
        } else if (ev === 'flow:step_log' && data && typeof data === 'object') {
          const logEv = data as FlowStepLogEvent;
          if (logEv.slug && activeSlugRef.current && logEv.slug !== activeSlugRef.current) return;
          const text = logEv.chunk || logEv.line || '';
          if (!text || !logEv.stepId) return;
          setRunUi((prev) => {
            const cur = prev.logsByStep[logEv.stepId] || '';
            const merged = (cur ? `${cur}\n${text}` : text).slice(-12_000);
            return {
              ...prev,
              logsByStep: { ...prev.logsByStep, [logEv.stepId]: merged },
            };
          });
        } else if (ev === 'flow:artifact' && data && typeof data === 'object') {
          const art = data as Record<string, unknown>;
          setRunUi((prev) => ({
            ...prev,
            artifacts: [...prev.artifacts, art],
          }));
        } else if (ev === 'vps:updated') {
          if (hostsTimer === null) {
            hostsTimer = window.setTimeout(() => {
              hostsTimer = null;
              if (!active) return;
              void HostsApi.list()
                .then((list) => {
                  if (active) setHosts(list);
                })
                .catch(() => {});
            }, 150);
          }
        }
      },
      { events: FLOW_SUBSCRIBED_EVENTS },
    );
    return () => {
      active = false;
      if (hostsTimer !== null) window.clearTimeout(hostsTimer);
      unsub();
    };
  }, [reloadAll, loadFlowDetail]);

  // Apply incoming navigation seed (e.g. from Host Overview 5-Step / Read-Only / Titlebar Dir / Agent Jump)
  useEffect(() => {
    if (!seed) return;
    if (lastSeedNonceRef.current === seed.nonce) return;
    lastSeedNonceRef.current = seed.nonce;

    void (async () => {
      try {
        let targetSlug = seed.slug || '';

        if (seed.templateId && !targetSlug) {
          const curList = await FlowApi.listFlows().catch(() => []);
          const existing = curList.find((f) => f.slug === seed.templateId);
          if (existing) {
            targetSlug = existing.slug;
          } else {
            const created = await FlowApi.createFlow({
              templateId: seed.templateId,
              slug: seed.templateId,
            });
            targetSlug = created.detail.summary.slug;
            const refreshed = await FlowApi.listFlows().catch(() => []);
            setFlows(refreshed);
          }
        }

        if (seed.hostIds && seed.hostIds.length > 0 && targetSlug) {
          await FlowApi.updateBinding({
            slug: targetSlug,
            mode: 'static',
            hostIds: seed.hostIds,
            canaryFirst: seed.hostIds.length > 1,
          }).catch(() => {});
        } else if (seed.hostIds && seed.hostIds.length > 0 && !targetSlug) {
          const curList = await FlowApi.listFlows().catch(() => []);
          const firstSlug = activeSlugRef.current || curList[0]?.slug || '';
          if (firstSlug) {
            targetSlug = firstSlug;
            await FlowApi.updateBinding({
              slug: firstSlug,
              mode: 'static',
              hostIds: seed.hostIds,
              canaryFirst: seed.hostIds.length > 1,
            }).catch(() => {});
          }
        }

        if (targetSlug) {
          await loadFlowDetail(targetSlug);
        }
        if (seed.runId) {
          await hydrateRunFromDetail(seed.runId);
        }
        if (seed.stepId) {
          setInspectorStepId(seed.stepId);
          setInspectorTab('params');
        }
        if (seed.openDirModal) {
          setDirModalOpen(true);
        }
      } finally {
        onClearSeedRef.current?.();
      }
    })();
  }, [seed, loadFlowDetail, hydrateRunFromDetail]);

  // Report active flow meta to App.tsx (drives Titlebar DataDir pill + AgentDrawer @flow:<slug>)
  useEffect(() => {
    if (activeFlow) {
      onActiveFlowChangeRef.current?.({
        slug: activeFlow.detail.summary.slug,
        name: localizeFlowName(
          activeFlow.detail.summary.slug,
          activeFlow.detail.spec.name,
          locale,
        ),
        dirPath: activeFlow.detail.summary.dirPath,
      });
    } else {
      onActiveFlowChangeRef.current?.(null);
    }
  }, [activeFlow, locale]);

  useEffect(() => () => onActiveFlowChangeRef.current?.(null), []);

  // Derived flow & binding state
  const currentBinding: FlowBinding = useMemo(() => {
    const slug = activeFlow?.detail.summary.slug ?? '';
    if (activeFlow?.binding) return activeFlow.binding;
    return {
      slug,
      mode: 'static',
      hostIds: hosts[0]?.id ? [hosts[0].id] : [],
      canaryFirst: false,
    };
  }, [activeFlow, hosts]);

  const resolvedHosts = useMemo(
    () => resolveBindingHosts(hosts, currentBinding),
    [hosts, currentBinding],
  );

  const steps = useMemo(() => activeFlow?.detail.spec.steps ?? [], [activeFlow]);
  const hasWriteSteps = useMemo(() => steps.some(isStepMutating), [steps]);
  const isReadOnlyFlow = Boolean(activeFlow?.detail.summary.readOnly);
  const isCodeTrusted = Boolean(activeFlow?.trustDiff.trusted) || isReadOnlyFlow;
  const isImported = activeFlow?.detail.summary.origin === 'imported';
  const showFirstHostAccept = resolvedHosts.length > 1 && hasWriteSteps;

  // All available host tags for quick chips inside inline Host Picker Popover
  const allHostTags = useMemo(() => {
    const counts = new Map<string, number>();
    for (const h of hosts) {
      const tags = getHostDisplayTags(h.tagsJson, h.autoTagsJson, locale);
      const seen = new Set<string>();
      for (const tg of tags) {
        const lbl = tg.label.trim();
        if (!lbl || seen.has(lbl.toLowerCase())) continue;
        seen.add(lbl.toLowerCase());
        counts.set(lbl, (counts.get(lbl) ?? 0) + 1);
      }
      if (h.region?.trim() && !seen.has(h.region.trim().toLowerCase())) {
        counts.set(h.region.trim(), (counts.get(h.region.trim()) ?? 0) + 1);
      }
    }
    return Array.from(counts.entries())
      .sort((a, b) => b[1] - a[1])
      .map(([tag]) => tag)
      .slice(0, 10);
  }, [hosts, locale]);

  const filteredPopoverHosts = useMemo(() => {
    const q = hostSearch.trim().toLowerCase();
    const tagQ = hostTagFilter.trim().toLowerCase();
    return hosts.filter((h) => {
      if (tagQ) {
        const displayTags = getHostDisplayTags(h.tagsJson, h.autoTagsJson, locale).map((x) =>
          x.label.trim().toLowerCase(),
        );
        const matchTag =
          displayTags.includes(tagQ) || (h.region || '').trim().toLowerCase() === tagQ;
        if (!matchTag) return false;
      }
      if (!q) return true;
      return `${h.name} ${h.host} ${h.region} ${h.tagsJson}`.toLowerCase().includes(q);
    });
  }, [hosts, hostSearch, hostTagFilter, locale]);

  // Save binding immediately in local SQLite (NEVER touches flow.yaml or codeDigest!)
  const persistBinding = useCallback(
    async (nextBinding: FlowBinding) => {
      if (!activeFlow) return;
      const saved = await FlowApi.updateBinding(nextBinding);
      setActiveFlow((prev) => (prev ? { ...prev, binding: saved } : prev));
      setFlows((prev) =>
        prev.map((f) => (f.slug === saved.slug ? { ...f, binding: saved } : f)),
      );
    },
    [activeFlow],
  );

  // Flow metadata patch helper (instant auto-persist to flow.yaml — zero Save ceremony!)
  const patchFlowMeta = useCallback(
    async (patch: Parameters<typeof FlowApi.updateFlowMeta>[0]['patch']) => {
      if (!activeFlow) return;
      try {
        const updated = await FlowApi.updateFlowMeta({
          slug: activeFlow.detail.summary.slug,
          patch,
          recordUndo: false,
        });
        setActiveFlow(updated);
        const list = await FlowApi.listFlows().catch(() => null);
        if (list) setFlows(list);
      } catch (err) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
    },
    [activeFlow],
  );

  const handleCommitFlowTitle = async () => {
    if (!activeFlow) return;
    const trimmed = titleDraft.trim();
    if (!trimmed || trimmed === activeFlow.detail.spec.name.trim()) return;
    await patchFlowMeta({ name: trimmed });
  };

  const handleToggleStepEnabled = async (step: FlowStep, checked: boolean) => {
    await patchFlowMeta({
      stepPatches: [{ id: step.id, enabled: checked }],
    });
  };

  const handlePatchStep = async (patch: FlowStepPatch) => {
    await patchFlowMeta({ stepPatches: [patch] });
  };

  const handleMoveStep = async (stepId: string, dir: 'up' | 'down') => {
    const ids = steps.map((s) => s.id);
    const idx = ids.indexOf(stepId);
    if (idx < 0) return;
    const swapIdx = dir === 'up' ? idx - 1 : idx + 1;
    if (swapIdx < 0 || swapIdx >= ids.length) return;
    [ids[idx], ids[swapIdx]] = [ids[swapIdx], ids[idx]];
    await patchFlowMeta({ reorderIds: ids });
  };

  const handleDeleteStep = async (stepId: string) => {
    await patchFlowMeta({ removeSteps: [stepId] });
    if (inspectorStepId === stepId) {
      setInspectorStepId(null);
    }
  };

  const handleAddStep = async (
    step: FlowStep,
    starterScript?: { relPath: string; content: string },
  ) => {
    if (!activeFlow) return;
    const slug = activeFlow.detail.summary.slug;
    if (starterScript) {
      await FlowApi.writeFlowFile({
        slug,
        relPath: starterScript.relPath,
        content: starterScript.content,
        recordUndo: false,
      });
    }
    await patchFlowMeta({ addSteps: [step] });
    setInspectorStepId(step.id);
    setInspectorTab(starterScript ? 'files' : 'params');
  };

  const handleUndoAiChange = async () => {
    if (!activeFlow) return;
    try {
      const restored = await FlowApi.undoLastAIChange(activeFlow.detail.summary.slug);
      setActiveFlow(restored);
      const list = await FlowApi.listFlows().catch(() => null);
      if (list) setFlows(list);
      showNotice(isZh ? '已撤销上次 AI 修改' : 'Reverted last AI edit');
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const handleExportZip = async () => {
    if (!activeFlow) return;
    try {
      const res = await FlowApi.exportFlowZip(activeFlow.detail.summary.slug);
      const binStr = atob(res.zipBase64);
      const bytes = new Uint8Array(binStr.length);
      for (let i = 0; i < binStr.length; i += 1) {
        bytes[i] = binStr.charCodeAt(i);
      }
      const blob = new Blob([bytes], { type: 'application/zip' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = res.filename || `${activeFlow.detail.summary.slug}.rhflow.zip`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      showNotice(isZh ? `已导出 ${a.download}` : `Exported ${a.download}`);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const handleDeleteActiveFlow = async () => {
    if (!activeFlow || deletingFlow) return;
    setDeletingFlow(true);
    try {
      const slug = activeFlow.detail.summary.slug;
      await FlowApi.deleteFlow(slug);
      setDeleteConfirmOpen(false);
      setInspectorStepId(null);
      setRunUi(emptyRunUiState());
      const list = await FlowApi.listFlows().catch(() => []);
      setFlows(list);
      if (list[0]?.slug) {
        await loadFlowDetail(list[0].slug);
      } else {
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

  const openTrustDiffModal = async (
    runOpts: { onlyStepId?: string; startFromStepId?: string } | null,
  ) => {
    if (!activeFlow) return;
    setTrustError('');
    setPendingRunOpts(runOpts);
    try {
      const diff = await FlowApi.getTrustDiff(activeFlow.detail.summary.slug);
      setTrustModalReport(diff);
      setTrustModalOpen(true);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const executeFlowRun = async (opts?: {
    onlyStepId?: string;
    startFromStepId?: string;
    trustCodeDigest?: string;
  }) => {
    if (!activeFlow || running) return;
    const targetIds = resolvedHosts.map((h) => h.id);
    if (targetIds.length === 0) {
      setErrorMsg(t('flow.hosts.noneSelected'));
      return;
    }
    setErrorMsg('');
    setSingBoxMissingPrompt(false);
    setRunning(true);
    setSelectedMatrixHostId(targetIds[0]);
    setRunUi((prev) => ({
      ...emptyRunUiState(),
      status: 'running',
      hostIds: targetIds,
      hostStatus: Object.fromEntries(targetIds.map((id) => [id, 'pending'])),
      stepsByHost: opts?.startFromStepId ? prev.stepsByHost : {},
    }));

    try {
      const resp = await FlowApi.runFlow({
        slug: activeFlow.detail.summary.slug,
        hostIdsOverride: targetIds,
        params: currentBinding.params ?? undefined,
        canaryFirst: showFirstHostAccept && Boolean(currentBinding.canaryFirst),
        onlyStepId: opts?.onlyStepId,
        startFromStepId: opts?.startFromStepId,
        trustCodeDigest: opts?.trustCodeDigest,
        triggerSource: opts?.onlyStepId ? 'step_test' : 'manual',
      });

      if (resp.needsTrust && resp.trustDiff) {
        setRunning(false);
        setRunUi(emptyRunUiState());
        setTrustModalReport(resp.trustDiff);
        setPendingRunOpts(
          opts?.onlyStepId || opts?.startFromStepId
            ? { onlyStepId: opts.onlyStepId, startFromStepId: opts.startFromStepId }
            : null,
        );
        setTrustModalOpen(true);
        return;
      }

      if (resp.singBoxMissing) {
        setSingBoxMissingPrompt(true);
      }

      if (resp.result) {
        const r = resp.result;
        const stepsByHost: Record<string, Record<string, FlowRunStepRecord>> = {};
        const hostStatus: Record<string, string> = {};
        for (const [hid, hr] of Object.entries(r.hosts ?? {})) {
          hostStatus[hid] = normalizeFlowStatus(hr.status);
          stepsByHost[hid] = {};
          for (const st of hr.steps ?? []) {
            stepsByHost[hid][st.stepId] = st;
          }
        }
        for (const st of r.aggregate ?? []) {
          if (!stepsByHost.__aggregate__) stepsByHost.__aggregate__ = {};
          stepsByHost.__aggregate__[st.stepId] = st;
        }
        setRunUi((prev) => ({
          ...prev,
          runId: r.run.id,
          status: normalizeFlowStatus(r.run.status),
          summary: r.run.summary || r.run.errorMessage || '',
          reusedPrior: Boolean(r.reusedPrior),
          canaryPaused: isFlowStatusPaused(r.run.status),
          hostIds: r.run.hostIds.length > 0 ? r.run.hostIds : targetIds,
          hostStatus,
          stepsByHost,
          artifacts: r.artifacts ?? prev.artifacts,
        }));
        await loadFlowDetail(activeFlow.detail.summary.slug);
      } else if (resp.error) {
        setErrorMsg(resp.error);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      if (/sing-box/i.test(msg)) {
        setSingBoxMissingPrompt(true);
      }
      setErrorMsg(msg);
      setRunUi((prev) => ({ ...prev, status: 'failed', summary: msg }));
    } finally {
      setRunning(false);
    }
  };

  const handlePrimaryRunClick = () => {
    if (!activeFlow) return;
    if (!isCodeTrusted) {
      void openTrustDiffModal(null);
      return;
    }
    void executeFlowRun();
  };

  const handleTrustAndRun = async (digest: string) => {
    setTrustBusy(true);
    setTrustError('');
    try {
      setTrustModalOpen(false);
      await executeFlowRun({
        onlyStepId: pendingRunOpts?.onlyStepId,
        startFromStepId: pendingRunOpts?.startFromStepId,
        trustCodeDigest: digest,
      });
      setPendingRunOpts(null);
    } catch (err) {
      setTrustError(err instanceof Error ? err.message : String(err));
      setTrustModalOpen(true);
    } finally {
      setTrustBusy(false);
    }
  };

  const handleTrustOnly = async (digest: string) => {
    if (!activeFlow) return;
    setTrustBusy(true);
    setTrustError('');
    try {
      await FlowApi.trustFlow(activeFlow.detail.summary.slug, digest);
      setTrustModalOpen(false);
      await loadFlowDetail(activeFlow.detail.summary.slug);
      const list = await FlowApi.listFlows().catch(() => null);
      if (list) setFlows(list);
    } catch (err) {
      setTrustError(err instanceof Error ? err.message : String(err));
    } finally {
      setTrustBusy(false);
    }
  };

  const handleResumeRollout = async (approve: boolean) => {
    if (!runUi.runId) return;
    try {
      await FlowApi.resumeCanary(runUi.runId, approve);
      setRunUi((prev) => ({
        ...prev,
        canaryPaused: false,
        status: approve ? 'running' : 'aborted',
      }));
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const handleDownloadSingBoxInline = async () => {
    if (downloadingSingBox) return;
    setDownloadingSingBox(true);
    try {
      await SettingsApi.downloadManagedSingBox('');
      setSingBoxMissingPrompt(false);
      showNotice(isZh ? '受管 sing-box 已下载并校验就绪' : 'Managed sing-box ready');
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setDownloadingSingBox(false);
    }
  };

  const openInspector = (stepId: string, tab: InspectorTabId) => {
    setInspectorStepId(stepId);
    setInspectorTab(tab);
  };

  const handleToggleAgentBtn = () => {
    onToggleAgentDrawer?.();
  };

  const activeMatrixHostId = selectedMatrixHostId || runUi.hostIds[0] || resolvedHosts[0]?.id || '';
  const getStepRunRec = (step: FlowStep): FlowRunStepRecord | null => {
    if (step.kind === 'agent' && step.agentScope === 'aggregate') {
      return runUi.stepsByHost.__aggregate__?.[step.id] ?? null;
    }
    return (
      runUi.stepsByHost[activeMatrixHostId]?.[step.id] ??
      runUi.stepsByHost.__aggregate__?.[step.id] ??
      null
    );
  };

  const inspectorStepIndex = inspectorStepId
    ? steps.findIndex((s) => s.id === inspectorStepId)
    : -1;
  const inspectorStep = inspectorStepIndex >= 0 ? steps[inspectorStepIndex] : null;
  const scheduleLabel = formatScheduleLabel(activeFlow?.schedules ?? [], locale);

  return (
    <div
      className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-[var(--rh-bg-canvas)]"
      data-testid="flow-workspace"
    >
      {/* 44px Slim Topbar (Zero dirty/save ceremony!) */}
      <header
        data-testid="flow-topbar"
        className="rh-pane-header flex-nowrap gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-1.5"
      >
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <Button
            type="button"
            size="icon"
            variant="outline"
            aria-label={t('flow.sidebar.toggle')}
            aria-expanded={sidebarOpen}
            data-testid="flow-sidebar-toggle-btn"
            onClick={() => setSidebarOpen((v) => !v)}
            className="h-7 w-7 shrink-0"
          >
            {sidebarOpen ? (
              <PanelLeftCloseIcon className="h-3.5 w-3.5" />
            ) : (
              <PanelLeftOpenIcon className="h-3.5 w-3.5" />
            )}
          </Button>

          {activeFlow && (
            <>
              <Input
                value={titleDraft}
                onChange={(e) => setTitleDraft(e.target.value)}
                onBlur={() => void handleCommitFlowTitle()}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') e.currentTarget.blur();
                }}
                aria-label={t('flow.topbar.titlePlaceholder')}
                placeholder={t('flow.topbar.titlePlaceholder')}
                data-testid="flow-title-input"
                className="h-7 max-w-[260px] min-w-[110px] border-transparent bg-transparent px-1.5 text-[13.5px] font-semibold text-[var(--rh-text-primary)] hover:border-[var(--rh-border-subtle)] focus-visible:border-[var(--rh-primary)] focus-visible:bg-[var(--rh-bg-input)]"
              />

              <button
                type="button"
                data-testid="flow-trust-pill"
                data-trust-state={
                  isReadOnlyFlow ? 'read_only' : isCodeTrusted ? 'trusted' : 'untrusted'
                }
                onClick={() => void openTrustDiffModal(null)}
                className="hidden h-6 shrink-0 cursor-pointer items-center gap-1.5 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] px-2.5 text-[11px] font-medium transition-colors hover:border-[var(--rh-primary)] sm:inline-flex"
              >
                <span
                  className={cn(
                    'h-1.5 w-1.5 shrink-0 rounded-full',
                    isReadOnlyFlow || isCodeTrusted
                      ? 'bg-[var(--rh-success)]'
                      : 'bg-[var(--rh-warning)]',
                  )}
                  aria-hidden="true"
                />
                <span
                  className={cn(
                    'truncate',
                    isReadOnlyFlow || isCodeTrusted
                      ? 'text-[var(--rh-success)]'
                      : 'text-[var(--rh-warning)]',
                  )}
                >
                  {isReadOnlyFlow
                    ? t('flow.trust.readOnly')
                    : isCodeTrusted
                      ? t('flow.trust.trusted')
                      : t('flow.trust.needsReview')}
                </span>
              </button>
            </>
          )}
        </div>

        <div className="flex shrink-0 flex-nowrap items-center gap-1.5">
          {activeFlow && (
            <>
              <Button
                type="button"
                size="xs"
                variant="outline"
                aria-label={t('flow.modal.scheduleTitle')}
                data-testid="flow-cron-btn"
                onClick={() => setScheduleModalOpen(true)}
                className="hidden gap-1 md:inline-flex"
              >
                <ClockIcon
                  className={cn(
                    'h-3 w-3 shrink-0',
                    (activeFlow.schedules ?? []).some((s) => s.enabled)
                      ? 'text-[var(--rh-primary)]'
                      : 'text-[var(--rh-text-muted)]',
                  )}
                />
                <span className={cn(!hasCjk(scheduleLabel) && 'mono')}>{scheduleLabel}</span>
              </Button>

              <Button
                type="button"
                size="xs"
                variant="outline"
                aria-label={t('flow.topbar.exportZip')}
                data-testid="flow-export-btn"
                onClick={() => void handleExportZip()}
                className="hidden gap-1 lg:inline-flex"
              >
                <DownloadIcon className="h-3 w-3" />
                <span>{t('flow.topbar.exportZip')}</span>
              </Button>

              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('flow.topbar.dirBadgeTitle')}
                data-testid="flow-dir-btn"
                onClick={() => setDirModalOpen(true)}
                className="h-7 w-7"
              >
                <FolderOpenIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
              </Button>

              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('flow.topbar.deleteFlow')}
                data-testid="flow-delete-btn"
                onClick={() => setDeleteConfirmOpen(true)}
                className="h-7 w-7 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
              >
                <Trash2Icon className="h-3.5 w-3.5" />
              </Button>

              {running && runUi.runId ? (
                <Button
                  type="button"
                  size="xs"
                  variant="danger"
                  data-testid="flow-cancel-run-btn"
                  onClick={() => void FlowApi.cancelRun(runUi.runId).catch(() => {})}
                  className="gap-1"
                >
                  <SquareIcon className="h-3 w-3" />
                  <span>{t('flow.topbar.cancelRun')}</span>
                </Button>
              ) : (
                <Button
                  type="button"
                  size="xs"
                  variant="primary"
                  disabled={running}
                  data-testid="flow-run-btn"
                  onClick={handlePrimaryRunClick}
                  className="gap-1"
                >
                  {running ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : (
                    <PlayIcon className="h-3 w-3" />
                  )}
                  <span>
                    {running
                      ? t('flow.topbar.running')
                      : isCodeTrusted
                        ? t('flow.topbar.run')
                        : t('flow.topbar.reviewAndRun')}
                  </span>
                </Button>
              )}
            </>
          )}

          <Button
            type="button"
            size="xs"
            variant={agentDrawerOpen ? 'agent' : 'outline'}
            aria-pressed={agentDrawerOpen}
            data-testid="flow-toggle-agent-btn"
            onClick={handleToggleAgentBtn}
            className="gap-1"
          >
            <BotIcon className="h-3.5 w-3.5" />
            <span>{isZh ? 'AI 助手' : 'AI Assistant'}</span>
          </Button>
        </div>
      </header>

      {/* 3-Region Body: 208px Left Sidebar | Centered Linear Step Column | On-Demand 400px Right Inspector */}
      <div className="flex min-h-0 flex-1 overflow-hidden">
        {sidebarOpen && (
          <aside
            data-testid="flow-sidebar"
            aria-label={t('flow.sidebar.title')}
            className="flex w-[208px] shrink-0 flex-col border-r border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)]"
          >
            <div className="flex items-center justify-between px-3 pt-2.5 pb-1.5 text-[12px]">
              <span className="font-semibold text-[var(--rh-text-primary)]">
                {t('flow.sidebar.title')}
              </span>
              <span className="mono text-[11px] text-[var(--rh-text-muted)]">{flows.length}</span>
            </div>
            <div className="px-3 pb-2.5">
              <Button
                type="button"
                size="xs"
                variant="primary"
                data-testid="flow-new-import-btn"
                onClick={() => setNewModalOpen(true)}
                className="w-full justify-center gap-1"
              >
                <PlusIcon className="h-3.5 w-3.5" />
                <span>{t('flow.sidebar.newOrImport')}</span>
              </Button>
            </div>
            <div className="flex-1 space-y-1.5 overflow-y-auto px-2.5 pb-4">
              {loading && flows.length === 0 ? (
                <div className="flex items-center justify-center py-6 text-[11.5px] text-[var(--rh-text-muted)]">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                </div>
              ) : flows.length === 0 ? (
                <div className="px-2 py-6 text-center text-[11.5px] leading-relaxed text-[var(--rh-text-muted)]">
                  {t('flow.sidebar.empty')}
                </div>
              ) : (
                flows.map((item) => {
                  const selected = item.slug === activeSlug;
                  const itemHosts = resolveBindingHosts(hosts, item.binding);
                  const hostSummary =
                    item.binding?.mode === 'dynamic'
                      ? `${isZh ? '动态' : 'Dyn'} (${itemHosts.length})`
                      : itemHosts.length > 1
                        ? t('flow.hosts.selectedCount', { count: itemHosts.length })
                        : (itemHosts[0]?.name ?? t('flow.hosts.noneSelected'));
                  const ready = item.readOnly || item.trusted;
                  const hasCron = (item.schedules ?? []).some((s) => s.enabled);

                  return (
                    <button
                      key={item.slug}
                      type="button"
                      data-testid={`flow-sidebar-item-${item.slug}`}
                      onClick={() => {
                        if (running) return;
                        setInspectorStepId(null);
                        setRunUi(emptyRunUiState());
                        void loadFlowDetail(item.slug);
                      }}
                      className={cn(
                        'w-full cursor-pointer rounded-[var(--rh-radius-md)] border px-2.5 py-2 text-left transition-colors',
                        selected
                          ? 'border-[var(--rh-primary)] bg-[var(--rh-bg-surface)] shadow-[var(--rh-shadow-xs)]'
                          : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)]/70 hover:bg-[var(--rh-bg-subtle)]',
                      )}
                    >
                      <div className="flex items-center justify-between gap-1">
                        <span className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                          {localizeFlowName(item.slug, item.name, locale)}
                        </span>
                        <span
                          className={cn(
                            'h-1.5 w-1.5 shrink-0 rounded-full',
                            ready ? 'bg-[var(--rh-success)]' : 'bg-[var(--rh-warning)]',
                          )}
                          aria-hidden="true"
                        />
                      </div>
                      <div className="mt-1 flex items-center justify-between gap-1 text-[10.5px] text-[var(--rh-text-muted)]">
                        <span className="truncate">{hostSummary}</span>
                        <span className="shrink-0">
                          {hasCron
                            ? t('flow.topbar.schedule')
                            : t('flow.sidebar.stepsCount', { count: item.stepCount })}
                        </span>
                      </div>
                    </button>
                  );
                })
              )}
            </div>
          </aside>
        )}

        {/* Center Main Column */}
        <main className="min-h-0 min-w-0 flex-1 overflow-y-auto px-5 py-5 sm:px-8">
          <div className="mx-auto flex w-full max-w-[700px] flex-col gap-3.5">
            {errorMsg && (
              <Alert variant="danger" data-testid="flow-error-banner">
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

            {noticeMsg && (
              <Alert variant="success" data-testid="flow-notice-banner" className="py-2 text-[12px]">
                {noticeMsg}
              </Alert>
            )}

            {singBoxMissingPrompt && (
              <Alert variant="warning" data-testid="flow-singbox-missing-banner">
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

            {!activeFlow ? (
              <div
                data-testid="flow-empty-workspace"
                className="flex flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-6 py-14 text-center"
              >
                <FolderOpenIcon className="h-8 w-8 text-[var(--rh-primary)]" />
                <div className="text-[13px] font-medium text-[var(--rh-text-primary)]">
                  {t('flow.sidebar.empty')}
                </div>
                <Button
                  type="button"
                  size="sm"
                  variant="primary"
                  onClick={() => setNewModalOpen(true)}
                >
                  <PlusIcon className="h-3.5 w-3.5" />
                  <span>{t('flow.sidebar.newOrImport')}</span>
                </Button>
              </div>
            ) : (
              <>
                {/* Optional Code Review Banner */}
                {!isCodeTrusted && !isReadOnlyFlow && (
                  <section
                    data-testid="flow-code-review-banner"
                    className="flex flex-wrap items-center justify-between gap-2.5 rounded-xl border border-[var(--rh-warning)]/60 bg-[var(--rh-bg-surface)] px-4 py-3 text-[12px]"
                  >
                    <div className="min-w-0 flex-1 space-y-0.5">
                      <div className="font-semibold text-[var(--rh-warning)]">
                        {t('flow.trust.bannerTitle')}
                      </div>
                      <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                        {t('flow.trust.bannerDesc')}
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      {isImported && (
                        <Button
                          type="button"
                          size="xs"
                          variant="agent"
                          data-testid="flow-ask-ai-adapt-btn"
                          onClick={() => {
                            setInspectorStepId(null);
                            onAskAgent({
                              hostIds: resolvedHosts.map((h) => h.id),
                              flowSlug: activeFlow.detail.summary.slug,
                              flowName: titleDraft,
                              prompt: isZh
                                ? `请通读 @flow:${activeFlow.detail.summary.slug} 目录下的全部脚本文件，做安全审查并帮我适配当前选中主机。`
                                : `Please inspect all scripts in @flow:${activeFlow.detail.summary.slug}, audit for safety, and adapt them to my selected hosts.`,
                            });
                          }}
                        >
                          <BotIcon className="h-3 w-3" />
                          <span>{t('flow.trust.askAiAdaptBtn')}</span>
                        </Button>
                      )}
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="flow-review-diff-btn"
                        onClick={() => void openTrustDiffModal(null)}
                      >
                        {t('flow.trust.reviewBtn')}
                      </Button>
                    </div>
                  </section>
                )}

                {/* Optional Undo AI Change Bar */}
                {activeFlow.detail.summary.hasUndo && (
                  <div
                    data-testid="flow-undo-ai-bar"
                    className="flex items-center justify-between gap-2 rounded-lg border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]/30 px-3.5 py-2 text-[12px]"
                  >
                    <span className="text-[var(--rh-text-primary)]">
                      {t('flow.undo.bannerText')}
                    </span>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="flow-undo-ai-btn"
                      onClick={() => void handleUndoAiChange()}
                      className="shrink-0 gap-1"
                    >
                      <RotateCcwIcon className="h-3 w-3" />
                      <span>{t('flow.undo.btn')}</span>
                    </Button>
                  </div>
                )}

                {/* 1-Row Target Host Bar + Inline Host Picker Popover */}
                <section
                  data-testid="flow-hosts-bar"
                  className="relative rounded-xl border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]"
                >
                  <div className="flex items-center justify-between gap-3 px-4 py-2.5">
                    <div className="flex min-w-0 flex-1 items-center gap-2.5">
                      <span className="inline-flex shrink-0 items-center gap-1.5 text-[12px] font-medium text-[var(--rh-text-muted)]">
                        <ServerIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                        <span>{t('flow.hosts.label')}</span>
                      </span>

                      <div
                        data-testid="flow-hosts-summary"
                        className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden"
                      >
                        {currentBinding.mode === 'dynamic' ? (
                          <Badge
                            variant="primary"
                            data-testid="flow-hosts-dynamic-badge"
                            className="truncate"
                          >
                            {t('flow.hosts.modeDynamic')} ·{' '}
                            {(currentBinding.selector?.tags ?? []).join(' + ') ||
                              (isZh ? '全部在线' : 'All Online')}{' '}
                            · {t('flow.hosts.matchedCount', { count: resolvedHosts.length })}
                          </Badge>
                        ) : resolvedHosts.length === 0 ? (
                          <span className="truncate text-[12px] text-[var(--rh-warning)]">
                            {t('flow.hosts.noneSelected')}
                          </span>
                        ) : (
                          <>
                            {resolvedHosts.slice(0, 2).map((h) => {
                              const online = isHostOnlineStatus(h.status);
                              const safeAddr = !hasCjk(h.host) ? stripCjkInMono(h.host) : '';
                              return (
                                <span
                                  key={h.id}
                                  data-testid={`flow-host-chip-${h.id}`}
                                  className="inline-flex shrink-0 items-center gap-1.5 rounded-md border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] px-2 py-0.5 text-[12px]"
                                >
                                  <span
                                    className={cn(
                                      'h-1.5 w-1.5 shrink-0 rounded-full',
                                      online ? 'bg-[var(--rh-success)]' : 'bg-[var(--rh-danger)]',
                                    )}
                                    aria-hidden="true"
                                  />
                                  <span className="font-medium text-[var(--rh-text-primary)]">
                                    {h.name}
                                  </span>
                                  {safeAddr && (
                                    <span className="mono hidden text-[11px] text-[var(--rh-text-muted)] sm:inline">
                                      {safeAddr}
                                    </span>
                                  )}
                                </span>
                              );
                            })}
                            {resolvedHosts.length > 2 && (
                              <Badge variant="neutral" className="mono shrink-0">
                                +{resolvedHosts.length - 2}
                              </Badge>
                            )}
                          </>
                        )}
                      </div>
                    </div>

                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="flow-hosts-picker-btn"
                      onClick={() => {
                        setHostPickerTab(currentBinding.mode === 'dynamic' ? 'dynamic' : 'static');
                        setHostPopoverOpen((v) => !v);
                      }}
                      className="shrink-0 gap-1"
                    >
                      <span>{t('flow.hosts.selectPlaceholder').replace(/…$/, '')}</span>
                      <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                        ({hosts.length})
                      </span>
                    </Button>
                  </div>

                  {/* Multi-Host First-Host Acceptance Strip (Zero banned jargon!) */}
                  {showFirstHostAccept && (
                    <div
                      data-testid="flow-first-host-accept-bar"
                      className="flex flex-wrap items-center justify-between gap-2 rounded-b-xl border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)] px-4 py-2 text-[11.5px]"
                    >
                      <label className="flex cursor-pointer items-center gap-2 text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]">
                        <Checkbox
                          checked={Boolean(currentBinding.canaryFirst)}
                          data-testid="flow-first-host-accept-check"
                          onCheckedChange={(checked) =>
                            void persistBinding({
                              ...currentBinding,
                              slug: activeFlow.detail.summary.slug,
                              canaryFirst: Boolean(checked),
                            })
                          }
                        />
                        <span className="font-medium text-[var(--rh-text-primary)]">
                          {t('flow.hosts.firstHostAccept')}
                        </span>
                        <span className="text-[var(--rh-text-muted)]">
                          {t('flow.hosts.firstHostAcceptHint')}
                        </span>
                      </label>
                    </div>
                  )}

                  {/* Lightweight Inline Host Picker Popover */}
                  {hostPopoverOpen && (
                    <div
                      data-testid="flow-host-popover"
                      className="absolute right-0 top-full z-30 mt-1.5 w-full max-w-[500px] overflow-hidden rounded-xl border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] shadow-[var(--rh-shadow-lg)]"
                    >
                      <div className="flex items-center justify-between border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)] px-3 py-2 text-[11.5px]">
                        <div className="inline-flex rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] p-0.5">
                          <button
                            type="button"
                            data-testid="flow-hp-tab-static"
                            onClick={() => setHostPickerTab('static')}
                            className={cn(
                              'cursor-pointer rounded px-2.5 py-0.5 font-medium',
                              hostPickerTab === 'static'
                                ? 'bg-[var(--rh-primary)] text-white'
                                : 'text-[var(--rh-text-muted)]',
                            )}
                          >
                            {t('flow.hosts.modeStatic')}
                          </button>
                          <button
                            type="button"
                            data-testid="flow-hp-tab-dynamic"
                            onClick={() => setHostPickerTab('dynamic')}
                            className={cn(
                              'cursor-pointer rounded px-2.5 py-0.5 font-medium',
                              hostPickerTab === 'dynamic'
                                ? 'bg-[var(--rh-primary)] text-white'
                                : 'text-[var(--rh-text-muted)]',
                            )}
                          >
                            {t('flow.hosts.modeDynamic')}
                          </button>
                        </div>
                        <div className="flex items-center gap-2">
                          <span className="text-[var(--rh-text-muted)]">
                            {hostPickerTab === 'dynamic'
                              ? t('flow.hosts.matchedCount', { count: resolvedHosts.length })
                              : t('flow.hosts.selectedCount', {
                                  count:
                                    currentBinding.mode === 'static'
                                      ? currentBinding.hostIds.length
                                      : 0,
                                })}
                          </span>
                          <Button
                            type="button"
                            size="icon"
                            variant="ghost"
                            aria-label={t('core.agent.drawer.close')}
                            data-testid="flow-hp-close-btn"
                            onClick={() => setHostPopoverOpen(false)}
                            className="h-6 w-6"
                          >
                            <XIcon className="h-3.5 w-3.5" />
                          </Button>
                        </div>
                      </div>

                      <div className="max-h-[320px] space-y-2.5 overflow-y-auto p-3 text-[12px]">
                        {hostPickerTab === 'static' ? (
                          <>
                            <div className="relative flex items-center">
                              <SearchIcon className="pointer-events-none absolute left-2.5 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
                              <Input
                                value={hostSearch}
                                onChange={(e) => setHostSearch(e.target.value)}
                                placeholder={t('flow.hosts.searchPlaceholder')}
                                data-testid="flow-hp-search-input"
                                className="h-7 pl-8 text-[11.5px]"
                              />
                            </div>
                            {allHostTags.length > 0 && (
                              <div className="flex flex-wrap gap-1">
                                <button
                                  type="button"
                                  onClick={() => setHostTagFilter('')}
                                  className={cn(
                                    'cursor-pointer rounded-full border px-2 py-0.5 text-[10.5px]',
                                    !hostTagFilter
                                      ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] font-medium text-[var(--rh-brand-text)]'
                                      : 'border-[var(--rh-border-subtle)] text-[var(--rh-text-muted)]',
                                  )}
                                >
                                  {isZh ? '全部' : 'All'}
                                </button>
                                {allHostTags.map((tag) => (
                                  <button
                                    key={tag}
                                    type="button"
                                    onClick={() =>
                                      setHostTagFilter((prev) => (prev === tag ? '' : tag))
                                    }
                                    className={cn(
                                      'cursor-pointer rounded-full border px-2 py-0.5 text-[10.5px]',
                                      hostTagFilter === tag
                                        ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] font-medium text-[var(--rh-brand-text)]'
                                        : 'border-[var(--rh-border-subtle)] text-[var(--rh-text-muted)]',
                                    )}
                                  >
                                    {tag}
                                  </button>
                                ))}
                              </div>
                            )}
                            <div className="max-h-[190px] divide-y divide-[var(--rh-border-subtle)] overflow-y-auto rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)]">
                              {filteredPopoverHosts.map((h) => {
                                const selected =
                                  currentBinding.mode === 'static' &&
                                  currentBinding.hostIds.includes(h.id);
                                return (
                                  <button
                                    key={h.id}
                                    type="button"
                                    data-testid={`flow-hp-host-${h.id}`}
                                    onClick={() => {
                                      const curIds =
                                        currentBinding.mode === 'static'
                                          ? currentBinding.hostIds
                                          : [];
                                      const nextIds = selected
                                        ? curIds.filter((id) => id !== h.id)
                                        : [...curIds, h.id];
                                      void persistBinding({
                                        ...currentBinding,
                                        slug: activeFlow.detail.summary.slug,
                                        mode: 'static',
                                        hostIds: nextIds,
                                      });
                                    }}
                                    className={cn(
                                      'flex w-full cursor-pointer items-center justify-between gap-2 px-2.5 py-1.5 text-left transition-colors hover:bg-[var(--rh-bg-subtle)]',
                                      selected && 'bg-[var(--rh-primary-soft)]/35',
                                    )}
                                  >
                                    <div className="flex min-w-0 items-center gap-2">
                                      <span
                                        className={cn(
                                          'inline-flex h-4 w-4 shrink-0 items-center justify-center rounded border text-[10px]',
                                          selected
                                            ? 'border-[var(--rh-primary)] bg-[var(--rh-primary)] text-white'
                                            : 'border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]',
                                        )}
                                      >
                                        {selected ? '✓' : ''}
                                      </span>
                                      <span
                                        className={cn(
                                          'h-1.5 w-1.5 shrink-0 rounded-full',
                                          isHostOnlineStatus(h.status)
                                            ? 'bg-[var(--rh-success)]'
                                            : 'bg-[var(--rh-danger)]',
                                        )}
                                      />
                                      <span className="truncate font-medium text-[var(--rh-text-primary)]">
                                        {h.name}
                                      </span>
                                      {h.region && (
                                        <span className="truncate text-[11px] text-[var(--rh-text-muted)]">
                                          {h.region}
                                        </span>
                                      )}
                                    </div>
                                    {!hasCjk(h.host) && (
                                      <span className="mono shrink-0 text-[11px] text-[var(--rh-text-muted)]">
                                        {stripCjkInMono(h.host)}
                                      </span>
                                    )}
                                  </button>
                                );
                              })}
                            </div>
                          </>
                        ) : (
                          <div className="space-y-2.5">
                            <div className="flex flex-wrap gap-1.5">
                              <button
                                type="button"
                                data-testid="flow-hp-dyn-all"
                                onClick={() =>
                                  void persistBinding({
                                    ...currentBinding,
                                    slug: activeFlow.detail.summary.slug,
                                    mode: 'dynamic',
                                    hostIds: [],
                                    selector: { tags: [], onlineOnly: true },
                                  })
                                }
                                className={cn(
                                  'cursor-pointer rounded-[var(--rh-radius-sm)] border px-2.5 py-1 text-[11.5px] font-medium',
                                  currentBinding.mode === 'dynamic' &&
                                    (currentBinding.selector?.tags ?? []).length === 0
                                    ? 'border-[var(--rh-primary)] bg-[var(--rh-primary)] text-white'
                                    : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] text-[var(--rh-text-secondary)]',
                                )}
                              >
                                {isZh ? '全部在线主机' : 'All Online Hosts'}
                              </button>
                              {allHostTags.map((tag) => {
                                const activeTag =
                                  currentBinding.mode === 'dynamic' &&
                                  (currentBinding.selector?.tags ?? []).includes(tag);
                                return (
                                  <button
                                    key={tag}
                                    type="button"
                                    data-testid={`flow-hp-dyn-tag-${tag}`}
                                    onClick={() =>
                                      void persistBinding({
                                        ...currentBinding,
                                        slug: activeFlow.detail.summary.slug,
                                        mode: 'dynamic',
                                        hostIds: [],
                                        selector: {
                                          tags: activeTag ? [] : [tag],
                                          onlineOnly: currentBinding.selector?.onlineOnly !== false,
                                        },
                                      })
                                    }
                                    className={cn(
                                      'cursor-pointer rounded-[var(--rh-radius-sm)] border px-2.5 py-1 text-[11.5px] font-medium',
                                      activeTag
                                        ? 'border-[var(--rh-primary)] bg-[var(--rh-primary)] text-white'
                                        : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] text-[var(--rh-text-secondary)]',
                                    )}
                                  >
                                    {tag}
                                  </button>
                                );
                              })}
                            </div>
                            <label className="flex cursor-pointer items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                              <Checkbox
                                checked={currentBinding.selector?.onlineOnly !== false}
                                onCheckedChange={(checked) =>
                                  void persistBinding({
                                    ...currentBinding,
                                    slug: activeFlow.detail.summary.slug,
                                    mode: 'dynamic',
                                    hostIds: [],
                                    selector: {
                                      ...(currentBinding.selector ?? {}),
                                      onlineOnly: Boolean(checked),
                                    },
                                  })
                                }
                              />
                              <span>{t('flow.hosts.onlineOnly')}</span>
                            </label>
                          </div>
                        )}
                      </div>
                    </div>
                  )}
                </section>

                {/* Compact In-Place Run Status Panel */}
                {runUi.status !== 'idle' && (
                  <section
                    data-testid="flow-run-status-panel"
                    className="overflow-hidden rounded-xl border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[12px]"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2 bg-[var(--rh-bg-panel)] px-4 py-2">
                      <div className="flex min-w-0 items-center gap-2">
                        <span
                          className={cn(
                            'h-2 w-2 shrink-0 rounded-full',
                            isFlowStatusPassed(runUi.status)
                              ? 'bg-[var(--rh-success)]'
                              : isFlowStatusFailed(runUi.status)
                                ? 'bg-[var(--rh-danger)]'
                                : isFlowStatusPaused(runUi.status)
                                  ? 'bg-[var(--rh-warning)]'
                                  : 'bg-[var(--rh-primary)]',
                          )}
                        />
                        <span className="truncate font-medium text-[var(--rh-text-primary)]">
                          {t(`flow.run.status.${normalizeFlowStatus(runUi.status)}`)}
                          {runUi.summary ? ` · ${runUi.summary}` : ''}
                        </span>
                      </div>

                      <div className="flex shrink-0 items-center gap-1.5">
                        {runUi.canaryPaused && (
                          <>
                            <Button
                              type="button"
                              size="xs"
                              variant="primary"
                              data-testid="flow-rollout-remaining-btn"
                              onClick={() => void handleResumeRollout(true)}
                            >
                              {t('flow.hosts.rolloutRemaining', {
                                count: Math.max(1, runUi.hostIds.length - 1),
                              })}
                            </Button>
                            <Button
                              type="button"
                              size="xs"
                              variant="outline"
                              data-testid="flow-abort-rollout-btn"
                              onClick={() => void handleResumeRollout(false)}
                            >
                              {t('flow.hosts.abortRollout')}
                            </Button>
                          </>
                        )}
                        {!running && (
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            onClick={() => setRunUi(emptyRunUiState())}
                          >
                            {t('core.agent.drawer.close')}
                          </Button>
                        )}
                      </div>
                    </div>

                    {runUi.hostIds.length > 1 && (
                      <div
                        data-testid="flow-host-matrix"
                        className="flex flex-wrap items-center gap-1.5 border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] px-4 py-2"
                      >
                        {runUi.hostIds.map((hid) => {
                          const hObj = hosts.find((x) => x.id === hid);
                          const st = normalizeFlowStatus(runUi.hostStatus[hid] || 'pending');
                          const isSelectedHost = activeMatrixHostId === hid;
                          return (
                            <button
                              key={hid}
                              type="button"
                              data-testid={`flow-matrix-host-${hid}`}
                              onClick={() => setSelectedMatrixHostId(hid)}
                              className={cn(
                                'inline-flex cursor-pointer items-center gap-1 rounded-[var(--rh-radius-sm)] border px-2 py-0.5 text-[11px] font-medium',
                                isSelectedHost
                                  ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)]/50 text-[var(--rh-brand-text)]'
                                  : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-secondary)]',
                              )}
                            >
                              <span>{hObj?.name || hid}</span>
                              <span
                                className={cn(
                                  'mono',
                                  st === 'passed' && 'text-[var(--rh-success)]',
                                  st === 'failed' && 'text-[var(--rh-danger)]',
                                  st === 'running' && 'text-[var(--rh-primary)]',
                                )}
                              >
                                {st === 'passed'
                                  ? 'OK'
                                  : st === 'failed'
                                    ? 'ERR'
                                    : st === 'running'
                                      ? '...'
                                      : '--'}
                              </span>
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </section>
                )}

                {/* ONE Straight Linear Step List (Zero 4-box splitting!) */}
                <section
                  data-testid="flow-steps-list"
                  className="divide-y divide-[var(--rh-border-subtle)] overflow-hidden rounded-xl border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]"
                >
                  {steps.length === 0 ? (
                    <div className="px-4 py-10 text-center text-[12px] text-[var(--rh-text-muted)]">
                      {isZh
                        ? '暂无步骤，点击下方「添加步骤」或在右侧 AI 助手描述。'
                        : 'No steps yet. Click Add Step below or ask AI Assistant.'}
                    </div>
                  ) : (
                    steps.map((step, idx) => {
                      const enabled = isStepEnabled(step);
                      const locStep = localizeStepDisplay(step, locale);
                      const kindBadge = formatStepKindBadge(step.kind, locale);
                      const stepRec = getStepRunRec(step);
                      const stepStatus = stepRec?.status ? normalizeFlowStatus(stepRec.status) : '';
                      const selected = inspectorStepId === step.id;
                      const stepUri = extractStepUri(stepRec, runUi.artifacts);
                      const subtitle =
                        locStep.description ||
                        (step.entry ? step.entry : step.uses || step.agentRule || '');

                      return (
                        <div
                          key={step.id}
                          data-testid={`flow-step-row-${step.id}`}
                          data-step-status={stepStatus || 'idle'}
                          onClick={() => openInspector(step.id, 'params')}
                          className={cn(
                            'cursor-pointer px-4 py-3 transition-colors',
                            selected
                              ? 'bg-[var(--rh-primary-soft)]/30'
                              : 'hover:bg-[var(--rh-bg-subtle)]/70',
                            !enabled && 'opacity-55',
                          )}
                        >
                          <div className="flex items-start gap-2.5">
                            <div
                              className="mt-0.5 shrink-0"
                              onClick={(e) => e.stopPropagation()}
                            >
                              <Checkbox
                                checked={enabled}
                                aria-label={locStep.title}
                                data-testid={`flow-step-toggle-${step.id}`}
                                onCheckedChange={(checked) =>
                                  void handleToggleStepEnabled(step, Boolean(checked))
                                }
                              />
                            </div>

                            {/* Live Step Number / State Indicator */}
                            <span
                              className={cn(
                                'mono inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold',
                                !enabled
                                  ? 'border border-dashed border-[var(--rh-border-default)] text-[var(--rh-text-muted)]'
                                  : stepStatus === 'running'
                                    ? 'border border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-primary)]'
                                    : stepStatus === 'passed' || stepStatus === 'done'
                                      ? 'bg-[var(--rh-success)] text-white'
                                      : stepStatus === 'failed'
                                        ? 'bg-[var(--rh-danger)] text-white'
                                        : 'border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] text-[var(--rh-text-muted)]',
                              )}
                            >
                              {!enabled ? (
                                '-'
                              ) : stepStatus === 'running' ? (
                                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                              ) : stepStatus === 'passed' || stepStatus === 'done' ? (
                                <CheckIcon className="h-3.5 w-3.5" />
                              ) : stepStatus === 'failed' ? (
                                <XIcon className="h-3.5 w-3.5" />
                              ) : (
                                idx + 1
                              )}
                            </span>

                            <div className="min-w-0 flex-1">
                              <div className="flex items-center justify-between gap-2">
                                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                                  <Badge
                                    variant={kindBadge.variant}
                                    data-testid={`flow-step-kind-${step.id}`}
                                    className="shrink-0 px-1.5 py-0 text-[10px]"
                                  >
                                    {kindBadge.label}
                                  </Badge>
                                  <span className="truncate text-[13px] font-medium text-[var(--rh-text-primary)]">
                                    {locStep.title}
                                  </span>
                                </div>
                                <div className="flex shrink-0 items-center gap-1.5 text-[11px]">
                                  {!enabled && (
                                    <span className="text-[var(--rh-text-muted)]">
                                      {t('flow.step.disabled')}
                                    </span>
                                  )}
                                  <ChevronRightIcon
                                    className="h-4 w-4 text-[var(--rh-text-muted)]"
                                    aria-hidden="true"
                                  />
                                </div>
                              </div>

                              {subtitle && (
                                <div
                                  className={cn(
                                    'mt-0.5 truncate text-[11.5px] text-[var(--rh-text-muted)]',
                                    !hasCjk(subtitle) && step.entry === subtitle && 'mono',
                                  )}
                                >
                                  {subtitle}
                                </div>
                              )}

                              {/* In-Place Passed Result + Inline URI/QR + Logs Link */}
                              {(stepStatus === 'passed' || stepStatus === 'done') && stepRec && (
                                <div
                                  data-testid={`flow-step-result-${step.id}`}
                                  onClick={(e) => e.stopPropagation()}
                                  className="mt-2 space-y-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] px-3 py-2 text-[11.5px]"
                                >
                                  <div className="flex flex-wrap items-center justify-between gap-2">
                                    <span className="min-w-0 flex-1 font-medium text-[var(--rh-text-primary)]">
                                      {stepRec.summary || t('flow.run.status.passed')}
                                    </span>
                                    <div className="flex shrink-0 items-center gap-1.5">
                                      {stepUri && (
                                        <>
                                          <Button
                                            type="button"
                                            size="xs"
                                            variant="outline"
                                            data-testid={`flow-step-copy-uri-${step.id}`}
                                            onClick={() => {
                                              void copyTextSafe(stepUri);
                                              setCopiedStepId(step.id);
                                              window.setTimeout(() => setCopiedStepId(''), 1500);
                                            }}
                                            className="h-6 px-2 text-[10.5px]"
                                          >
                                            <CopyIcon className="h-3 w-3" />
                                            <span>
                                              {copiedStepId === step.id
                                                ? t('flow.step.copied')
                                                : t('flow.step.copyUri')}
                                            </span>
                                          </Button>
                                          <Button
                                            type="button"
                                            size="xs"
                                            variant="outline"
                                            data-testid={`flow-step-qr-${step.id}`}
                                            onClick={() => {
                                              if (inlineQrStepId === step.id) {
                                                setInlineQrStepId('');
                                                setInlineQrDataUri('');
                                              } else {
                                                setInlineQrStepId(step.id);
                                                void generateOfflineQrDataUri(stepUri).then(
                                                  setInlineQrDataUri,
                                                );
                                              }
                                            }}
                                            className="h-6 px-2 text-[10.5px]"
                                          >
                                            <QrCodeIcon className="h-3 w-3" />
                                            <span>{t('flow.step.showQr')}</span>
                                          </Button>
                                        </>
                                      )}
                                      {stepRec.durationMs > 0 && (
                                        <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                                          {stepRec.durationMs}ms
                                        </span>
                                      )}
                                      <button
                                        type="button"
                                        data-testid={`flow-step-logs-link-${step.id}`}
                                        onClick={() => openInspector(step.id, 'output')}
                                        className="cursor-pointer font-medium text-[var(--rh-primary)] hover:underline"
                                      >
                                        {t('flow.step.viewLogs')}
                                      </button>
                                    </div>
                                  </div>
                                  {inlineQrStepId === step.id && inlineQrDataUri && (
                                    <div className="flex justify-center pt-1">
                                      <img
                                        src={inlineQrDataUri}
                                        alt={t('flow.step.showQr')}
                                        data-testid={`flow-step-qr-img-${step.id}`}
                                        className="h-[152px] w-[152px] rounded border border-[var(--rh-border-subtle)] bg-white p-1"
                                      />
                                    </div>
                                  )}
                                </div>
                              )}

                              {/* In-Place Failure Recovery Bar */}
                              {stepStatus === 'failed' && stepRec && (
                                <div
                                  data-testid={`flow-step-failure-bar-${step.id}`}
                                  onClick={(e) => e.stopPropagation()}
                                  className="mt-2 space-y-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-danger)]/50 bg-[var(--rh-danger-soft)]/30 px-3 py-2.5 text-[11.5px]"
                                >
                                  <div className="font-medium text-[var(--rh-danger)]">
                                    {stepRec.summary || t('flow.run.status.failed')}
                                  </div>
                                  <div className="flex flex-wrap gap-1.5">
                                    <Button
                                      type="button"
                                      size="xs"
                                      variant="primary"
                                      data-testid={`flow-fail-retry-${step.id}`}
                                      onClick={() => void executeFlowRun({ startFromStepId: step.id })}
                                    >
                                      {t('flow.step.retryBtn')}
                                    </Button>
                                    {idx < steps.length - 1 && (
                                      <Button
                                        type="button"
                                        size="xs"
                                        variant="outline"
                                        data-testid={`flow-fail-skip-${step.id}`}
                                        onClick={() =>
                                          void executeFlowRun({
                                            startFromStepId: steps[idx + 1].id,
                                          })
                                        }
                                      >
                                        {t('flow.step.skipContinueBtn')}
                                      </Button>
                                    )}
                                    <Button
                                      type="button"
                                      size="xs"
                                      variant="outline"
                                      data-testid={`flow-fail-script-${step.id}`}
                                      onClick={() => openInspector(step.id, 'files')}
                                    >
                                      {t('flow.step.viewScriptBtn')}
                                    </Button>
                                    <Button
                                      type="button"
                                      size="xs"
                                      variant="agent"
                                      data-testid={`flow-fail-rescue-${step.id}`}
                                      onClick={() => {
                                        setInspectorStepId(null);
                                        onAskAgent({
                                          hostIds: activeMatrixHostId
                                            ? [activeMatrixHostId]
                                            : resolvedHosts.map((h) => h.id),
                                          flowSlug: activeFlow.detail.summary.slug,
                                          flowName: titleDraft,
                                          flowRunId: runUi.runId || undefined,
                                          flowStepId: step.id,
                                          stepTitle: locStep.title,
                                          errorExcerpt: stepRec.logText || stepRec.summary || '',
                                          prompt: isZh
                                            ? `流程 @flow:${activeFlow.detail.summary.slug} 在步骤「${locStep.title}」执行失败，请诊断日志并帮我通过 flow_upsert 修复。`
                                            : `Flow @flow:${activeFlow.detail.summary.slug} failed at step "${locStep.title}". Please diagnose the logs and fix it via flow_upsert.`,
                                        });
                                      }}
                                    >
                                      <BotIcon className="h-3 w-3" />
                                      <span>{t('flow.step.askAiRescueBtn')}</span>
                                    </Button>
                                  </div>
                                </div>
                              )}
                            </div>
                          </div>
                        </div>
                      );
                    })
                  )}
                </section>

                {/* Single Clean Bottom Add Step CTA */}
                <div className="flex justify-center pt-1 pb-8">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    data-testid="flow-add-step-btn"
                    onClick={() => setAddStepModalOpen(true)}
                    className="gap-1.5 border-dashed px-4 text-[12px] text-[var(--rh-text-secondary)] hover:border-[var(--rh-primary)] hover:text-[var(--rh-primary)]"
                  >
                    <PlusIcon className="h-3.5 w-3.5" />
                    <span>{t('flow.step.addBtn')}</span>
                  </Button>
                </div>
              </>
            )}
          </div>
        </main>
      </div>

      {/* Centered Step Detail Modal (never squeezes step list or conflicts with AI Drawer) */}
      {activeFlow && inspectorStep && (
        <FlowStepInspector
          locale={locale}
          slug={activeFlow.detail.summary.slug}
          dirPath={activeFlow.detail.summary.dirPath}
          step={inspectorStep}
          stepIndex={inspectorStepIndex}
          totalSteps={steps.length}
          flowParams={activeFlow.detail.spec.params ?? []}
          bindingParams={currentBinding.params ?? {}}
          allFiles={activeFlow.detail.files}
          credentials={credentials}
          resolvedHosts={resolvedHosts}
          activeTab={inspectorTab}
          stepRunRecord={getStepRunRec(inspectorStep)}
          liveLogs={runUi.logsByStep[inspectorStep.id] ?? ''}
          artifacts={runUi.artifacts}
          reusedPrior={runUi.reusedPrior}
          running={running}
          onChangeTab={setInspectorTab}
          onClose={() => setInspectorStepId(null)}
          onPatchStep={handlePatchStep}
          onUpdateBindingParams={async (nextParams) => {
            await persistBinding({
              ...currentBinding,
              slug: activeFlow.detail.summary.slug,
              params: nextParams,
            });
          }}
          onMoveStep={(dir) => handleMoveStep(inspectorStep.id, dir)}
          onDeleteStep={() => handleDeleteStep(inspectorStep.id)}
          onRunOnlyStep={(sid) => {
            if (!isCodeTrusted) {
              void openTrustDiffModal({ onlyStepId: sid });
            } else {
              void executeFlowRun({ onlyStepId: sid });
            }
          }}
          onFileSaved={async () => {
            await loadFlowDetail(activeFlow.detail.summary.slug);
            const list = await FlowApi.listFlows().catch(() => null);
            if (list) setFlows(list);
          }}
        />
      )}

      {/* Focused Modals */}
      <NewOrImportFlowModal
        open={newModalOpen}
        onOpenChange={setNewModalOpen}
        locale={locale}
        templates={templates}
        onCreated={(created) => {
          setActiveFlow(created);
          setActiveSlug(created.detail.summary.slug);
          setTitleDraft(
            localizeFlowName(created.detail.summary.slug, created.detail.spec.name, locale),
          );
          setRunUi(emptyRunUiState());
          void FlowApi.listFlows().then(setFlows).catch(() => {});
        }}
        onAskAiCreate={(prompt) => {
          setInspectorStepId(null);
          onAskAgent({
            hostIds: resolvedHosts.map((h) => h.id),
            prompt,
          });
        }}
      />

      <TrustDiffModal
        open={trustModalOpen}
        onOpenChange={setTrustModalOpen}
        locale={locale}
        report={trustModalReport}
        busy={trustBusy}
        errorMsg={trustError}
        onTrustAndRun={(digest) => void handleTrustAndRun(digest)}
        onTrustOnly={(digest) => void handleTrustOnly(digest)}
      />

      {activeFlow && (
        <>
          <DiskDirInspectorModal
            open={dirModalOpen}
            onOpenChange={setDirModalOpen}
            locale={locale}
            slug={activeFlow.detail.summary.slug}
            dirPath={activeFlow.detail.summary.dirPath}
            rawYaml={activeFlow.detail.rawYaml}
            files={activeFlow.detail.files}
          />

          <AddStepModal
            open={addStepModalOpen}
            onOpenChange={setAddStepModalOpen}
            locale={locale}
            existingStepIds={steps.map((s) => s.id)}
            onAddStep={handleAddStep}
          />

          <ScheduleModal
            open={scheduleModalOpen}
            onOpenChange={setScheduleModalOpen}
            locale={locale}
            slug={activeFlow.detail.summary.slug}
            flowName={titleDraft}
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
            flowName={titleDraft}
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
