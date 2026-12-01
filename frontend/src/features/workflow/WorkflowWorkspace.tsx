import {
  BotIcon,
  CheckIcon,
  ClockIcon,
  DownloadIcon,
  FileJson2Icon,
  HistoryIcon,
  Loader2,
  NetworkIcon,
  PackageCheckIcon,
  PlayIcon,
  RotateCcwIcon,
  SaveIcon,
  Undo2Icon,
  UploadIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Menu,
  MenuItem,
  MenuPopup,
  MenuTrigger,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
  Textarea,
} from '@/components/ui';
import {
  ConnectorsApi,
  HostsApi,
  LogsApi,
  SettingsApi,
  WorkflowApi,
  type HostRecord,
} from '@/lib/bridge';
import { hasCjk, translate } from '@/lib/i18n';
import type { ConnectorConfig } from '@/lib/settings-schema';
import { validateWorkflowClient } from '@/lib/workflow-standalone';
import {
  normalizeCustomNodeDef,
  normalizeTestStepResult,
  normalizeWorkflowDefinition,
  type BlockMeta,
  type CustomNodeDef,
  type LocalScriptMeta,
  type OfficialTemplateMeta,
  type ResolveApprovalRequest,
  type RunDetail,
  type ScriptInterpreter,
  type StepLogStreamChunk,
  type TestStepResult,
  type ValidationIssue,
  type WorkflowAgentHandoffPayload,
  type WorkflowArtifact,
  type WorkflowDefinition,
  type WorkflowNode,
  type WorkflowSeed,
} from '@/lib/workflow-types';
import {
  createStepCopiedFromNode,
  createStepFromLocalPath,
  deleteStepFromWorkflow,
  extractToSubflow,
  insertRetryLoopIntoWorkflow,
  insertStepIntoWorkflow,
  moveWorkflowStepToIndex,
  reorderWorkflowStep,
  updateStepInWorkflow,
  type RunbookInsertLocation,
} from './runbookAdapter';
import { RunbookFlowView } from './RunbookFlowView';
import { TopologyOverviewModal } from './TopologyOverviewModal';
import { WorkflowArtifactsPanel } from './WorkflowArtifactsPanel';
import { WorkflowLaunchModal } from './WorkflowLaunchModal';
import {
  formatWorkflowText,
  isZhLocale,
  localizeClonedWorkflow,
  localizeRunStatus,
  localizeWorkflowName,
  runStatusBadgeVariant,
} from './workflowLocalization';
import { WorkflowSidebar } from './WorkflowSidebar';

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

const LIVE_EDIT_HISTORY_SENTINEL = '__live_edit__';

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

