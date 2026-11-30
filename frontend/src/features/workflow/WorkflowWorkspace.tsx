import {
  BotIcon,
  CheckIcon,
  Loader2,
  PackageCheckIcon,
  PlayIcon,
  SaveIcon,
  TerminalIcon,
  Undo2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Badge, Button } from '@/components/ui';
import {
  ConnectorsApi,
  HostsApi,
  LogsApi,
  SettingsApi,
  WorkflowApi,
  type HostRecord,
} from '@/lib/bridge';
import type { ConnectorConfig } from '@/lib/settings-schema';
import { stripCjkInMono, translate } from '@/lib/i18n';
import { validateWorkflowClient } from '@/lib/workflow-standalone';
import {
  CUSTOM_NODE_TYPE,
  createDefaultNodeConfig,
  defaultTargetForNodeType,
  normalizeWorkflowDefinition,
  type BlockMeta,
  type CustomNodeDef,
  type OfficialTemplateMeta,
  type ResolveApprovalRequest,
  type RunDetail,
  type StepLogStreamChunk,
  type ValidationIssue,
  type WorkflowAgentHandoffPayload,
  type WorkflowArtifact,
  type WorkflowDefinition,
  type WorkflowInputField,
  type WorkflowNode,
  type WorkflowSeed,
} from '@/lib/workflow-types';
import { BlockPaletteDrawer } from './BlockPaletteDrawer';
import { CustomNodeEditorModal } from './CustomNodeEditorModal';
import { NodeInspector } from './NodeInspector';
import { useWorkflowStore } from './useWorkflowStore';
import { WorkflowArtifactsPanel } from './WorkflowArtifactsPanel';
import { WorkflowCanvas } from './WorkflowCanvas';
import { WorkflowHub } from './WorkflowHub';
import { WorkflowLaunchModal } from './WorkflowLaunchModal';
import {
  formatWorkflowText,
  isZhLocale,
  localizeClonedWorkflow,
  localizeWorkflowName,
  sanitizeInternalIdentifiers,
} from './workflowLocalization';

export interface WorkflowAskAgentPayload {
  hostIds: string[];
  prompt: string;
  workflowId?: string;
  workflowName?: string;
  runId?: string;
  nodeId?: string;
  nodeLabel?: string;
  errorExcerpt?: string;
  startNewChat?: boolean;
}

export interface WorkflowPrefilledLaunch {
  nonce: number;
  templateId: string;
  targetHostId: string;
  hostName?: string;
}

export interface WorkflowWorkspaceProps {
  locale: string;
  seed: WorkflowSeed | null;
  prefilledLaunch?: WorkflowPrefilledLaunch | null;
  draftPreviewEvent?: { nonce: number; payload: Record<string, unknown> } | null;
  onClearSeed: () => void;
  onClearPrefilledLaunch?: () => void;
  onClearDraftPreview?: () => void;
  onAskAgent: (payload: WorkflowAskAgentPayload) => void;
  onCronSessionsChanged?: () => void;
}

type RawRunEventPayload = Partial<RunDetail> & { runId?: string };

function extractRunId(raw: RawRunEventPayload | null | undefined): string {
  if (!raw || typeof raw !== 'object') return '';
  if (typeof raw.id === 'string' && raw.id.trim()) return raw.id.trim();
  if (typeof raw.runId === 'string' && raw.runId.trim()) return raw.runId.trim();
  return '';
}

function isFullRunPayload(raw: RawRunEventPayload): boolean {
  return Boolean(
    raw.definitionSnapshot ||
      Array.isArray(raw.steps) ||
      Array.isArray(raw.hostIds) ||
      (raw.hostStates && typeof raw.hostStates === 'object'),
  );
}

function normalizeRun(run: RawRunEventPayload): RunDetail {
  const id = extractRunId(run);
  return {
    ...(run as RunDetail),
    id,
    workflowId: typeof run.workflowId === 'string' ? run.workflowId : '',
    workflowName: typeof run.workflowName === 'string' ? run.workflowName : '',
    triggerSource: typeof run.triggerSource === 'string' ? run.triggerSource : 'manual',
    mode: typeof run.mode === 'string' ? run.mode : 'serial',
    failPolicy: typeof run.failPolicy === 'string' ? run.failPolicy : 'stop_on_error',
    status: typeof run.status === 'string' && run.status ? run.status : 'running',
    summary: typeof run.summary === 'string' ? run.summary : '',
    zeroTokens: Boolean(run.zeroTokens),
    startedAt: typeof run.startedAt === 'string' ? run.startedAt : '',
    finishedAt: typeof run.finishedAt === 'string' ? run.finishedAt : '',
    steps: Array.isArray(run.steps) ? run.steps : [],
    hostIds: Array.isArray(run.hostIds) ? run.hostIds : [],
    hostStates: run.hostStates ?? {},
    nodeStates: run.nodeStates ?? {},
    artifacts: Array.isArray(run.artifacts) ? run.artifacts : [],
    definitionSnapshot: run.definitionSnapshot
      ? normalizeWorkflowDefinition(run.definitionSnapshot)
      : (undefined as unknown as WorkflowDefinition),
  };
}

function mergePartialRunStatus(cur: RunDetail, partial: RawRunEventPayload): RunDetail {
  return {
    ...cur,
    status: typeof partial.status === 'string' && partial.status ? partial.status : cur.status,
    summary: typeof partial.summary === 'string' && partial.summary ? partial.summary : cur.summary,
    finishedAt:
      typeof partial.finishedAt === 'string' && partial.finishedAt
        ? partial.finishedAt
        : cur.finishedAt,
  };
}

function workflowSignature(wf: WorkflowDefinition | null): string {
  if (!wf) return '';
  return JSON.stringify({
    name: wf.name,
    description: wf.description ?? '',
    defaultMode: wf.defaultMode,
    defaultFailPolicy: wf.defaultFailPolicy,
    cronExpr: wf.cronExpr ?? '',
    cronEnabled: Boolean(wf.cronEnabled),
    inputsSchema: wf.inputsSchema ?? [],
    nodes: wf.nodes,
    edges: wf.edges,
  });
}