function downloadJsonFile(filename: string, rawJson: string): void {
  if (typeof document === 'undefined' || typeof URL === 'undefined' || !URL.createObjectURL) return;
  const blob = new Blob([rawJson], { type: 'application/json;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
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

  // Catalog & persisted resources
  const [blocks, setBlocks] = useState<BlockMeta[]>([]);
  const [customNodes, setCustomNodes] = useState<CustomNodeDef[]>([]);
  const [templates, setTemplates] = useState<OfficialTemplateMeta[]>([]);
  const [workflows, setWorkflows] = useState<WorkflowDefinition[]>([]);
  const [hosts, setHosts] = useState<HostRecord[]>([]);
  const [connectors, setConnectors] = useState<ConnectorConfig[]>([]);
  const [providers, setProviders] = useState<Array<{ id: string; models: string[] }>>([]);
  const [runs, setRuns] = useState<RunDetail[]>([]);
  const [liveStepLogs, setLiveStepLogs] = useState<Record<string, StepLogStreamChunk[]>>({});

  // Live Runbook primary authoring + history snapshot state
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [activeWorkflow, setActiveWorkflow] = useState<WorkflowDefinition | null>(null);
  const [savedBaseline, setSavedBaseline] = useState<{ id: string; sig: string } | null>(null);
  const [justSaved, setJustSaved] = useState(false);
  const [noticeMsg, setNoticeMsg] = useState('');
  const [draftBackup, setDraftBackup] = useState<WorkflowDefinition | null>(null);
  const [draftBannerText, setDraftBannerText] = useState('');
  const [selectedNodeId, setSelectedNodeId] = useState('');
  const [expandedNodeIds, setExpandedNodeIds] = useState<Set<string>>(() => new Set());
  const [selectedHostIds, setSelectedHostIds] = useState<string[]>([]);

  // Historical / live run snapshot & on-demand slide-over Artifacts drawer
  const [viewingHistoryRunId, setViewingHistoryRunId] = useState<string | null>(null);
  const [selectedRun, setSelectedRun] = useState<RunDetail | null>(null);
  const [batchRuns, setBatchRuns] = useState<RunDetail[]>([]);
  const [artifactsDrawerOpen, setArtifactsDrawerOpen] = useState(false);

  // On-demand modals (Topology Overview is strictly React.lazy!)
  const [topologyOpen, setTopologyOpen] = useState(false);
  const [launchModalOpen, setLaunchModalOpen] = useState(false);
  const [launchTargetWorkflow, setLaunchTargetWorkflow] = useState<WorkflowDefinition | null>(null);
  const [launchDefaultHostIds, setLaunchDefaultHostIds] = useState<string[] | null>(null);
  const [importJsonOpen, setImportJsonOpen] = useState(false);
  const [importJsonDraft, setImportJsonDraft] = useState('');
  const [importJsonError, setImportJsonError] = useState('');

  // Single-step TestStep live results
  const [stepTestResults, setStepTestResults] = useState<Record<string, TestStepResult>>({});
  const [testingNodeId, setTestingNodeId] = useState<string | null>(null);

  // Validation & error banner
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
  const noticeTimerRef = useRef<number | null>(null);
  const savingLockRef = useRef(false);
  const runningLockRef = useRef(false);
  const cloningLockRef = useRef(false);
  const cronLockRef = useRef<string | null>(null);
  const deleteLockRef = useRef<string | null>(null);
  const approvalLockRef = useRef(false);
  const rerunLockRef = useRef(false);
  const testStepLockRef = useRef(false);
  const testStepLockEpochRef = useRef(0);
  const testStepReqSeqRef = useRef(0);
  const workflowSwitchEpochRef = useRef(0);
  const historyReqSeqRef = useRef(0);
  const activeWorkflowIdRef = useRef('');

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

  const showTransientNotice = useCallback((text: string) => {
    setNoticeMsg(text);
    if (noticeTimerRef.current !== null) {
      window.clearTimeout(noticeTimerRef.current);
    }
    noticeTimerRef.current = window.setTimeout(() => {
      setNoticeMsg('');
      noticeTimerRef.current = null;
    }, 3200);
  }, []);

  useEffect(
    () => () => {
      clearSavedBadgeTimer();
      if (noticeTimerRef.current !== null) {
        window.clearTimeout(noticeTimerRef.current);
      }
    },
    [clearSavedBadgeTimer],
  );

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
      const normalized = normalizeWorkflowDefinition(nextWf);
      setActiveWorkflow(normalized);
      setValidationIssues(validateWorkflowClient(normalized).issues ?? []);
    },
    [clearSavedBadgeTimer],
  );

  const selectWorkflowForEditing = useCallback(
    (wf: WorkflowDefinition) => {
      const normalized = normalizeWorkflowDefinition(wf);
      workflowSwitchEpochRef.current += 1;
      testStepReqSeqRef.current += 1;
      testStepLockRef.current = false;
      historyReqSeqRef.current += 1;
      activeWorkflowIdRef.current = normalized.id;
      setTestingNodeId(null);
      setActiveWorkflow(normalized);
      markCleanWorkflow(normalized);
      setViewingHistoryRunId(null);
      const matchedRun = runsRef.current.find((r) => r.workflowId === normalized.id) ?? null;
      setSelectedRun(matchedRun);
      setBatchRuns(matchedRun ? [matchedRun] : []);
      setStepTestResults({});
      setExpandedNodeIds(new Set());
      setSelectedNodeId(normalized.nodes[0]?.id ?? '');
      setValidationIssues([]);
      setErrorMsg('');
      setDraftBackup(null);
      setDraftBannerText('');
    },
    [markCleanWorkflow],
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
      const initialWorkflow = normalizedWfs[0] ?? tpls[0]?.definition ?? null;
      if (normalizedRuns.length > 0) {
        const preferredRun =
          (initialWorkflow
            ? normalizedRuns.find((r) => r.workflowId === initialWorkflow.id)
            : undefined) ?? normalizedRuns[0];
        const detail = await WorkflowApi.getRunDetail(preferredRun.id)
          .then(normalizeRun)
          .catch(() => preferredRun);
        setSelectedRun((prev) => prev ?? detail);
      }
      setActiveWorkflow((prev) => {
        if (prev) return prev;
        if (initialWorkflow) {
          setSavedBaseline({ id: initialWorkflow.id, sig: workflowSignature(initialWorkflow) });
        }
        return initialWorkflow;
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
          selectWorkflowForEditing(cloned);
        } catch {
          // ignore invalid template
        }
      } else if (seed.runId) {
        let loaded = false;
        try {
          const run = normalizeRun(await WorkflowApi.getRunDetail(seed.runId));
          setSelectedRun(run);
          setBatchRuns([run]);
          setViewingHistoryRunId(run.id);
          setArtifactsDrawerOpen(true);
          if (run.definitionSnapshot && run.definitionSnapshot.nodes?.length > 0) {
            setActiveWorkflow(run.definitionSnapshot);
            markCleanWorkflow(run.definitionSnapshot);
            const focusId = seed.nodeId || run.definitionSnapshot.nodes[0]?.id || '';
            setSelectedNodeId(focusId);
            if (seed.nodeId) setExpandedNodeIds(new Set([seed.nodeId]));
          }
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
            const firstRun = wfRuns[0] ? normalizeRun(wfRuns[0]) : null;
            setSelectedRun(firstRun);
            setViewingHistoryRunId(firstRun?.id ?? null);
            setArtifactsDrawerOpen(true);
          } catch {
            // ignore missing
          }
        }
      } else if (seed.workflowId) {
        try {
          const wf = normalizeWorkflowDefinition(await WorkflowApi.getWorkflow(seed.workflowId));
          selectWorkflowForEditing(wf);
          if (seed.nodeId) {
            setSelectedNodeId(seed.nodeId);
            setExpandedNodeIds(new Set([seed.nodeId]));
          }
          if (seed.subView === 'replay') {
            const wfRuns = await WorkflowApi.listRuns(wf.id, 1).catch(() => []);
            const firstRun = wfRuns[0] ? normalizeRun(wfRuns[0]) : null;
            setSelectedRun(firstRun);
            setViewingHistoryRunId(firstRun?.id ?? null);
            setArtifactsDrawerOpen(true);
          }
        } catch {
          // ignore missing
        }
      } else if (seed.subView === 'replay') {
        setArtifactsDrawerOpen(true);
      } else if (seed.subView === 'hub') {
        setSidebarCollapsed(false);
      }
      onClearSeedRef.current();
    })();
  }, [seed, localizeAndPersistClone, markCleanWorkflow, selectWorkflowForEditing]);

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
        selectWorkflowForEditing(targetWf);
        setLaunchTargetWorkflow(targetWf);
        setLaunchModalOpen(true);
      }
      onClearPrefilledLaunchRef.current?.();
    })();

    return () => {
      cancelled = true;
    };
  }, [prefilledLaunch, selectWorkflowForEditing]);

  // Apply Agent hot-preview draft event directly into the Live Runbook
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
    setViewingHistoryRunId(null);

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
    onClearDraftPreviewRef.current?.();
  }, [draftPreviewEvent, activeWorkflow, updateActiveDraft]);

  const currentWorkflow = activeWorkflow ?? templates[0]?.definition ?? null;
  activeWorkflowIdRef.current = currentWorkflow?.id ?? '';

  const isViewingHistory = Boolean(viewingHistoryRunId && selectedRun);
  const displayedWorkflow = useMemo(() => {
    if (
      isViewingHistory &&
      selectedRun?.definitionSnapshot &&
      selectedRun.definitionSnapshot.nodes?.length > 0
    ) {
      return selectedRun.definitionSnapshot;
    }
    return currentWorkflow;
  }, [isViewingHistory, selectedRun, currentWorkflow]);

  const isDirty = useMemo(() => {
    if (!currentWorkflow || !savedBaseline) return false;
    if (savedBaseline.id !== currentWorkflow.id) return false;
    return workflowSignature(currentWorkflow) !== savedBaseline.sig;
  }, [currentWorkflow, savedBaseline]);

  // History dropdown items: runs for current workflow + selectedRun if external
  const historyOptions = useMemo(() => {
    const wfId = currentWorkflow?.id;
    const filtered = wfId ? runs.filter((r) => !r.workflowId || r.workflowId === wfId) : runs;
    const list = filtered.length > 0 ? filtered : runs.slice(0, 10);
    if (selectedRun && !list.some((r) => r.id === selectedRun.id)) {
      return [selectedRun, ...list];
    }
    return list;
  }, [runs, currentWorkflow?.id, selectedRun]);

  // --- Workflow Lifecycle Actions ---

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
          position: { x: 48, y: 40 },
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
    workflowSwitchEpochRef.current += 1;
    testStepReqSeqRef.current += 1;
    testStepLockRef.current = false;
    historyReqSeqRef.current += 1;
    activeWorkflowIdRef.current = blank.id;
    setTestingNodeId(null);
    setActiveWorkflow(blank);
    setSavedBaseline(null);
    setViewingHistoryRunId(null);
    setSelectedRun(null);
    setBatchRuns([]);
    setStepTestResults({});
    setExpandedNodeIds(new Set());
    setSelectedNodeId('trigger_form_01');
    setValidationIssues([]);
    setErrorMsg('');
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
      selectWorkflowForEditing(cloned);
      onCronSessionsChanged?.();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      cloningLockRef.current = false;
      setCloningTemplateId(null);
    }
  };

  const handleDuplicateWorkflow = async (wf: WorkflowDefinition) => {
    setErrorMsg('');
    try {
      const baseTitle = localizeWorkflowName(wf, locale, templates);
      const dupDef = normalizeWorkflowDefinition({
        ...(JSON.parse(JSON.stringify(wf)) as WorkflowDefinition),
        id: `wf_${Date.now().toString(16)}_${Math.random().toString(16).slice(2, 5)}`,
        name: `${baseTitle} (${isZh ? '副本' : 'Copy'})`,
        isOfficial: false,
        cronEnabled: false,
      });
      const saved = await WorkflowApi.saveWorkflow(dupDef);
      setWorkflows((prev) => [saved, ...prev.filter((w) => w.id !== saved.id)]);
      selectWorkflowForEditing(saved);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleSaveWorkflow = async (wfToSave?: WorkflowDefinition) => {
    const target = wfToSave ?? currentWorkflow;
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
    const target = wf ?? currentWorkflow;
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
    const target = launchTargetWorkflow ?? currentWorkflow;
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
      setViewingHistoryRunId(run.id);
      setArtifactsDrawerOpen(true);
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
    const target = launchTargetWorkflow ?? currentWorkflow;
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
        setViewingHistoryRunId(normalized[0].id);
        setArtifactsDrawerOpen(true);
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
      setViewingHistoryRunId(updated.id);
      setArtifactsDrawerOpen(true);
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

  const handleDeleteWorkflow = async (wf: WorkflowDefinition) => {
    if (deleteLockRef.current === wf.id) return;
    deleteLockRef.current = wf.id;
    setDeletingWorkflowId(wf.id);
    setErrorMsg('');
    try {
      await WorkflowApi.deleteWorkflow(wf.id);
      if (activeWorkflowIdRef.current === wf.id) {
        workflowSwitchEpochRef.current += 1;
        testStepReqSeqRef.current += 1;
        testStepLockRef.current = false;
        historyReqSeqRef.current += 1;
        setTestingNodeId(null);
        setStepTestResults({});
        setViewingHistoryRunId(null);
      }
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

  // --- Runbook Structural Mutations ---

  const handleInsertNode = (node: WorkflowNode, location: RunbookInsertLocation) => {
    if (!currentWorkflow) return;
    const beforeIds = new Set(currentWorkflow.nodes.map((n) => n.id));
    const nextWf = insertStepIntoWorkflow(currentWorkflow, node, location, locale);
    const createdNode = nextWf.nodes.find((n) => !beforeIds.has(n.id) && n.type !== 'trigger.form') ?? node;
    updateActiveDraft(nextWf);
    setSelectedNodeId(createdNode.id);
    setExpandedNodeIds(new Set([createdNode.id]));
  };

  const handleInsertRetryLoop = (location: RunbookInsertLocation) => {
    if (!currentWorkflow) return;
    const beforeIds = new Set(currentWorkflow.nodes.map((n) => n.id));
    const nextWf = insertRetryLoopIntoWorkflow(currentWorkflow, location, locale);
    const createdAction = nextWf.nodes.find((n) => !beforeIds.has(n.id) && n.type === 'ssh.exec');
    updateActiveDraft(nextWf);
    if (createdAction) {
      setSelectedNodeId(createdAction.id);
      setExpandedNodeIds(new Set([createdAction.id]));
    }
  };

  const handleUpdateNode = (nodeId: string, patch: Partial<WorkflowNode>) => {
    if (!currentWorkflow) return;
    const nextWf = updateStepInWorkflow(currentWorkflow, nodeId, patch);
    updateActiveDraft(nextWf);
  };

  const handleDeleteNode = (nodeId: string) => {
    if (!currentWorkflow) return;
    const nextWf = deleteStepFromWorkflow(currentWorkflow, nodeId, locale);
    updateActiveDraft(nextWf);
    setExpandedNodeIds((prev) => {
      if (!prev.has(nodeId)) return prev;
      const next = new Set(prev);
      next.delete(nodeId);
      return next;
    });
    setStepTestResults((prev) => {
      if (!(nodeId in prev)) return prev;
      const copy = { ...prev };
      delete copy[nodeId];
      return copy;
    });
    if (selectedNodeId === nodeId) {
      setSelectedNodeId(nextWf.nodes[0]?.id ?? '');
    }
  };

  const handleDuplicateNode = (node: WorkflowNode) => {
    if (!currentWorkflow) return;
    const existingIds = new Set(currentWorkflow.nodes.map((n) => n.id));
    const copied = createStepCopiedFromNode(node, {
      customNodes,
      section: node.section,
      parentId: node.parentId,
      existingIds,
    });
    const loc: RunbookInsertLocation = node.parentId
      ? { kind: 'batch', batchNodeId: node.parentId }
      : { kind: 'root', afterNodeId: node.id, section: node.section };
    handleInsertNode(copied, loc);
  };

  const handleReorderStep = (nodeId: string, direction: 'up' | 'down') => {
    if (!currentWorkflow) return;
    const nextWf = reorderWorkflowStep(currentWorkflow, nodeId, direction, locale);
    updateActiveDraft(nextWf);
  };

  const handleMoveStepToIndex = (nodeId: string, targetIndex: number) => {
    if (!currentWorkflow) return;
    const nextWf = moveWorkflowStepToIndex(currentWorkflow, nodeId, targetIndex, locale);
    updateActiveDraft(nextWf);
  };

  const handleExtractSubflow = async (targetNodeId: string) => {
    if (!currentWorkflow) return;
    const epochAtStart = workflowSwitchEpochRef.current;
    const wfIdAtStart = currentWorkflow.id;
    setErrorMsg('');
    try {
      const { subflowDef, parentWorkflow, callNode } = extractToSubflow(
        currentWorkflow,
        targetNodeId,
        { locale },
      );
      const savedSubflow = await WorkflowApi.saveWorkflow(subflowDef);
      setWorkflows((prev) => [savedSubflow, ...prev.filter((w) => w.id !== savedSubflow.id)]);
      if (workflowSwitchEpochRef.current !== epochAtStart || activeWorkflowIdRef.current !== wfIdAtStart) {
        return;
      }
      updateActiveDraft(parentWorkflow);
      setSelectedNodeId(callNode.id);
      setExpandedNodeIds(new Set([callNode.id]));
      showTransientNotice(t('workflow.runbook.extractSubflowSuccess'));
    } catch (e) {
      if (workflowSwitchEpochRef.current === epochAtStart) {
        setErrorMsg(e instanceof Error ? e.message : String(e));
      }
    }
  };

  const handleDropLocalPath = async (localPath: string, location: RunbookInsertLocation) => {
    if (!currentWorkflow || !localPath.trim()) return;
    const epochAtStart = workflowSwitchEpochRef.current;
    const wfIdAtStart = currentWorkflow.id;
    const existingIds = new Set(currentWorkflow.nodes.map((n) => n.id));
    let meta: LocalScriptMeta | null = null;
    try {
      meta = await WorkflowApi.inspectLocalScriptMeta(localPath.trim(), false);
    } catch {
      meta = null;
    }
    if (workflowSwitchEpochRef.current !== epochAtStart || activeWorkflowIdRef.current !== wfIdAtStart) {
      return;
    }
    const newNode = createStepFromLocalPath(localPath.trim(), {
      isDir: meta?.isDir,
      sha256: meta?.sha256,
      interpreter: meta?.detectedInterpreter as ScriptInterpreter | undefined,
      locale,
      existingIds,
      parentId: location.kind === 'batch' ? location.batchNodeId : undefined,
      section: location.kind === 'root' ? location.section : undefined,
    });
    handleInsertNode(newNode, location);
  };

  // --- Single-Step Inline TestStep & Favorites / Restore Default ---

  const handleTestStep = async (
    node: WorkflowNode,
    opts?: {
      targetHostId?: string;
      confirmed?: boolean;
      approvalId?: string;
      tweakValues?: Record<string, unknown>;
    },
  ) => {
    if (!currentWorkflow) return;
    const epochAtStart = workflowSwitchEpochRef.current;
    const wfIdAtStart = currentWorkflow.id;
    if (testStepLockRef.current && testStepLockEpochRef.current === epochAtStart) return;
    testStepLockRef.current = true;
    testStepLockEpochRef.current = epochAtStart;
    const reqSeq = ++testStepReqSeqRef.current;
    setTestingNodeId(node.id);
    setErrorMsg('');
    try {
      // Build priorStepOutputs from latest run steps + fresher live TestStep results
      const priorStepOutputs: Record<string, Record<string, unknown>> = {};
      for (const st of selectedRun?.steps ?? []) {
        if (st.nodeId && st.output && Object.keys(st.output).length > 0) {
          priorStepOutputs[st.nodeId] = st.output;
        }
      }
      for (const [nid, res] of Object.entries(stepTestResults)) {
        if (res.output && Object.keys(res.output).length > 0) {
          priorStepOutputs[nid] = res.output;
        }
      }

      const targetHostId =
        opts?.targetHostId || selectedHostIds[0] || hosts[0]?.id || undefined;

      const rawResult = await WorkflowApi.testStep({
        workflowId: wfIdAtStart,
        node,
        targetHostId,
        inputs: {
          ...(targetHostId ? { targetHostId } : {}),
          hostIds: selectedHostIds.length > 0 ? selectedHostIds : targetHostId ? [targetHostId] : [],
        },
        priorStepOutputs,
        confirmed: Boolean(opts?.confirmed),
        approvalId: opts?.approvalId,
        tweakValues: opts?.tweakValues,
      });
      if (
        workflowSwitchEpochRef.current !== epochAtStart ||
        activeWorkflowIdRef.current !== wfIdAtStart ||
        testStepReqSeqRef.current !== reqSeq
      ) {
        return;
      }
      const normalized = normalizeTestStepResult(rawResult);
      setStepTestResults((prev) => ({
        ...prev,
        [node.id]: normalized,
      }));
    } catch (e) {
      if (
        workflowSwitchEpochRef.current !== epochAtStart ||
        activeWorkflowIdRef.current !== wfIdAtStart ||
        testStepReqSeqRef.current !== reqSeq
      ) {
        return;
      }
      const msg = e instanceof Error ? e.message : String(e);
      setStepTestResults((prev) => ({
        ...prev,
        [node.id]: {
          runId: `wft_err_${Date.now()}`,
          nodeId: node.id,
          status: 'failed',
          durationMs: 0,
          error: msg,
        },
      }));
    } finally {
      if (testStepReqSeqRef.current === reqSeq) {
        testStepLockRef.current = false;
        setTestingNodeId(null);
      }
    }
  };

  const handleRejectStepApproval = async (approvalId: string) => {
    setResolvingApproval(true);
    try {
      const matched = Object.values(stepTestResults).find(
        (r) => r.approval?.approvalId === approvalId,
      );
      await WorkflowApi.resolveApproval({
        runId: matched?.runId || '',
        approvalId,
        approve: false,
      }).catch(() => {});
      setStepTestResults((prev) => {
        const next: Record<string, TestStepResult> = {};
        for (const [nid, res] of Object.entries(prev)) {
          if (res.approval?.approvalId === approvalId) {
            continue;
          }
          next[nid] = res;
        }
        return next;
      });
    } finally {
      setResolvingApproval(false);
    }
  };

  const handleSaveAsFavorite = async (def: CustomNodeDef) => {
    setErrorMsg('');
    try {
      const saved = await WorkflowApi.saveCustomNode(def);
      setCustomNodes((prev) => {
        const exists = prev.some((c) => c.id === saved.id);
        return exists ? prev.map((c) => (c.id === saved.id ? saved : c)) : [saved, ...prev];
      });
      showTransientNotice(t('workflow.step.favoritedNotice'));
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleDeleteFavorite = async (customNodeId: string) => {
    setErrorMsg('');
    try {
      await WorkflowApi.deleteCustomNode(customNodeId);
      setCustomNodes((prev) => prev.filter((c) => c.id !== customNodeId));
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleResetOfficialDefault = async (node: WorkflowNode) => {
    const officialId =
      (node.customNodeId?.startsWith('official.') ? node.customNodeId : undefined) ??
      (node.inlineDef?.id?.startsWith('official.') ? node.inlineDef.id : undefined);
    if (!officialId || !currentWorkflow) return;
    const epochAtStart = workflowSwitchEpochRef.current;
    const wfIdAtStart = currentWorkflow.id;
    setErrorMsg('');
    try {
      const pristine = normalizeCustomNodeDef(
        await WorkflowApi.getOfficialCustomNodeDefault(officialId),
      );
      if (workflowSwitchEpochRef.current !== epochAtStart || activeWorkflowIdRef.current !== wfIdAtStart) {
        return;
      }
      const defaultInputValues: Record<string, unknown> = {};
      for (const inp of pristine.inputs ?? []) {
        if (inp.key && inp.defaultValue !== undefined) {
          defaultInputValues[inp.key] = inp.defaultValue;
        }
      }
      handleUpdateNode(node.id, {
        customNodeId: pristine.id,
        inlineDef: pristine,
        label: isZh ? pristine.name : pristine.nameEn || pristine.name,
        config: {
          ...(node.config ?? {}),
          customNodeId: pristine.id,
          inputValues: defaultInputValues,
        },
      });
    } catch (e) {
      if (workflowSwitchEpochRef.current === epochAtStart) {
        setErrorMsg(e instanceof Error ? e.message : String(e));
      }
    }
  };

  // --- History Snapshot & JSON Import/Export ---

  const handleSelectHistory = async (val: string | null) => {
    if (!val || val === LIVE_EDIT_HISTORY_SENTINEL) {
      historyReqSeqRef.current += 1;
      setViewingHistoryRunId(null);
      return;
    }
    const histSeq = ++historyReqSeqRef.current;
    setViewingHistoryRunId(val);
    const localHit = runs.find((r) => r.id === val);
    if (localHit) {
      setSelectedRun(localHit);
      setBatchRuns([localHit]);
    }
    try {
      const fresh = normalizeRun(await WorkflowApi.getRunDetail(val));
      if (historyReqSeqRef.current !== histSeq) return;
      setSelectedRun(fresh);
      setBatchRuns([fresh]);
    } catch {
      // keep localHit
    }
  };

  const handleExportWorkflowJson = () => {
    if (!currentWorkflow) return;
    const rawJson = JSON.stringify(currentWorkflow, null, 2);
    downloadJsonFile(`${currentWorkflow.id || 'workflow'}.json`, rawJson);
  };

  const handleConfirmImportJson = async () => {
    setImportJsonError('');
    try {
      const parsed = JSON.parse(importJsonDraft) as Partial<WorkflowDefinition>;
      if (!parsed || typeof parsed !== 'object' || !Array.isArray(parsed.nodes)) {
        setImportJsonError(
          isZh ? 'JSON 格式无效：缺少 nodes 数组。' : 'Invalid workflow JSON: missing nodes array.',
        );
        return;
      }
      const imported = normalizeWorkflowDefinition({
        ...parsed,
        id:
          typeof parsed.id === 'string' && parsed.id.trim()
            ? parsed.id.trim()
            : `wf_imp_${Date.now().toString(16)}`,
        name:
          typeof parsed.name === 'string' && parsed.name.trim()
            ? parsed.name.trim()
            : isZh
              ? '导入的流程'
              : 'Imported Workflow',
        isOfficial: false,
      } as WorkflowDefinition);
      const rep = validateWorkflowClient(imported);
      if (!rep.valid) {
        setImportJsonError(rep.issues?.[0]?.message || t('workflow.err.cycleDetected'));
        return;
      }
      const saved = await WorkflowApi.saveWorkflow(imported);
      setWorkflows((prev) => [saved, ...prev.filter((w) => w.id !== saved.id)]);
      selectWorkflowForEditing(saved);
      setImportJsonOpen(false);
      setImportJsonDraft('');
    } catch (e) {
      setImportJsonError(e instanceof Error ? e.message : String(e));
    }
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

  const handleToggleExpand = (nodeId: string) => {
    setSelectedNodeId(nodeId);
    setExpandedNodeIds((prev) => {
      if (prev.has(nodeId)) {
        const next = new Set(prev);
        next.delete(nodeId);
        return next;
      }
      // Accordion focus by default so 1280x800 stays uncluttered
      return new Set([nodeId]);
    });
  };

  const handleExpandAll = () => {
    if (!displayedWorkflow) return;
    setExpandedNodeIds(
      new Set(
        displayedWorkflow.nodes
          .filter((n) => n.type !== 'trigger.form' && n.type !== 'trigger.cron')
          .map((n) => n.id),
      ),
    );
  };

  const handleCollapseAll = () => {
    setExpandedNodeIds(new Set());
  };

  const activeWorkflowTitle = currentWorkflow
    ? localizeWorkflowName(currentWorkflow, locale, templates)
    : '';
  const hasPendingRunApproval = selectedRun?.pendingApproval?.status === 'pending';
  const selectedHistoryRun = viewingHistoryRunId
    ? historyOptions.find((r) => r.id === viewingHistoryRunId) ??
      (selectedRun?.id === viewingHistoryRunId ? selectedRun : null)
    : null;
  const historySelectLabel = viewingHistoryRunId
    ? selectedHistoryRun
      ? `${localizeRunStatus(locale, selectedHistoryRun.status)} · #${selectedHistoryRun.id.slice(-4)}`
      : `#${viewingHistoryRunId.slice(-4)}`
    : t('workflow.runbook.historyLiveEdit');

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col" data-testid="workflow-workspace">
      {/* Lightweight 44px Single-Row Unified Top Bar */}
      <div className="rh-pane-header flex-nowrap gap-2 px-3 py-1.5">
        {/* Left: Inline Workflow Title + Cron Switch + Save Status */}
        <div className="flex min-w-0 flex-1 items-center gap-1.5">
          {currentWorkflow && (
            <Input
              value={activeWorkflowTitle}
              readOnly={isViewingHistory || Boolean(currentWorkflow.isOfficial)}
              aria-label={isZh ? '流程名称' : 'Workflow name'}
              data-testid="wf-title-input"
              onChange={(e) => {
                if (isViewingHistory || currentWorkflow.isOfficial) return;
                updateActiveDraft({ ...currentWorkflow, name: e.target.value });
              }}
              className="h-7 max-w-[240px] min-w-[110px] border-transparent bg-transparent px-1.5 text-[13px] font-semibold text-[var(--rh-text-primary)] hover:border-[var(--rh-border-subtle)] focus-visible:border-[var(--rh-primary)] focus-visible:bg-[var(--rh-bg-surface)]"
            />
          )}

          {currentWorkflow && !currentWorkflow.isOfficial && !isViewingHistory && (
            <div className="hidden shrink-0 items-center gap-1.5 sm:flex">
              <Switch
                checked={Boolean(currentWorkflow.cronEnabled)}
                disabled={busyCronWorkflowId === currentWorkflow.id}
                aria-label={t('workflow.sidebar.cronOn')}
                data-testid="wf-header-cron-switch"
                onCheckedChange={(checked) =>
                  void handleToggleCron(
                    currentWorkflow,
                    checked,
                    currentWorkflow.cronExpr || '0 * * * *',
                  )
                }
              />
              {currentWorkflow.cronEnabled && (
                <Badge variant="primary" className="gap-1">
                  <ClockIcon className="h-2.5 w-2.5" />
                  {hasCjk(currentWorkflow.cronExpr || '') ? (
                    <span>{currentWorkflow.cronExpr}</span>
                  ) : (
                    <span className="mono">{currentWorkflow.cronExpr || '0 * * * *'}</span>
                  )}
                </Badge>
              )}
            </div>
          )}

          {isDirty ? (
            <Badge variant="warning" data-testid="wf-dirty-badge" className="shrink-0 gap-1">
              <span className="h-1.5 w-1.5 rounded-full bg-current" aria-hidden="true" />
              {t('workflow.status.unsaved')}
            </Badge>
          ) : justSaved ? (
            <Badge variant="success" data-testid="wf-saved-badge" className="shrink-0 gap-1">
              <CheckIcon className="h-3 w-3" />
              {t('workflow.status.saved')}
            </Badge>
          ) : null}
        </div>

        {/* Right: Single-Row Action Bar (History Dropdown + Logs Drawer + Topology + JSON + Save + Run + AI) */}
        <div className="flex shrink-0 flex-nowrap items-center gap-1">
          {/* Run History Snapshot Dropdown */}
          <Select
            value={viewingHistoryRunId ?? LIVE_EDIT_HISTORY_SENTINEL}
            onValueChange={(val) => void handleSelectHistory(val)}
          >
            <SelectTrigger
              aria-label={t('workflow.runbook.historyDropdownLabel')}
              data-testid="wf-history-select"
              className="h-7 w-auto max-w-[148px] shrink-0 gap-1 px-2 text-[11.5px]"
            >
              <span className="inline-flex min-w-0 items-center gap-1">
                <HistoryIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
                <SelectValue className="truncate">{historySelectLabel}</SelectValue>
              </span>
            </SelectTrigger>
            <SelectPopup>
              <SelectItem value={LIVE_EDIT_HISTORY_SENTINEL}>
                {t('workflow.runbook.historyLiveEdit')}
              </SelectItem>
              {historyOptions.map((r) => (
                <SelectItem key={r.id} value={r.id}>
                  {`${localizeRunStatus(locale, r.status)} · #${r.id.slice(-4)}`}
                </SelectItem>
              ))}
            </SelectPopup>
          </Select>

          {/* On-Demand Slide-Over Logs & Artifacts Drawer Button */}
          <Button
            type="button"
            size="xs"
            variant={artifactsDrawerOpen ? 'primary' : 'outline'}
            aria-label={t('workflow.runbook.drawerLogsBtn')}
            data-testid="wf-logs-drawer-btn"
            onClick={() => setArtifactsDrawerOpen((v) => !v)}
            className="gap-1"
          >
            <PackageCheckIcon className="h-3 w-3" />
            <span>{t('workflow.runbook.drawerLogsBtn')}</span>
            {selectedRun?.id && !hasCjk(selectedRun.id.slice(-4)) && (
              <span className="mono text-[10.5px] opacity-80">
                #{selectedRun.id.slice(-4)}
              </span>
            )}
            {hasPendingRunApproval && (
              <span className="h-1.5 w-1.5 rounded-full bg-[var(--rh-warning)]" aria-hidden="true" />
            )}
          </Button>

          {/* On-Demand Lazy Read-Only Topology Overview Button */}
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={!displayedWorkflow}
            aria-label={t('workflow.runbook.topologyBtn')}
            data-testid="wf-topology-btn"
            onClick={() => setTopologyOpen(true)}
            className="gap-1"
          >
            <NetworkIcon className="h-3 w-3" />
            <span className="hidden xl:inline">{t('workflow.runbook.topologyBtn')}</span>
          </Button>

          {/* JSON Import / Export Menu */}
          <Menu>
            <MenuTrigger
              render={
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  aria-label={t('workflow.runbook.jsonMenuBtn')}
                  data-testid="wf-json-menu-btn"
                  className="px-1.5"
                >
                  <FileJson2Icon className="h-3.5 w-3.5" />
                </Button>
              }
            />
            <MenuPopup align="end">
              <MenuItem
                data-testid="wf-export-json-btn"
                disabled={!currentWorkflow}
                onClick={handleExportWorkflowJson}
              >
                <DownloadIcon className="h-3.5 w-3.5" />
                <span>{t('workflow.runbook.exportJsonBtn')}</span>
              </MenuItem>
              <MenuItem
                data-testid="wf-import-json-btn"
                onClick={() => {
                  setImportJsonError('');
                  setImportJsonOpen(true);
                }}
              >
                <UploadIcon className="h-3.5 w-3.5" />
                <span>{t('workflow.runbook.importJsonBtn')}</span>
              </MenuItem>
            </MenuPopup>
          </Menu>

          {/* Save */}
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={saving || !currentWorkflow || isViewingHistory}
            aria-label={t('workflow.action.saveWorkflow')}
            data-testid="wf-save-btn"
            onClick={() => void handleSaveWorkflow()}
          >
            {saving ? (
              <Loader2 className="h-3 w-3 animate-spin" />
            ) : (
              <SaveIcon className="h-3 w-3" />
            )}
            <span>{saving ? t('workflow.status.saving') : t('workflow.action.saveWorkflow')}</span>
          </Button>

          {/* Run Workflow */}
          <Button
            type="button"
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
            <span>
              {launchingRun ? t('workflow.status.running') : t('workflow.action.launchRun')}
            </span>
          </Button>

          {/* Ask AI to Generate / Edit */}
          <Button
            type="button"
            size="xs"
            variant="agent"
            aria-label={t('workflow.action.askAgentGenerate')}
            data-testid="wf-ask-agent-btn"
            onClick={() =>
              onAskAgent({
                hostIds: selectedHostIds,
                prompt: t('workflow.prompt.askAgentGenerate'),
                workflowId: currentWorkflow?.id,
                workflowName: activeWorkflowTitle || undefined,
              })
            }
          >
            <BotIcon className="h-3 w-3" />
            <span className="hidden lg:inline">{t('workflow.action.askAgentGenerate')}</span>
          </Button>
        </div>
      </div>

      {/* Historical Snapshot Read-Only Banner */}
      {isViewingHistory && selectedRun && (
        <div
          className="rh-banner border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]"
          data-testid="workflow-history-banner"
        >
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant={runStatusBadgeVariant(selectedRun.status)}>
              {localizeRunStatus(locale, selectedRun.status)}
            </Badge>
            <span className="text-[12px] font-medium text-[var(--rh-text-primary)]">
              {t('workflow.runbook.historyViewingBanner')}
            </span>
            {!hasCjk(selectedRun.id) && (
              <code className="mono text-[11px] text-[var(--rh-text-muted)]">{selectedRun.id}</code>
            )}
          </div>
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid="wf-back-to-edit-btn"
            onClick={() => {
              historyReqSeqRef.current += 1;
              setViewingHistoryRunId(null);
            }}
            className="gap-1"
          >
            <RotateCcwIcon className="h-3 w-3" />
            <span>{t('workflow.runbook.backToEditBtn')}</span>
          </Button>
        </div>
      )}

      {/* Agent Hot-Preview Draft Banner */}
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
              type="button"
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
              type="button"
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

      {/* Transient Success Notice Banner */}
      {noticeMsg && (
        <div className="px-3 pt-2">
          <Alert variant="success" data-testid="workflow-notice-alert">
            <span>{noticeMsg}</span>
            <Button
              type="button"
              size="xs"
              variant="ghost"
              aria-label={t('core.agent.capsModal.close')}
              onClick={() => setNoticeMsg('')}
            >
              <XIcon className="h-3 w-3" />
            </Button>
          </Alert>
        </div>
      )}

      {/* Error Banner */}
      {errorMsg && (
        <div className="px-3 pt-2">
          <Alert variant="danger" data-testid="workflow-error-alert">
            <span>{errorMsg}</span>
            <Button
              type="button"
              size="xs"
              variant="ghost"
              aria-label={t('core.agent.capsModal.close')}
              onClick={() => setErrorMsg('')}
            >
              <XIcon className="h-3 w-3" />
            </Button>
          </Alert>
        </div>
      )}

      {/* Main 4-in-1 Live Runbook Body: Collapsible Sidebar + Central Vertical Runbook + Slide-Over Artifacts Drawer */}
      <div className="flex min-h-0 min-w-0 flex-1 overflow-hidden">
        <WorkflowSidebar
          locale={locale}
          workflows={workflows}
          templates={templates}
          runs={runs}
          selectedWorkflowId={currentWorkflow?.id ?? ''}
          collapsed={sidebarCollapsed}
          onToggleCollapse={() => setSidebarCollapsed((v) => !v)}
          cloningTemplateId={cloningTemplateId}
          busyCronWorkflowId={busyCronWorkflowId}
          deletingWorkflowId={deletingWorkflowId}
          onSelectWorkflow={selectWorkflowForEditing}
          onCreateBlank={handleCreateBlankWorkflow}
          onCloneTemplate={handleCloneTemplate}
          onDuplicateWorkflow={handleDuplicateWorkflow}
          onToggleCron={handleToggleCron}
          onDeleteWorkflow={handleDeleteWorkflow}
        />

        {displayedWorkflow && (
          <RunbookFlowView
            locale={locale}
            workflow={displayedWorkflow}
            blocks={blocks}
            customNodes={customNodes}
            allWorkflows={workflows}
            templates={templates}
            hosts={hosts}
            connectors={connectors}
            providers={providers}
            readOnly={isViewingHistory}
            selectedNodeId={selectedNodeId}
            expandedNodeIds={expandedNodeIds}
            selectedRun={
          selectedRun && displayedWorkflow && selectedRun.workflowId === displayedWorkflow.id
            ? selectedRun
            : null
        }
            stepTestResults={stepTestResults}
            testingNodeId={testingNodeId}
            liveStepLogs={liveStepLogs}
            validationIssues={validationIssues}
            resolvingApproval={resolvingApproval}
            cloningTemplateId={cloningTemplateId}
            onToggleExpand={handleToggleExpand}
            onExpandAll={handleExpandAll}
            onCollapseAll={handleCollapseAll}
            onFocusNode={(nid) => setSelectedNodeId(nid)}
            onInsertNode={handleInsertNode}
            onInsertRetryLoop={handleInsertRetryLoop}
            onUpdateNode={handleUpdateNode}
            onDeleteNode={handleDeleteNode}
            onDuplicateNode={handleDuplicateNode}
            onReorderStep={handleReorderStep}
            onMoveStepToIndex={handleMoveStepToIndex}
            onExtractSubflow={handleExtractSubflow}
            onTestStep={handleTestStep}
            onClearTestResult={(nid) =>
              setStepTestResults((prev) => {
                const copy = { ...prev };
                delete copy[nid];
                return copy;
              })
            }
            onRejectStepApproval={handleRejectStepApproval}
            onResolveRunApproval={handleResolveApproval}
            onSaveAsFavorite={handleSaveAsFavorite}
            onDeleteFavorite={handleDeleteFavorite}
            onResetOfficialDefault={handleResetOfficialDefault}
            onInspectLocalPath={(path, isDir) => WorkflowApi.inspectLocalScriptMeta(path, isDir)}
            onPickLocalPath={(mode) => WorkflowApi.pickLocalScriptPath(mode)}
            onDropLocalPath={handleDropLocalPath}
            onRerunFromNode={
              selectedRun
                ? (nid) => void handleRerunFromNode(selectedRun, nid)
                : undefined
            }
            onAskAgentRescue={handleOpenAgentRescue}
            onAskAgentGenerate={(prompt) =>
              onAskAgent({
                hostIds: selectedHostIds,
                prompt,
                workflowId: currentWorkflow?.id,
                workflowName: activeWorkflowTitle || undefined,
              })
            }
            onCloneTemplate={handleCloneTemplate}
          />
        )}

        {/* On-Demand Slide-Over Full Logs & Artifacts Drawer */}
        {artifactsDrawerOpen && (
          <aside
            data-testid="workflow-artifacts-drawer"
            className="flex w-[380px] shrink-0 flex-col border-l border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]"
          >
            <div className="flex items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-3 py-2">
              <div className="flex min-w-0 items-center gap-1.5">
                <PackageCheckIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                <span className="truncate text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                  {t('workflow.runbook.drawerLogsTitle')}
                </span>
              </div>
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('core.agent.capsModal.close')}
                data-testid="wf-artifacts-drawer-close-btn"
                onClick={() => setArtifactsDrawerOpen(false)}
                className="h-6 w-6"
              >
                <XIcon className="h-3.5 w-3.5" />
              </Button>
            </div>
            <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
              <WorkflowArtifactsPanel
                locale={locale}
                run={selectedRun}
                liveLogChunks={selectedRun ? (liveStepLogs[selectedRun.id] ?? []) : []}
                batchRuns={batchRuns}
                hosts={hosts}
                resolvingApproval={resolvingApproval}
                rerunningNodeId={rerunningNodeId}
                onSelectRun={(r) => setSelectedRun(r)}
                onSelectNode={(nid) => {
                  setSelectedNodeId(nid);
                  setExpandedNodeIds(new Set([nid]));
                }}
                onResolveApproval={handleResolveApproval}
                onRerunFromNode={(run, nid) => void handleRerunFromNode(run, nid)}
                onOpenAgentRescue={handleOpenAgentRescue}
              />
            </div>
          </aside>
        )}
      </div>

      {/* On-Demand Lazy Read-Only Topology Overview Modal (0 xyflow/elk cost until opened!) */}
      <TopologyOverviewModal
        open={topologyOpen}
        locale={locale}
        workflow={displayedWorkflow}
        blocks={blocks}
        customNodes={customNodes}
        hosts={hosts}
        selectedNodeId={selectedNodeId}
        selectedRun={
          selectedRun && displayedWorkflow && selectedRun.workflowId === displayedWorkflow.id
            ? selectedRun
            : null
        }
        validationIssues={validationIssues}
        onOpenChange={setTopologyOpen}
        onJumpToNode={(nid) => {
          setSelectedNodeId(nid);
          setExpandedNodeIds(new Set([nid]));
        }}
        onRerunFromNode={(run, nid) => void handleRerunFromNode(run, nid)}
        onOpenAgentRescue={handleOpenAgentRescue}
      />

      {/* Single & Multi-Set Batch Launch Modal */}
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

      {/* Workflow JSON Import Dialog */}
      <Dialog open={importJsonOpen} onOpenChange={setImportJsonOpen}>
        <DialogPopup
          className="max-w-[560px]"
          closeLabel={t('core.agent.capsModal.close')}
          data-testid="wf-import-json-dialog"
        >
          <DialogHeader>
            <DialogTitle>{t('workflow.runbook.importJsonBtn')}</DialogTitle>
            <DialogDescription>
              {isZh
                ? '粘贴之前导出的 RouteHelm 流程 JSON 定义，校验通过后自动保存并打开。'
                : 'Paste an exported RouteHelm workflow JSON definition to validate, save, and open.'}
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-2 p-4">
            <Textarea
              rows={9}
              value={importJsonDraft}
              onChange={(e) => {
                setImportJsonDraft(e.target.value);
                setImportJsonError('');
              }}
              placeholder='{"name":"My Runbook","nodes":[...],"edges":[...]}'
              data-testid="wf-import-json-textarea"
              className="text-[11.5px]"
            />
            {importJsonError && (
              <Alert variant="danger" data-testid="wf-import-json-error">
                <span>{importJsonError}</span>
              </Alert>
            )}
          </div>
          <DialogFooter>
            <Button
              type="button"
              size="xs"
              variant="outline"
              onClick={() => setImportJsonOpen(false)}
            >
              {t('core.confirm.cancel')}
            </Button>
            <Button
              type="button"
              size="xs"
              variant="primary"
              disabled={!importJsonDraft.trim()}
              data-testid="wf-import-json-confirm-btn"
              onClick={() => void handleConfirmImportJson()}
            >
              {t('workflow.runbook.importJsonBtn')}
            </Button>
          </DialogFooter>
        </DialogPopup>
      </Dialog>
    </div>
  );
}