function makeEdgeId(): string {
  return `e_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
}

export function WorkflowWorkspace({
  locale,
  seed,
  prefilledLaunch,
  draftPreviewEvent,
  onClearSeed,
  onClearPrefilledLaunch,
  onClearDraftPreview,
  onAskAgent,
  onCronSessionsChanged,
}: WorkflowWorkspaceProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) =>
    vars ? formatWorkflowText(translate(locale, k, vars), vars) : translate(locale, k);
  const isZh = isZhLocale(locale);

  const [subView, setSubView] = useState<'hub' | 'canvas' | 'replay'>('hub');
  const [replayRightTab, setReplayRightTab] = useState<'artifacts' | 'inspector'>('artifacts');
  const [blocks, setBlocks] = useState<BlockMeta[]>([]);
  const [customNodes, setCustomNodes] = useState<CustomNodeDef[]>([]);
  const [templates, setTemplates] = useState<OfficialTemplateMeta[]>([]);
  const [workflows, setWorkflows] = useState<WorkflowDefinition[]>([]);
  const [hosts, setHosts] = useState<HostRecord[]>([]);
  const [connectors, setConnectors] = useState<ConnectorConfig[]>([]);
  const [providers, setProviders] = useState<{ id: string; models: string[] }[]>([]);
  const [runs, setRuns] = useState<RunDetail[]>([]);
  const [liveStepLogs, setLiveStepLogs] = useState<Record<string, StepLogStreamChunk[]>>({});

  const [customNodeModalOpen, setCustomNodeModalOpen] = useState(false);
  const [editingCustomNode, setEditingCustomNode] = useState<CustomNodeDef | null>(null);
  const [savingCustomNode, setSavingCustomNode] = useState(false);

  const [activeWorkflow, setActiveWorkflow] = useState<WorkflowDefinition | null>(null);
  const [savedBaseline, setSavedBaseline] = useState<{ id: string; sig: string } | null>(null);
  const [justSaved, setJustSaved] = useState(false);
  const [draftBackup, setDraftBackup] = useState<WorkflowDefinition | null>(null);
  const [draftBannerText, setDraftBannerText] = useState('');
  const [selectedNodeId, setSelectedNodeId] = useState('');
  const [selectedHostIds, setSelectedHostIds] = useState<string[]>([]);
  const [selectedRun, setSelectedRun] = useState<RunDetail | null>(null);
  const [batchRuns, setBatchRuns] = useState<RunDetail[]>([]);
  const [paletteOpen, setPaletteOpen] = useState(true);
  const [launchModalOpen, setLaunchModalOpen] = useState(false);
  const [launchTargetWorkflow, setLaunchTargetWorkflow] = useState<WorkflowDefinition | null>(null);
  const [launchDefaultHostIds, setLaunchDefaultHostIds] = useState<string[] | null>(null);
  const [validationIssues, setValidationIssues] = useState<ValidationIssue[]>([]);
  const [errorMsg, setErrorMsg] = useState('');

  // In-flight busy guards
  const [saving, setSaving] = useState(false);
  const [launchingRun, setLaunchingRun] = useState(false);
  const [cloningTemplateId, setCloningTemplateId] = useState<string | null>(null);
  const [busyCronWorkflowId, setBusyCronWorkflowId] = useState<string | null>(null);
  const [deletingWorkflowId, setDeletingWorkflowId] = useState<string | null>(null);
  const [resolvingApproval, setResolvingApproval] = useState(false);
  const [rerunningNodeId, setRerunningNodeId] = useState<string | null>(null);

  const savedBadgeTimerRef = useRef<number | null>(null);
  const savingLockRef = useRef(false);
  const runningLockRef = useRef(false);
  const cloningLockRef = useRef(false);
  const cronLockRef = useRef<string | null>(null);
  const deleteLockRef = useRef<string | null>(null);
  const approvalLockRef = useRef(false);
  const rerunLockRef = useRef(false);

  const blocksRef = useRef(blocks);
  blocksRef.current = blocks;
  const templatesRef = useRef(templates);
  templatesRef.current = templates;
  const selectedRunRef = useRef(selectedRun);
  selectedRunRef.current = selectedRun;
  const runsRef = useRef(runs);
  runsRef.current = runs;
  const selectedHostIdsRef = useRef(selectedHostIds);
  selectedHostIdsRef.current = selectedHostIds;
  const onClearSeedRef = useRef(onClearSeed);
  onClearSeedRef.current = onClearSeed;
  const onClearPrefilledLaunchRef = useRef(onClearPrefilledLaunch);
  onClearPrefilledLaunchRef.current = onClearPrefilledLaunch;
  const onClearDraftPreviewRef = useRef(onClearDraftPreview);
  onClearDraftPreviewRef.current = onClearDraftPreview;
  const onCronSessionsChangedRef = useRef(onCronSessionsChanged);
  onCronSessionsChangedRef.current = onCronSessionsChanged;
  const localeRef = useRef(locale);
  localeRef.current = locale;
  const lastAppliedSeedNonceRef = useRef<number | null>(null);
  const lastAppliedLaunchNonceRef = useRef<number | null>(null);
  const lastAppliedDraftNonceRef = useRef<number | null>(null);

  const clearSavedBadgeTimer = useCallback(() => {
    if (savedBadgeTimerRef.current !== null) {
      window.clearTimeout(savedBadgeTimerRef.current);
      savedBadgeTimerRef.current = null;
    }
  }, []);

  useEffect(() => clearSavedBadgeTimer, [clearSavedBadgeTimer]);

  const markCleanWorkflow = useCallback(
    (wf: WorkflowDefinition | null, showSavedToast = false) => {
      setSavedBaseline(wf ? { id: wf.id, sig: workflowSignature(wf) } : null);
      clearSavedBadgeTimer();
      if (showSavedToast) {
        setJustSaved(true);
        savedBadgeTimerRef.current = window.setTimeout(() => {
          setJustSaved(false);
          savedBadgeTimerRef.current = null;
        }, 2500);
      } else {
        setJustSaved(false);
      }
    },
    [clearSavedBadgeTimer],
  );

  const updateActiveDraft = useCallback(
    (nextWf: WorkflowDefinition) => {
      clearSavedBadgeTimer();
      setJustSaved(false);
      setActiveWorkflow(normalizeWorkflowDefinition(nextWf));
    },
    [clearSavedBadgeTimer],
  );

  const localizeAndPersistClone = useCallback(
    async (cloned: WorkflowDefinition): Promise<WorkflowDefinition> => {
      const loc = localeRef.current;
      const localized = localizeClonedWorkflow(
        normalizeWorkflowDefinition(cloned),
        loc,
        blocksRef.current,
        templatesRef.current,
      );
      if (!isZhLocale(loc) && workflowSignature(localized) !== workflowSignature(cloned)) {
        try {
          return await WorkflowApi.saveWorkflow(localized);
        } catch {
          return localized;
        }
      }
      return localized;
    },
    [],
  );

  const reloadAll = useCallback(async () => {
    try {
      const [blks, cNodes, tpls, wfs, hList, rList, connList, settings] = await Promise.all([
        WorkflowApi.listBlocks(),
        WorkflowApi.listCustomNodes().catch(() => [] as CustomNodeDef[]),
        WorkflowApi.listTemplates(),
        WorkflowApi.listWorkflows(),
        HostsApi.list(),
        WorkflowApi.listRuns('', 30),
        ConnectorsApi.list().catch(() => [] as ConnectorConfig[]),
        SettingsApi.get().catch(() => null),
      ]);
      const normalizedRuns = rList.map(normalizeRun);
      const normalizedWfs = wfs.map((w) => normalizeWorkflowDefinition(w));
      setBlocks(blks);
      setCustomNodes(cNodes);
      setTemplates(tpls);
      setWorkflows(normalizedWfs);
      setHosts(hList);
      setConnectors(connList);
      if (settings?.agent?.providers) {
        setProviders(
          Object.entries(settings.agent.providers)
            .filter(([, cfg]) => cfg && cfg.enabled !== false)
            .map(([id, cfg]) => ({ id, models: Array.isArray(cfg.models) ? cfg.models : [] })),
        );
      }
      setRuns(normalizedRuns);
      setSelectedHostIds((prev) =>
        prev.length > 0 ? prev : hList.slice(0, 1).map((h) => h.id),
      );
      if (normalizedRuns.length > 0) {
        const detail = await WorkflowApi.getRunDetail(normalizedRuns[0].id)
          .then(normalizeRun)
          .catch(() => normalizedRuns[0]);
        setSelectedRun((prev) => prev ?? detail);
      }
      setActiveWorkflow((prev) => {
        if (prev) return prev;
        const initial = normalizedWfs[0] ?? tpls[0]?.definition ?? null;
        if (initial) {
          setSavedBaseline({ id: initial.id, sig: workflowSignature(initial) });
        }
        return initial;
      });
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  }, []);

  useEffect(() => {
    void reloadAll();
    const unsub = LogsApi.subscribe((ev, data) => {
      if ((ev === 'workflow:run_updated' || ev === 'workflow:run') && data && typeof data === 'object') {
        const raw = data as RawRunEventPayload;
        const rid = extractRunId(raw);
        if (!rid) return;
        if (isFullRunPayload(raw)) {
          const run = normalizeRun(raw);
          setSelectedRun((cur) => (!cur || cur.id === run.id ? run : cur));
          setRuns((prev) => [run, ...prev.filter((r) => r.id !== run.id)]);
          setBatchRuns((prev) => prev.map((r) => (r.id === run.id ? run : r)));
        } else {
          // Partial status event (e.g. { runId, workflowId, status: 'running' }): merge into existing full RunDetail without clobbering fields; only hydrate via GetRunDetail if we don't have the full run yet
          const alreadyHaveFull =
            (selectedRunRef.current?.id === rid && isFullRunPayload(selectedRunRef.current)) ||
            runsRef.current.some((r) => r.id === rid && isFullRunPayload(r));
          setSelectedRun((cur) => (cur && cur.id === rid ? mergePartialRunStatus(cur, raw) : cur));
          setRuns((prev) =>
            prev.map((r) => (r.id === rid ? mergePartialRunStatus(r, raw) : r)),
          );
          setBatchRuns((prev) =>
            prev.map((r) => (r.id === rid ? mergePartialRunStatus(r, raw) : r)),
          );
          if (!alreadyHaveFull) {
            void WorkflowApi.getRunDetail(rid)
              .then((fresh) => {
                const nr = normalizeRun(fresh);
                if (!nr.id) return;
                setSelectedRun((cur) => (!cur || cur.id === nr.id ? nr : cur));
                setRuns((prev) => [nr, ...prev.filter((r) => r.id !== nr.id)]);
                setBatchRuns((prev) => prev.map((r) => (r.id === nr.id ? nr : r)));
              })
              .catch(() => {});
          }
        }
      } else if (ev === 'workflow:step_log' && data && typeof data === 'object') {
        const raw = data as Partial<StepLogStreamChunk>;
        const rid = typeof raw.runId === 'string' ? raw.runId.trim() : '';
        const chunkText = typeof raw.chunk === 'string' ? raw.chunk : '';
        if (!rid || !chunkText) return;
        const entry: StepLogStreamChunk = {
          runId: rid,
          nodeId: typeof raw.nodeId === 'string' ? raw.nodeId : 'step',
          stepId: typeof raw.stepId === 'string' ? raw.stepId : undefined,
          stream:
            raw.stream === 'stderr' || raw.stream === 'system' ? raw.stream : 'stdout',
          chunk: chunkText,
          ts: typeof raw.ts === 'string' && raw.ts ? raw.ts : new Date().toISOString(),
        };
        setLiveStepLogs((prev) => {
          const existing = prev[rid] ?? [];
          const nextList = [...existing, entry].slice(-400);
          return { ...prev, [rid]: nextList };
        });
      } else if (ev === 'workflow:custom_node') {
        void WorkflowApi.listCustomNodes()
          .then((list) => setCustomNodes(list))
          .catch(() => {});
      } else if (ev === 'workflow:artifact' && data && typeof data === 'object') {
        const art = data as WorkflowArtifact;
        if (art.runId) {
          setSelectedRun((cur) =>
            cur && cur.id === art.runId
              ? {
                  ...cur,
                  artifacts: [...(cur.artifacts ?? []).filter((a) => a.id !== art.id), art],
                }
              : cur,
          );
        }
      } else if (
        (ev === 'workflow:step' || ev === 'workflow:approval') &&
        data &&
        typeof data === 'object' &&
        'runId' in data
      ) {
        const rid = String((data as { runId?: string }).runId ?? '');
        if (rid) {
          void WorkflowApi.getRunDetail(rid)
            .then((fresh) => {
              const nr = normalizeRun(fresh);
              setSelectedRun((cur) => (!cur || cur.id === nr.id ? nr : cur));
              setRuns((prev) => [nr, ...prev.filter((r) => r.id !== nr.id)]);
              setBatchRuns((prev) => prev.map((r) => (r.id === nr.id ? nr : r)));
            })
            .catch(() => {});
        }
      } else if (ev === 'workflow:event') {
        void WorkflowApi.listWorkflows()
          .then((list) => setWorkflows(list.map((w) => normalizeWorkflowDefinition(w))))
          .catch(() => {});
        onCronSessionsChangedRef.current?.();
      }
    });
    return () => unsub();
  }, [reloadAll]);

  // Apply external navigation / template / run seeds
  useEffect(() => {
    if (!seed) return;
    if (lastAppliedSeedNonceRef.current === seed.nonce) return;
    lastAppliedSeedNonceRef.current = seed.nonce;
    void (async () => {
      if (seed.hostIds && seed.hostIds.length > 0) {
        setSelectedHostIds(seed.hostIds);
      }
      if (seed.templateId) {
        try {
          const tpl = templatesRef.current.find(
            (item) => item.id === seed.templateId || item.code === seed.templateId,
          );
          const customName = tpl
            ? isZhLocale(localeRef.current)
              ? tpl.nameZh
              : tpl.nameEn
            : '';
          const rawCloned = await WorkflowApi.cloneTemplate(
            seed.templateId,
            customName,
            seed.hostIds ?? selectedHostIdsRef.current,
          );
          const cloned = await localizeAndPersistClone(rawCloned);
          setWorkflows((prev) => [cloned, ...prev.filter((w) => w.id !== cloned.id)]);
          setActiveWorkflow(cloned);
          markCleanWorkflow(cloned);
          setSelectedNodeId(cloned.nodes[0]?.id ?? '');
          setSubView('canvas');
        } catch {
          // ignore invalid template
        }
      } else if (seed.runId) {
        let loaded = false;
        try {
          const run = normalizeRun(await WorkflowApi.getRunDetail(seed.runId));
          setSelectedRun(run);
          setBatchRuns([run]);
          if (run.definitionSnapshot && run.definitionSnapshot.nodes?.length > 0) {
            setActiveWorkflow(run.definitionSnapshot);
            markCleanWorkflow(run.definitionSnapshot);
            setSelectedNodeId(seed.nodeId || run.definitionSnapshot.nodes[0]?.id || '');
          }
          setSubView(seed.subView ?? 'replay');
          loaded = true;
        } catch {
          // fall back to workflowId below
        }
        if (!loaded && seed.workflowId) {
          try {
            const wf = normalizeWorkflowDefinition(await WorkflowApi.getWorkflow(seed.workflowId));
            setActiveWorkflow(wf);
            markCleanWorkflow(wf);
            setSelectedNodeId(seed.nodeId || wf.nodes[0]?.id || '');
            const wfRuns = await WorkflowApi.listRuns(wf.id, 1).catch(() => []);
            setSelectedRun(wfRuns[0] ? normalizeRun(wfRuns[0]) : null);
            setSubView(seed.subView ?? 'replay');
          } catch {
            // ignore missing
          }
        }
      } else if (seed.workflowId) {
        try {
          const wf = normalizeWorkflowDefinition(await WorkflowApi.getWorkflow(seed.workflowId));
          setActiveWorkflow(wf);
          markCleanWorkflow(wf);
          setSelectedNodeId(seed.nodeId || wf.nodes[0]?.id || '');
          if (seed.subView === 'replay') {
            const wfRuns = await WorkflowApi.listRuns(wf.id, 1).catch(() => []);
            setSelectedRun(wfRuns[0] ? normalizeRun(wfRuns[0]) : null);
          }
          setSubView(seed.subView ?? 'canvas');
        } catch {
          // ignore missing
        }
      } else if (seed.subView) {
        setSubView(seed.subView);
      }
      onClearSeedRef.current();
    })();
  }, [seed, localizeAndPersistClone, markCleanWorkflow]);

  // Apply Wave 17 prefilled launch handoff (Host Overview -> 5-Step Provisioning LaunchModal)
  useEffect(() => {
    if (!prefilledLaunch) return;
    if (lastAppliedLaunchNonceRef.current === prefilledLaunch.nonce) return;
    lastAppliedLaunchNonceRef.current = prefilledLaunch.nonce;
    let cancelled = false;

    const hostIds = prefilledLaunch.targetHostId ? [prefilledLaunch.targetHostId] : [];
    if (hostIds.length > 0) {
      setSelectedHostIds(hostIds);
      setLaunchDefaultHostIds(hostIds);
    } else {
      setLaunchDefaultHostIds(null);
    }

    void (async () => {
      let targetWf: WorkflowDefinition | null = null;
      try {
        const fetched = await WorkflowApi.getWorkflow(prefilledLaunch.templateId);
        if (fetched) {
          targetWf = normalizeWorkflowDefinition(fetched);
        }
      } catch {
        // Fall back to template catalog lookup below
      }
      if (!targetWf) {
        const cachedTpl = templatesRef.current.find(
          (item) =>
            item.id === prefilledLaunch.templateId || item.code === prefilledLaunch.templateId,
        );
        if (cachedTpl?.definition) {
          targetWf = normalizeWorkflowDefinition(cachedTpl.definition);
        } else {
          const allTpls = await WorkflowApi.listTemplates().catch(() => []);
          const matched = allTpls.find(
            (item) =>
              item.id === prefilledLaunch.templateId || item.code === prefilledLaunch.templateId,
          );
          if (matched?.definition) {
            targetWf = normalizeWorkflowDefinition(matched.definition);
          }
        }
      }
      if (cancelled) return;

      if (targetWf) {
        setActiveWorkflow(targetWf);
        markCleanWorkflow(targetWf);
        setSelectedNodeId(targetWf.nodes[0]?.id ?? '');
        setValidationIssues([]);
        setErrorMsg('');
        setSubView('canvas');
        setLaunchTargetWorkflow(targetWf);
        setLaunchModalOpen(true);
      }
      onClearPrefilledLaunchRef.current?.();
    })();

    return () => {
      cancelled = true;
    };
  }, [prefilledLaunch, markCleanWorkflow]);

  // Apply Agent hot-preview draft event
  useEffect(() => {
    if (!draftPreviewEvent || !activeWorkflow) return;
    if (lastAppliedDraftNonceRef.current === draftPreviewEvent.nonce) return;
    lastAppliedDraftNonceRef.current = draftPreviewEvent.nonce;
    const cur = activeWorkflow;
    const payload = draftPreviewEvent.payload;
    setDraftBackup((prev) => prev ?? (JSON.parse(JSON.stringify(cur)) as WorkflowDefinition));
    const summaryText =
      typeof payload.summary === 'string' && payload.summary
        ? payload.summary
        : translate(localeRef.current, 'workflow.preview.desc');
    setDraftBannerText(summaryText);

    if (Array.isArray(payload.nodes) && payload.nodes.length > 0) {
      const nextWf = normalizeWorkflowDefinition({
        ...cur,
        nodes: payload.nodes as WorkflowNode[],
        edges: Array.isArray(payload.edges)
          ? (payload.edges as WorkflowDefinition['edges'])
          : cur.edges,
      });
      updateActiveDraft(nextWf);
    } else {
      const updated = cur.nodes.map((n) =>
        n.type === 'logic.branch' || n.type === 'hitl.approve'
          ? { ...n, ruleSummary: summaryText.slice(0, 48) }
          : n,
      );
      updateActiveDraft({ ...cur, nodes: updated });
    }
    setSubView('canvas');
    onClearDraftPreviewRef.current?.();
  }, [draftPreviewEvent, activeWorkflow, updateActiveDraft]);

  const currentWorkflow = activeWorkflow ?? templates[0]?.definition ?? null;

  /** Materialize latest canvas state from useWorkflowStore before Save or Launch. */
  const materializeLatestWorkflow = useCallback(
    (base: WorkflowDefinition | null): WorkflowDefinition | null => {
      if (!base) return null;
      const store = useWorkflowStore.getState();
      if (store.workflowId === base.id && store.nodes.length > 0) {
        return normalizeWorkflowDefinition(store.toDefinition(base));
      }
      return normalizeWorkflowDefinition(base);
    },
    [],
  );

  const isDirty = useMemo(() => {
    if (!currentWorkflow || !savedBaseline) return false;
    if (savedBaseline.id !== currentWorkflow.id) return false;
    return workflowSignature(currentWorkflow) !== savedBaseline.sig;
  }, [currentWorkflow, savedBaseline]);

  const handleCreateBlankWorkflow = () => {
    const now = new Date().toISOString();
    const blank = normalizeWorkflowDefinition({
      id: `wf_${Date.now().toString(16)}_${Math.random().toString(16).slice(2, 5)}`,
      version: 2,
      name: isZh ? '新建自动化流程' : 'New Automation Workflow',
      description: '',
      isOfficial: false,
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      inputsSchema: [
        { key: 'targetHostId', label: isZh ? '目标主机' : 'Target Host', type: 'host', required: true },
      ],
      nodes: [
        {
          id: 'trigger_form_01',
          type: 'trigger.form',
          label: isZh ? '表单启动触发' : 'Form Launch Trigger',
          target: 'memory',
          position: { x: 80, y: 140 },
          config: {
            inputsSchema: [
              {
                key: 'targetHostId',
                label: isZh ? '目标主机' : 'Target Host',
                type: 'host',
                required: true,
              },
            ],
          },
        },
      ],
      edges: [],
      createdAt: now,
      updatedAt: now,
    });
    setActiveWorkflow(blank);
    setSavedBaseline(null);
    setSelectedNodeId('trigger_form_01');
    setValidationIssues([]);
    setSubView('canvas');
  };

  const handleCloneTemplate = async (tpl: OfficialTemplateMeta) => {
    if (cloningLockRef.current) return;
    cloningLockRef.current = true;
    setCloningTemplateId(tpl.id);
    setErrorMsg('');
    try {
      const customName = isZh ? tpl.nameZh : tpl.nameEn;
      const rawCloned = await WorkflowApi.cloneTemplate(tpl.id, customName, selectedHostIds);
      const cloned = await localizeAndPersistClone(rawCloned);
      setWorkflows((prev) => [cloned, ...prev.filter((w) => w.id !== cloned.id)]);
      setActiveWorkflow(cloned);
      markCleanWorkflow(cloned);
      setSelectedNodeId(cloned.nodes[0]?.id ?? '');
      setValidationIssues([]);
      setSubView('canvas');
      onCronSessionsChanged?.();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      cloningLockRef.current = false;
      setCloningTemplateId(null);
    }
  };

  const handleSaveWorkflow = async (wfToSave?: WorkflowDefinition) => {
    const target = wfToSave ?? materializeLatestWorkflow(currentWorkflow);
    if (!target || savingLockRef.current) return;
    setErrorMsg('');
    const rep = validateWorkflowClient(target);
    setValidationIssues(rep.issues ?? []);
    if (!rep.valid) {
      setErrorMsg(rep.issues?.[0]?.message || t('workflow.err.cycleDetected'));
      return;
    }
    savingLockRef.current = true;
    setSaving(true);
    try {
      let saved: WorkflowDefinition;
      if (target.isOfficial) {
        const localizedTitle = localizeWorkflowName(target, locale, templates);
        const cloned = await WorkflowApi.cloneTemplate(
          target.id,
          `${localizedTitle} (Custom)`,
          selectedHostIds,
        );
        saved = await WorkflowApi.saveWorkflow({
          ...target,
          id: cloned.id,
          isOfficial: false,
          name: cloned.name,
        });
      } else {
        saved = await WorkflowApi.saveWorkflow(target);
      }
      setWorkflows((prev) => [saved, ...prev.filter((w) => w.id !== saved.id)]);
      setActiveWorkflow(saved);
      markCleanWorkflow(saved, true);
      useWorkflowStore.getState().resetDirty();
      setDraftBackup(null);
      setDraftBannerText('');
      onCronSessionsChanged?.();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      savingLockRef.current = false;
      setSaving(false);
    }
  };

  const handleUndoDraft = () => {
    if (draftBackup) {
      setActiveWorkflow(draftBackup);
      markCleanWorkflow(draftBackup);
      setDraftBackup(null);
      setDraftBannerText('');
      setValidationIssues([]);
    }
  };

  const openLaunchModal = (wf?: WorkflowDefinition | null) => {
    const target = wf ?? materializeLatestWorkflow(currentWorkflow);
    if (!target) return;
    setErrorMsg('');
    const rep = validateWorkflowClient(target);
    setValidationIssues(rep.issues ?? []);
    if (!rep.valid) {
      setErrorMsg(rep.issues?.[0]?.message || t('workflow.err.cycleDetected'));
      return;
    }
    setLaunchDefaultHostIds(null);
    setLaunchTargetWorkflow(target);
    setLaunchModalOpen(true);
  };

  const handleLaunchSingle = async (inputs: Record<string, unknown>, hostIds: string[]) => {
    const target = launchTargetWorkflow ?? materializeLatestWorkflow(currentWorkflow);
    if (!target || runningLockRef.current) return;
    runningLockRef.current = true;
    setLaunchingRun(true);
    setErrorMsg('');
    try {
      const run = normalizeRun(
        await WorkflowApi.runWorkflow({
          workflowId: target.id,
          inputs,
          hostIds,
          mode: target.defaultMode || 'serial',
          failPolicy: target.defaultFailPolicy || 'stop_on_error',
          definition: target.isOfficial ? undefined : target,
        }),
      );
      setSelectedRun(run);
      setBatchRuns([run]);
      setRuns((prev) => [run, ...prev.filter((r) => r.id !== run.id)]);
      setReplayRightTab('artifacts');
      setSubView('replay');
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setErrorMsg(msg);
      throw e;
    } finally {
      runningLockRef.current = false;
      setLaunchingRun(false);
    }
  };

  const handleLaunchBatch = async (batchInputs: Record<string, unknown>[]) => {
    const target = launchTargetWorkflow ?? materializeLatestWorkflow(currentWorkflow);
    if (!target || runningLockRef.current) return;
    runningLockRef.current = true;
    setLaunchingRun(true);
    setErrorMsg('');
    try {
      const res = await WorkflowApi.startBatchRun({
        workflowId: target.id,
        batchInputs,
        definition: target.isOfficial ? undefined : target,
      });
      const normalized = (res.runs ?? []).map(normalizeRun);
      if (normalized.length > 0) {
        setBatchRuns(normalized);
        setSelectedRun(normalized[0]);
        setRuns((prev) => [
          ...normalized,
          ...prev.filter((r) => !normalized.some((nr) => nr.id === r.id)),
        ]);
        setReplayRightTab('artifacts');
        setSubView('replay');
      }
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setErrorMsg(msg);
      throw e;
    } finally {
      runningLockRef.current = false;
      setLaunchingRun(false);
    }
  };

  const handleResolveApproval = async (req: ResolveApprovalRequest) => {
    if (approvalLockRef.current) return;
    approvalLockRef.current = true;
    setResolvingApproval(true);
    setErrorMsg('');
    try {
      const updated = normalizeRun(await WorkflowApi.resolveApproval(req));
      setSelectedRun(updated);
      setRuns((prev) => [updated, ...prev.filter((r) => r.id !== updated.id)]);
      setBatchRuns((prev) => prev.map((r) => (r.id === updated.id ? updated : r)));
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setErrorMsg(msg);
      throw e;
    } finally {
      approvalLockRef.current = false;
      setResolvingApproval(false);
    }
  };

  const handleRerunFromNode = async (
    run: RunDetail,
    nodeId: string,
    patchedConfig?: Record<string, unknown>,
  ) => {
    if (rerunLockRef.current) return;
    rerunLockRef.current = true;
    setRerunningNodeId(nodeId);
    setErrorMsg('');
    try {
      const updated = normalizeRun(
        await WorkflowApi.rerunFromNode({ runId: run.id, nodeId, patchedConfig }),
      );
      setSelectedRun(updated);
      setRuns((prev) => [updated, ...prev.filter((r) => r.id !== updated.id)]);
      setBatchRuns((prev) => prev.map((r) => (r.id === updated.id ? updated : r)));
      setSubView('replay');
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      rerunLockRef.current = false;
      setRerunningNodeId(null);
    }
  };

  const handleToggleCron = async (
    wf: WorkflowDefinition,
    enabled: boolean,
    expr?: string,
  ) => {
    if (cronLockRef.current === wf.id) return;
    cronLockRef.current = wf.id;
    setBusyCronWorkflowId(wf.id);
    setErrorMsg('');
    try {
      const updated = await WorkflowApi.setCronEnabled(
        wf.id,
        expr ?? wf.cronExpr ?? '0 * * * *',
        enabled,
      );
      setWorkflows((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
      if (activeWorkflow && activeWorkflow.id === updated.id) {
        const wasClean =
          savedBaseline !== null &&
          savedBaseline.id === activeWorkflow.id &&
          workflowSignature(activeWorkflow) === savedBaseline.sig;
        const nextActive: WorkflowDefinition = {
          ...activeWorkflow,
          cronEnabled: updated.cronEnabled,
          cronExpr: updated.cronExpr,
          nodes: activeWorkflow.nodes.map((n) =>
            n.type === 'trigger.cron'
              ? { ...n, config: { ...(n.config ?? {}), cronExpr: updated.cronExpr || '' } }
              : n,
          ),
        };
        setActiveWorkflow(nextActive);
        if (wasClean) markCleanWorkflow(nextActive);
      }
      onCronSessionsChanged?.();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      cronLockRef.current = null;
      setBusyCronWorkflowId(null);
    }
  };

  const handleTriggerCronNow = async (wf: WorkflowDefinition) => {
    if (cronLockRef.current === wf.id) return;
    cronLockRef.current = wf.id;
    setBusyCronWorkflowId(wf.id);
    setErrorMsg('');
    try {
      const run = normalizeRun(await WorkflowApi.triggerCronNow(wf.id));
      setSelectedRun(run);
      setBatchRuns([run]);
      setRuns((prev) => [run, ...prev.filter((r) => r.id !== run.id)]);
      setReplayRightTab('artifacts');
      setSubView('replay');
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      cronLockRef.current = null;
      setBusyCronWorkflowId(null);
    }
  };

  const handleDeleteWorkflow = async (wf: WorkflowDefinition) => {
    if (deleteLockRef.current === wf.id) return;
    deleteLockRef.current = wf.id;
    setDeletingWorkflowId(wf.id);
    setErrorMsg('');
    try {
      await WorkflowApi.deleteWorkflow(wf.id);
      setWorkflows((prev) => {
        const remaining = prev.filter((w) => w.id !== wf.id);
        setActiveWorkflow((cur) => {
          if (cur?.id !== wf.id) return cur;
          const next = remaining[0] ?? null;
          markCleanWorkflow(next);
          return next;
        });
        return remaining;
      });
      onCronSessionsChanged?.();
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setErrorMsg(msg);
      throw e;
    } finally {
      deleteLockRef.current = null;
      setDeletingWorkflowId(null);
    }
  };

  const handleAddCustomNodeToCanvas = (def: CustomNodeDef) => {
    if (!currentWorkflow) return;
    const base = materializeLatestWorkflow(currentWorkflow) ?? currentWorkflow;
    const slug = def.id.replace(/[^a-zA-Z0-9]+/g, '_').replace(/^_|_$/g, '') || 'custom';
    let idx = base.nodes.length + 1;
    let nodeId = `${slug}_${idx}`;
    const existingIds = new Set(base.nodes.map((n) => n.id));
    while (existingIds.has(nodeId)) {
      idx++;
      nodeId = `${slug}_${idx}`;
    }
    const lastNode = base.nodes[base.nodes.length - 1];
    const targetPos = lastNode
      ? {
          x: Math.round((lastNode.position?.x ?? 40) + 340),
          y: Math.round(lastNode.position?.y ?? 120),
        }
      : { x: 80, y: 120 };

    const defaultInputValues: Record<string, unknown> = {};
    for (const inp of def.inputs ?? []) {
      if (inp.defaultValue !== undefined) {
        defaultInputValues[inp.key] = inp.defaultValue;
      }
    }

    const newNode: WorkflowNode = {
      id: nodeId,
      type: CUSTOM_NODE_TYPE,
      customNodeId: def.id,
      label: sanitizeInternalIdentifiers(isZh ? def.name : def.nameEn || def.name, locale),
      target: def.defaultTarget || 'host',
      position: targetPos,
      ...(def.defaultConcurrencyKey
        ? {
            concurrencyKey: def.defaultConcurrencyKey,
            concurrencyLimit: def.defaultConcurrencyLimit ?? 1,
          }
        : {}),
      ruleSummary: sanitizeInternalIdentifiers(
        isZh ? def.description : def.descriptionEn || def.description,
        locale,
      ),
      config: {
        customNodeId: def.id,
        ...(def.defaultTarget === 'host' ? { hostRef: '{{inputs.targetHostId}}' } : {}),
        inputValues: defaultInputValues,
      },
    };

    const nextEdges = [...base.edges];
    if (lastNode && lastNode.type !== 'output.artifact') {
      const srcPort = lastNode.type === 'logic.branch' ? 'pass' : 'out';
      const alreadyWired = nextEdges.some(
        (e) =>
          e.source === lastNode.id && (e.sourceHandle ?? 'out') === srcPort && e.target === nodeId,
      );
      if (!alreadyWired) {
        nextEdges.push({
          id: makeEdgeId(),
          source: lastNode.id,
          sourceHandle: srcPort,
          target: nodeId,
        });
      }
    }

    const nextWf = normalizeWorkflowDefinition({
      ...base,
      nodes: [...base.nodes, newNode],
      edges: nextEdges,
    });
    updateActiveDraft(nextWf);
    setSelectedNodeId(nodeId);
    setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
    if (subView === 'hub') setSubView('canvas');
  };

  const handleOpenNewCustomNode = () => {
    setEditingCustomNode(null);
    setCustomNodeModalOpen(true);
  };

  const handleEditCustomNode = (def: CustomNodeDef) => {
    setEditingCustomNode(def);
    setCustomNodeModalOpen(true);
  };

  const handleSaveCustomNode = async (def: CustomNodeDef) => {
    setSavingCustomNode(true);
    setErrorMsg('');
    try {
      const saved = await WorkflowApi.saveCustomNode(def);
      setCustomNodes((prev) => {
        const exists = prev.some((c) => c.id === saved.id);
        return exists ? prev.map((c) => (c.id === saved.id ? saved : c)) : [saved, ...prev];
      });
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setErrorMsg(msg);
      throw e;
    } finally {
      setSavingCustomNode(false);
    }
  };

  const handleDuplicateCustomNode = async (def: CustomNodeDef) => {
    setErrorMsg('');
    try {
      const dup = await WorkflowApi.duplicateCustomNode(def.id);
      setCustomNodes((prev) => [dup, ...prev.filter((c) => c.id !== dup.id)]);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleExportCustomNode = async (def: CustomNodeDef) => {
    setErrorMsg('');
    try {
      const rawJson = await WorkflowApi.exportCustomNodeJSON(def.id);
      if (typeof document !== 'undefined' && typeof URL !== 'undefined' && URL.createObjectURL) {
        const blob = new Blob([rawJson], { type: 'application/json;charset=utf-8' });
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = `${def.id}.json`;
        document.body.appendChild(a);
        a.click();
        document.body.removeChild(a);
        window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      }
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleDeleteCustomNode = async (def: CustomNodeDef) => {
    setErrorMsg('');
    try {
      await WorkflowApi.deleteCustomNode(def.id);
      setCustomNodes((prev) => prev.filter((c) => c.id !== def.id));
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleResetOfficialCustomNode = async (def: CustomNodeDef) => {
    setErrorMsg('');
    try {
      const restored = await WorkflowApi.resetOfficialCustomNode(def.id);
      setCustomNodes((prev) => prev.map((c) => (c.id === restored.id ? restored : c)));
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleImportCustomNodeJson = async (rawJson: string) => {
    setErrorMsg('');
    try {
      const imported = await WorkflowApi.importCustomNodeJSON(rawJson);
      setCustomNodes((prev) => {
        const exists = prev.some((c) => c.id === imported.id);
        return exists
          ? prev.map((c) => (c.id === imported.id ? imported : c))
          : [imported, ...prev];
      });
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setErrorMsg(msg);
      throw e;
    }
  };

  const handleAddBlockToCanvas = (block: BlockMeta) => {
    if (!currentWorkflow) return;
    const base = materializeLatestWorkflow(currentWorkflow) ?? currentWorkflow;
    const baseId = block.type.replace('.', '_');
    let idx = base.nodes.length + 1;
    let nodeId = `${baseId}_${idx}`;
    const existingIds = new Set(base.nodes.map((n) => n.id));
    while (existingIds.has(nodeId)) {
      idx++;
      nodeId = `${baseId}_${idx}`;
    }
    const lastNode = base.nodes[base.nodes.length - 1];
    const targetPos = lastNode
      ? { x: Math.round((lastNode.position?.x ?? 40) + 280), y: Math.round(lastNode.position?.y ?? 120) }
      : { x: 80, y: 120 };

    const newNode: WorkflowNode = {
      id: nodeId,
      type: block.type,
      label: sanitizeInternalIdentifiers(isZh ? block.titleZh : block.titleEn, locale),
      target: block.target || defaultTargetForNodeType(block.type),
      position: targetPos,
      ...(block.type === 'logic.batch' ? { width: 340, height: 220 } : {}),
      ruleSummary: sanitizeInternalIdentifiers(isZh ? block.summaryZh : block.summaryEn, locale),
      config: block.defaultConfig
        ? (JSON.parse(JSON.stringify(block.defaultConfig)) as Record<string, unknown>)
        : createDefaultNodeConfig(block.type),
    };

    const isTriggerBlock = block.category === 'trigger' || block.type.startsWith('trigger.');
    const nextEdges = [...base.edges];
    if (lastNode && !isTriggerBlock && lastNode.type !== 'output.artifact') {
      const srcPort = lastNode.type === 'logic.branch' ? 'pass' : 'out';
      const alreadyWired = nextEdges.some(
        (e) => e.source === lastNode.id && (e.sourceHandle ?? 'out') === srcPort && e.target === nodeId,
      );
      if (!alreadyWired) {
        nextEdges.push({
          id: makeEdgeId(),
          source: lastNode.id,
          sourceHandle: srcPort,
          target: nodeId,
        });
      }
    }

    const nextWf = normalizeWorkflowDefinition({
      ...base,
      nodes: [...base.nodes, newNode],
      edges: nextEdges,
    });
    updateActiveDraft(nextWf);
    setSelectedNodeId(nodeId);
    setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
    if (subView === 'hub') setSubView('canvas');
  };

  const handleAddEdge = (fromNodeId: string, fromPort: string, toNodeId: string) => {
    const base = materializeLatestWorkflow(currentWorkflow);
    if (!base) return;
    if (fromNodeId === toNodeId) {
      setErrorMsg(t('workflow.err.cycleDetected'));
      return;
    }
    const duplicate = base.edges.some(
      (e) =>
        e.source === fromNodeId &&
        (e.sourceHandle ?? 'out') === fromPort &&
        e.target === toNodeId,
    );
    if (duplicate) return;

    const candidate = normalizeWorkflowDefinition({
      ...base,
      edges: [
        ...base.edges,
        { id: makeEdgeId(), source: fromNodeId, sourceHandle: fromPort, target: toNodeId },
      ],
    });
    const rep = validateWorkflowClient(candidate);
    setValidationIssues(rep.issues ?? []);
    if (rep.issues?.some((iss) => iss.code === 'DAG_CYCLE' || iss.code === 'SELF_LOOP')) {
      setErrorMsg(t('workflow.err.cycleDetected'));
      return;
    }
    setErrorMsg('');
    updateActiveDraft(candidate);
  };

  const handleRemoveEdge = (edgeId: string) => {
    const base = materializeLatestWorkflow(currentWorkflow);
    if (!base) return;
    const nextWf = normalizeWorkflowDefinition({
      ...base,
      edges: base.edges.filter((e) => e.id !== edgeId),
    });
    updateActiveDraft(nextWf);
    setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
  };

  const handleDeleteNode = (nodeId: string) => {
    const base = materializeLatestWorkflow(currentWorkflow);
    if (!base) return;
    const nextWf = normalizeWorkflowDefinition({
      ...base,
      nodes: base.nodes
        .filter((n) => n.id !== nodeId)
        .map((n) => (n.parentId === nodeId ? { ...n, parentId: undefined } : n)),
      edges: base.edges.filter((e) => e.source !== nodeId && e.target !== nodeId),
    });
    updateActiveDraft(nextWf);
    setSelectedNodeId(nextWf.nodes[0]?.id ?? '');
    setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
  };

  const handleOpenAgentRescue = (payload: WorkflowAgentHandoffPayload) => {
    const localizedName = localizeWorkflowName(
      { name: payload.workflowName },
      locale,
      templates,
    );
    const errorPart = payload.error ? `\n\nError: ${payload.error}` : '';
    const logsPart = payload.logsExcerpt ? `\n\nLogs:\n${payload.logsExcerpt.slice(-800)}` : '';
    onAskAgent({
      hostIds: payload.hostId ? [payload.hostId] : selectedHostIds,
      prompt: `${t('workflow.prompt.agentRescue', {
        workflow: localizedName,
        node: payload.nodeLabel || payload.nodeId,
      })}${errorPart}${logsPart}`,
      workflowId: payload.workflowId,
      workflowName: localizedName,
      runId: payload.runId,
      nodeId: payload.nodeId,
      nodeLabel: payload.nodeLabel,
      errorExcerpt: payload.error || payload.logsExcerpt?.slice(-400),
      startNewChat: true,
    });
  };

  const replayOrActiveNodes =
    subView === 'replay' && selectedRun?.definitionSnapshot?.nodes?.length
      ? selectedRun.definitionSnapshot.nodes
      : (currentWorkflow?.nodes ?? []);
  const selectedNode =
    replayOrActiveNodes.find((n) => n.id === selectedNodeId) ??
    replayOrActiveNodes[0] ??
    null;
  const selectedBlockMeta =
    blocks.find((b) => b.type === (selectedNode?.type || selectedNode?.blockType)) ?? null;

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col" data-testid="workflow-workspace">
      {/* Top 44px Pane Header */}
      <div className="rh-pane-header">
        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            size="xs"
            variant={subView === 'canvas' ? 'primary' : 'outline'}
            aria-label={t('workflow.tab.canvas')}
            data-testid="wf-tab-canvas"
            onClick={() => setSubView('canvas')}
          >
            {t('workflow.tab.canvas')}
          </Button>
          <Button
            size="xs"
            variant={subView === 'hub' ? 'primary' : 'outline'}
            aria-label={t('workflow.tab.hub')}
            data-testid="wf-tab-hub"
            onClick={() => setSubView('hub')}
          >
            {t('workflow.tab.hub')}
          </Button>
          <Button
            size="xs"
            variant={subView === 'replay' ? 'primary' : 'outline'}
            aria-label={t('workflow.tab.replay')}
            data-testid="wf-tab-replay"
            onClick={() => setSubView('replay')}
          >
            {t('workflow.tab.replay')}
            {selectedRun?.id ? ` (#${stripCjkInMono(selectedRun.id.slice(-4))})` : ''}
          </Button>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {subView !== 'hub' && (
            <>
              {isDirty ? (
                <Badge variant="warning" data-testid="wf-dirty-badge" className="gap-1">
                  <span className="h-1.5 w-1.5 rounded-full bg-current" aria-hidden="true" />
                  {t('workflow.status.unsaved')}
                </Badge>
              ) : justSaved ? (
                <Badge variant="success" data-testid="wf-saved-badge" className="gap-1">
                  <CheckIcon className="h-3 w-3" />
                  {t('workflow.status.saved')}
                </Badge>
              ) : null}

              <Button
                size="xs"
                variant="outline"
                disabled={saving || !currentWorkflow}
                aria-label={t('workflow.action.saveWorkflow')}
                data-testid="wf-save-btn"
                onClick={() => void handleSaveWorkflow()}
              >
                {saving ? (
                  <Loader2 className="h-3 w-3 animate-spin" />
                ) : (
                  <SaveIcon className="h-3 w-3" />
                )}
                {saving ? t('workflow.status.saving') : t('workflow.action.saveWorkflow')}
              </Button>
              <Button
                size="xs"
                variant="primary"
                disabled={launchingRun || !currentWorkflow}
                aria-label={t('workflow.action.launchRun')}
                data-testid="wf-run-canary-btn"
                onClick={() => openLaunchModal()}
              >
                {launchingRun ? (
                  <Loader2 className="h-3 w-3 animate-spin" />
                ) : (
                  <PlayIcon className="h-3 w-3" />
                )}
                {launchingRun ? t('workflow.status.running') : t('workflow.action.launchRun')}
              </Button>
            </>
          )}
          <Button
            size="xs"
            variant="agent"
            aria-label={t('workflow.action.askAgentGenerate')}
            data-testid="wf-ask-agent-btn"
            onClick={() =>
              onAskAgent({
                hostIds: selectedHostIds,
                prompt: t('workflow.prompt.askAgentGenerate'),
                workflowId: currentWorkflow?.id,
                workflowName: currentWorkflow ? localizeWorkflowName(currentWorkflow, locale, templates) : undefined,
              })
            }
          >
            <BotIcon className="h-3 w-3" />
            {t('workflow.action.askAgentGenerate')}
          </Button>
        </div>
      </div>

      {/* Hot-Preview Draft Banner */}
      {draftBackup && (
        <div className="rh-banner" data-testid="workflow-draft-preview-banner">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="agent">{t('workflow.preview.badge')}</Badge>
            <span className="text-[12px] text-[var(--rh-text-primary)]">
              {draftBannerText || t('workflow.preview.desc')}
            </span>
          </div>
          <div className="flex items-center gap-1.5">
            <Button
              size="xs"
              variant="outline"
              disabled={saving}
              aria-label={t('workflow.preview.undo')}
              data-testid="wf-draft-undo-btn"
              onClick={handleUndoDraft}
            >
              <Undo2Icon className="h-3 w-3" />
              {t('workflow.preview.undo')}
            </Button>
            <Button
              size="xs"
              variant="primary"
              disabled={saving}
              aria-label={t('workflow.preview.saveDraft')}
              data-testid="wf-draft-save-btn"
              onClick={() => void handleSaveWorkflow()}
            >
              {saving ? (
                <Loader2 className="h-3 w-3 animate-spin" />
              ) : (
                <SaveIcon className="h-3 w-3" />
              )}
              {t('workflow.preview.saveDraft')}
            </Button>
          </div>
        </div>
      )}

      {errorMsg && (
        <div className="px-3 pt-2">
          <Alert variant="danger" data-testid="workflow-error-alert">
            <span>{errorMsg}</span>
            <Button
              size="xs"
              variant="ghost"
              aria-label={t('core.agent.drawer.close')}
              onClick={() => setErrorMsg('')}
            >
              ×
            </Button>
          </Alert>
        </div>
      )}

      {/* Body */}
      <div className="flex min-h-0 min-w-0 flex-1 overflow-hidden">
        {subView === 'hub' ? (
          <div className="rh-center">
            <div className="rh-scroll-pane">
              <WorkflowHub
                locale={locale}
                workflows={workflows}
                templates={templates}
                runs={runs}
                cloningTemplateId={cloningTemplateId}
                busyCronWorkflowId={busyCronWorkflowId}
                deletingWorkflowId={deletingWorkflowId}
                onCreateBlank={handleCreateBlankWorkflow}
                onRunWorkflow={(wf) => {
                  setActiveWorkflow(wf);
                  markCleanWorkflow(wf);
                  openLaunchModal(wf);
                }}
                onCloneTemplate={handleCloneTemplate}
                onEditWorkflow={(wf) => {
                  setActiveWorkflow(wf);
                  markCleanWorkflow(wf);
                  setSelectedNodeId(wf.nodes[0]?.id ?? '');
                  setValidationIssues([]);
                  setSubView('canvas');
                }}
                onViewReplay={(wf, run) => {
                  setActiveWorkflow(wf);
                  markCleanWorkflow(wf);
                  setSelectedNodeId(wf.nodes[0]?.id ?? '');
                  if (run) {
                    void WorkflowApi.getRunDetail(run.id)
                      .then((d) => {
                        const nr = normalizeRun(d);
                        setSelectedRun(nr);
                        setBatchRuns([nr]);
                      })
                      .catch(() => {
                        const nr = normalizeRun(run);
                        setSelectedRun(nr);
                        setBatchRuns([nr]);
                      });
                  } else {
                    setSelectedRun(null);
                    setBatchRuns([]);
                  }
                  setReplayRightTab('artifacts');
                  setSubView('replay');
                }}
                onToggleCron={handleToggleCron}
                onTriggerCronNow={handleTriggerCronNow}
                onDeleteWorkflow={handleDeleteWorkflow}
              />
            </div>
          </div>
        ) : (
          <div className="rh-workspace">
            {subView === 'canvas' && paletteOpen && (
              <BlockPaletteDrawer
                locale={locale}
                blocks={blocks}
                customNodes={customNodes}
                onAddBlock={handleAddBlockToCanvas}
                onAddCustomNode={handleAddCustomNodeToCanvas}
                onCreateCustomNode={handleOpenNewCustomNode}
                onEditCustomNode={handleEditCustomNode}
                onDuplicateCustomNode={(def) => void handleDuplicateCustomNode(def)}
                onExportCustomNode={(def) => void handleExportCustomNode(def)}
                onDeleteCustomNode={(def) => void handleDeleteCustomNode(def)}
                onResetOfficialCustomNode={(def) => void handleResetOfficialCustomNode(def)}
                onImportCustomNodeJson={handleImportCustomNodeJson}
              />
            )}

            {currentWorkflow && (
              <WorkflowCanvas
                locale={locale}
                subView={subView}
                workflow={
                  subView === 'replay' && selectedRun?.definitionSnapshot?.nodes?.length
                    ? selectedRun.definitionSnapshot
                    : currentWorkflow
                }
                blocks={blocks}
                customNodes={customNodes}
                hosts={hosts}
                selectedNodeId={selectedNode?.id ?? ''}
                selectedRun={selectedRun}
                validationIssues={validationIssues}
                onChangeWorkflow={(nextWf) => {
                  updateActiveDraft(nextWf);
                  setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
                }}
                onSelectNode={(nid) => setSelectedNodeId(nid)}
                onDeleteNode={handleDeleteNode}
                onRerunFromNode={(run, nodeId) => void handleRerunFromNode(run, nodeId)}
                onOpenAgentRescue={handleOpenAgentRescue}
                onEditCustomNode={handleEditCustomNode}
                onTogglePalette={() => setPaletteOpen((v) => !v)}
              />
            )}

            {subView === 'replay' ? (
              <div className="flex w-[380px] shrink-0 flex-col border-l border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]">
                <div className="flex items-center gap-1 border-b border-[var(--rh-border-subtle)] px-2.5 py-1.5">
                  <Button
                    size="xs"
                    variant={replayRightTab === 'artifacts' ? 'primary' : 'ghost'}
                    data-testid="wf-replay-tab-artifacts"
                    onClick={() => setReplayRightTab('artifacts')}
                  >
                    <PackageCheckIcon className="h-3 w-3" />
                    {t('workflow.artifacts.tabTitle')}
                  </Button>
                  <Button
                    size="xs"
                    variant={replayRightTab === 'inspector' ? 'primary' : 'ghost'}
                    data-testid="wf-replay-tab-inspector"
                    onClick={() => setReplayRightTab('inspector')}
                  >
                    <TerminalIcon className="h-3 w-3" />
                    {t('workflow.inspector.replayTitle')}
                  </Button>
                </div>
                {replayRightTab === 'artifacts' ? (
                  <WorkflowArtifactsPanel
                    locale={locale}
                    run={selectedRun}
                    liveLogChunks={selectedRun ? (liveStepLogs[selectedRun.id] ?? []) : []}
                    batchRuns={batchRuns}
                    hosts={hosts}
                    resolvingApproval={resolvingApproval}
                    rerunningNodeId={rerunningNodeId}
                    onSelectRun={(r) => setSelectedRun(r)}
                    onSelectNode={(nid) => setSelectedNodeId(nid)}
                    onResolveApproval={handleResolveApproval}
                    onRerunFromNode={(run, nid) => void handleRerunFromNode(run, nid)}
                    onOpenAgentRescue={handleOpenAgentRescue}
                  />
                ) : (
                  currentWorkflow && (
                    <NodeInspector
                      locale={locale}
                      mode="replay"
                      workflow={currentWorkflow}
                      blocks={blocks}
                      customNodes={customNodes}
                      hosts={hosts}
                      connectors={connectors}
                      providers={providers}
                      selectedNode={selectedNode}
                      blockMeta={selectedBlockMeta}
                      selectedRun={selectedRun}
                      validationIssues={validationIssues}
                      onSelectNode={(nid) => setSelectedNodeId(nid)}
                      onUpdateNode={() => {}}
                      onEditCustomNode={handleEditCustomNode}
                      onAddEdge={handleAddEdge}
                      onRemoveEdge={handleRemoveEdge}
                      onDeleteNode={handleDeleteNode}
                      onRerunFromNode={(run, nid, cfg) => void handleRerunFromNode(run, nid, cfg)}
                      onOpenAgentRescue={handleOpenAgentRescue}
                    />
                  )
                )}
              </div>
            ) : (
              currentWorkflow && (
                <NodeInspector
                  locale={locale}
                  mode="authoring"
                  workflow={currentWorkflow}
                  blocks={blocks}
                  customNodes={customNodes}
                  hosts={hosts}
                  connectors={connectors}
                  providers={providers}
                  selectedNode={selectedNode}
                  blockMeta={selectedBlockMeta}
                  selectedRun={selectedRun}
                  validationIssues={validationIssues}
                  onSelectNode={(nid) => setSelectedNodeId(nid)}
                  onUpdateNode={(nextNode) => {
                    const base = materializeLatestWorkflow(currentWorkflow) ?? currentWorkflow;
                    const nextInputsSchema =
                      nextNode.type === 'trigger.form' &&
                      Array.isArray(nextNode.config?.inputsSchema)
                        ? (nextNode.config.inputsSchema as WorkflowInputField[])
                        : base.inputsSchema;
                    const nextWf = normalizeWorkflowDefinition({
                      ...base,
                      inputsSchema: nextInputsSchema,
                      nodes: base.nodes.map((n) => (n.id === nextNode.id ? nextNode : n)),
                    });
                    updateActiveDraft(nextWf);
                    useWorkflowStore.getState().updateNode(nextNode.id, nextNode);
                    setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
                  }}
                  onEditCustomNode={handleEditCustomNode}
                  onAddEdge={handleAddEdge}
                  onRemoveEdge={handleRemoveEdge}
                  onDeleteNode={handleDeleteNode}
                  onRerunFromNode={(run, nid, cfg) => void handleRerunFromNode(run, nid, cfg)}
                  onOpenAgentRescue={handleOpenAgentRescue}
                />
              )
            )}
          </div>
        )}
      </div>

      <WorkflowLaunchModal
        open={launchModalOpen}
        locale={locale}
        workflow={launchTargetWorkflow}
        hosts={hosts}
        defaultHostIds={launchDefaultHostIds ?? selectedHostIds}
        busy={launchingRun}
        onOpenChange={(nextOpen) => {
          setLaunchModalOpen(nextOpen);
          if (!nextOpen) {
            setLaunchDefaultHostIds(null);
          }
        }}
        onLaunchSingle={handleLaunchSingle}
        onLaunchBatch={handleLaunchBatch}
      />

      <CustomNodeEditorModal
        open={customNodeModalOpen}
        locale={locale}
        initialNode={editingCustomNode}
        workflows={workflows}
        saving={savingCustomNode}
        onOpenChange={(nextOpen) => {
          setCustomNodeModalOpen(nextOpen);
          if (!nextOpen) {
            setEditingCustomNode(null);
          }
        }}
        onSave={handleSaveCustomNode}
        onInspectLocalPath={(path, isDir) => WorkflowApi.inspectLocalScriptMeta(path, isDir)}
        onPickLocalPath={(mode) => WorkflowApi.pickLocalScriptPath(mode)}
      />
    </div>
  );
}
