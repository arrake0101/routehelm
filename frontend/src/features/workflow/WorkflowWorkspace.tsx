import {
  AlertTriangleIcon,
  BotIcon,
  CheckIcon,
  ClockIcon,
  DownloadIcon,
  EllipsisIcon,
  HistoryIcon,
  Loader2,
  NetworkIcon,
  PackageCheckIcon,
  PlayIcon,
  PlusIcon,
  RotateCcwIcon,
  SaveIcon,
  ServerIcon,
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
  Checkbox,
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
  MenuSeparator,
  MenuTrigger,
  Popover,
  PopoverPopup,
  PopoverTrigger,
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
import { formatHostPort } from '@/lib/host-format';
import { hasCjk, translate } from '@/lib/i18n';
import type { ConnectorConfig } from '@/lib/settings-schema';
import { validateWorkflowClient } from '@/lib/workflow-standalone';
import {
  normalizeCustomNodeDef,
  normalizeStepExecutionPlan,
  normalizeTestStepResult,
  normalizeWorkflowDefinition,
  type BlockMeta,
  type CustomNodeDef,
  type LocalScriptMeta,
  type OfficialTemplateMeta,
  type ResolveApprovalRequest,
  type RunDetail,
  type ScriptInterpreter,
  type StepExecutionPlan,
  type StepLogStreamChunk,
  type TestStepResult,
  type ValidationIssue,
  type WorkflowAgentHandoffPayload,
  type WorkflowArtifact,
  type WorkflowDefinition,
  type WorkflowNode,
  type WorkflowSeed,
} from '@/lib/workflow-types';
import { NewPlaybookModal } from './NewPlaybookModal';
import {
  bindPlaybookDefaultHosts,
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
  localizeWorkflowText,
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

const LIVE_EDIT_HISTORY_SENTINEL = '__routehelm_live_edit__';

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
    targetHostIds: wf.targetHostIds ?? [],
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

function routeModeLabel(locale: string, mode?: string): string {
  switch ((mode || 'system').toLowerCase()) {
    case 'proxy':
      return translate(locale, 'workflow.hostsBar.routeProxy');
    case 'jump_host':
    case 'jump':
      return translate(locale, 'workflow.hostsBar.routeJump');
    case 'direct_nic':
      return translate(locale, 'workflow.hostsBar.routeDirectNic');
    default:
      return translate(locale, 'workflow.hostsBar.routeSystem');
  }
}

const BUILTIN_PLAN_LINE_EN: Record<string, string> = {
  '隔离快测未达标，请结合上游画像、IP 质量与部署日志给出端口或协议调优建议。':
    'Isolated speedtest missed target. Review upstream system profile, IP quality, and deploy logs to propose port or protocol tuning.',
  '请诊断以下日志中的核心错误并给出安全修复建议：':
    'Diagnose root errors from the following logs and propose safe remediation steps:',
};

function localizePlanPreviewLine(line: string, locale: string): string {
  const trimmed = line.trim();
  if (!trimmed || isZhLocale(locale) || !hasCjk(trimmed)) return line;

  const direct = localizeWorkflowText(trimmed, locale);
  if (direct !== trimmed && !hasCjk(direct)) return direct;

  const stripped = trimmed.replace(/[。.]$/, '');
  const strippedHit = localizeWorkflowText(stripped, locale);
  if (strippedHit !== stripped && !hasCjk(strippedHit)) return strippedHit;

  if (BUILTIN_PLAN_LINE_EN[trimmed]) return BUILTIN_PLAN_LINE_EN[trimmed];
  if (BUILTIN_PLAN_LINE_EN[`${stripped}。`]) return BUILTIN_PLAN_LINE_EN[`${stripped}。`];

  const diagMatch = trimmed.match(/^AI\s*诊断建议[：:]\s*(.*?)(?:[。.]?\s*确认后将执行远端修复[。.]?)?$/);
  if (diagMatch) {
    const inner = diagMatch[1]?.trim() || '{{steps.ai_diag_04.output.summary}}';
    return `AI Diagnosis: ${inner}. Confirm to execute remote remediation.`;
  }

  const artMatch = trimmed.match(/^\[([a-z0-9_]+)\]\s+([^:]+):(.*)$/i);
  if (artMatch) {
    const [, kind, title, rest] = artMatch;
    const locTitle = localizeWorkflowText(title.trim(), locale);
    return `[${kind}] ${locTitle}:${rest}`;
  }

  return line;
}

function localizeStepPlanForLocale(plan: StepExecutionPlan, locale: string): StepExecutionPlan {
  if (isZhLocale(locale)) return plan;
  const actionSummary = plan.actionSummary
    ? localizeWorkflowText(plan.actionSummary, locale)
    : plan.actionSummary;
  const shouldLocalizeLines =
    plan.exactContent &&
    hasCjk(plan.exactContent) &&
    (plan.exactContentKind === 'approval' ||
      plan.exactContentKind === 'ai_prompt' ||
      plan.exactContentKind === 'local_action');
  const exactContent = shouldLocalizeLines
    ? plan.exactContent
        .split('\n')
        .map((line) => localizePlanPreviewLine(line, locale))
        .join('\n')
    : plan.exactContent;
  return {
    ...plan,
    actionSummary,
    exactContent,
  };
}

/**
 * Wave 24 Clean-Slate 2-Column Transparent Ops Playbook Workspace.
 * - Left: ultra-clean collapsible 220px `WorkflowSidebar` (+ New opens `NewPlaybookModal`).
 * - Top: crisp single-row 44px bar (Title | History | Save | Run | AI Assist | More Menu).
 * - Host-First Bar (`playbook-hosts-bar`): prominent real bound host chips with IP/route & instant switcher.
 * - Main: spacious single-column `RunbookFlowView` fed by live batched `WorkflowApi.previewWorkflowPlan`.
 * - Zero static `@xyflow/react` / `elkjs` imports (`TopologyOverviewModal` remains strictly lazy).
 */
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

  // Primary 2-column authoring + history snapshot state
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

  // Live transparent execution plans (batched via previewWorkflowPlan, 0 N+1)
  const [plansByNodeId, setPlansByNodeId] = useState<Record<string, StepExecutionPlan>>({});
  const [plansLoading, setPlansLoading] = useState(false);

  // Host picker popover + New Playbook modal + Schedule dialog
  const [hostPickerOpen, setHostPickerOpen] = useState(false);
  const [newPlaybookOpen, setNewPlaybookOpen] = useState(false);
  const [scheduleDialogOpen, setScheduleDialogOpen] = useState(false);
  const [scheduleCronExprDraft, setScheduleCronExprDraft] = useState('0 * * * *');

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

  // In-flight busy guards & race epochs (#470)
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

  const workflowSwitchEpochRef = useRef(0);
  const activeWorkflowIdRef = useRef('');
  const testStepReqSeqRef = useRef(0);
  const historyReqSeqRef = useRef(0);
  const planReqSeqRef = useRef(0);

  const blocksRef = useRef(blocks);
  blocksRef.current = blocks;
  const templatesRef = useRef(templates);
  templatesRef.current = templates;
  const hostsRef = useRef(hosts);
  hostsRef.current = hosts;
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

  /** Ensure an opened workflow without targetHostIds binds cleanly to the first available real host. */
  const applyAutoDefaultHost = useCallback((wf: WorkflowDefinition, availHosts: HostRecord[]): WorkflowDefinition => {
    const normalized = normalizeWorkflowDefinition(wf);
    if ((normalized.targetHostIds ?? []).length > 0 || availHosts.length === 0) {
      return normalized;
    }
    return bindPlaybookDefaultHosts(normalized, [availHosts[0].id]);
  }, []);

  const selectWorkflowForEditing = useCallback(
    (wf: WorkflowDefinition) => {
      const bound = applyAutoDefaultHost(wf, hostsRef.current);
      workflowSwitchEpochRef.current += 1;
      testStepReqSeqRef.current += 1;
      testStepLockRef.current = false;
      historyReqSeqRef.current += 1;
      activeWorkflowIdRef.current = bound.id;
      setTestingNodeId(null);
      setActiveWorkflow(bound);
      markCleanWorkflow(bound);
      setViewingHistoryRunId(null);
      const matchedRun = runsRef.current.find((r) => r.workflowId === bound.id) ?? null;
      setSelectedRun(matchedRun);
      setBatchRuns(matchedRun ? [matchedRun] : []);
      setStepTestResults({});
      setExpandedNodeIds(new Set());
      setSelectedNodeId(bound.nodes[0]?.id ?? '');
      setValidationIssues([]);
      setErrorMsg('');
      setDraftBackup(null);
      setDraftBannerText('');
      if ((bound.targetHostIds ?? []).length > 0) {
        setSelectedHostIds(bound.targetHostIds ?? []);
      }
    },
    [applyAutoDefaultHost, markCleanWorkflow],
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
      hostsRef.current = hList;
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

      const rawInitial = normalizedWfs[0] ?? tpls[0]?.definition ?? null;
      const initialWorkflow = rawInitial ? applyAutoDefaultHost(rawInitial, hList) : null;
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
        if (prev) {
          // If prev loaded before hosts arrived and has no targetHostIds yet, auto-bind cleanly without marking dirty
          if ((prev.targetHostIds ?? []).length === 0 && hList.length > 0) {
            const boundPrev = bindPlaybookDefaultHosts(prev, [hList[0].id]);
            setSavedBaseline((sb) =>
              sb && sb.id === boundPrev.id ? { id: boundPrev.id, sig: workflowSignature(boundPrev) } : sb,
            );
            return boundPrev;
          }
          return prev;
        }
        if (initialWorkflow) {
          setSavedBaseline({ id: initialWorkflow.id, sig: workflowSignature(initialWorkflow) });
        }
        return initialWorkflow;
      });
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  }, [applyAutoDefaultHost]);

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
          const targetHostIds =
            seed.hostIds && seed.hostIds.length > 0
              ? seed.hostIds
              : selectedHostIdsRef.current.length > 0
                ? selectedHostIdsRef.current
                : hostsRef.current.slice(0, 1).map((h) => h.id);
          const rawCloned = await WorkflowApi.cloneTemplate(
            seed.templateId,
            customName,
            targetHostIds,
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
        const boundTarget =
          hostIds.length > 0 ? bindPlaybookDefaultHosts(targetWf, hostIds) : targetWf;
        selectWorkflowForEditing(boundTarget);
        setLaunchTargetWorkflow(boundTarget);
        setLaunchModalOpen(true);
      }
      onClearPrefilledLaunchRef.current?.();
    })();

    return () => {
      cancelled = true;
    };
  }, [prefilledLaunch, selectWorkflowForEditing]);

  // Apply Agent hot-preview draft event directly into the transparent playbook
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
        ...(Array.isArray(payload.targetHostIds)
          ? { targetHostIds: payload.targetHostIds as string[] }
          : {}),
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

  const boundHostIds = useMemo(
    () => (displayedWorkflow?.targetHostIds ?? []).filter((id) => id.trim().length > 0),
    [displayedWorkflow?.targetHostIds],
  );

  const boundHosts = useMemo(() => {
    const byId = new Map(hosts.map((h) => [h.id, h]));
    return boundHostIds.map((id) => ({
      id,
      record: byId.get(id) ?? null,
    }));
  }, [boundHostIds, hosts]);

  // Live batched WorkflowApi.previewWorkflowPlan effect (0 N+1, race-safe via planReqSeqRef)
  const planTriggerSig = useMemo(() => {
    if (!displayedWorkflow) return '';
    const testOutputSig = Object.entries(stepTestResults)
      .filter(([, r]) => r.output && Object.keys(r.output).length > 0)
      .map(([nid, r]) => `${nid}:${JSON.stringify(r.output)}`)
      .join('|');
    const hostsSig = hosts.map((h) => `${h.id}:${h.host}:${h.port}:${h.sshRouteMode ?? ''}`).join(',');
    return `${displayedWorkflow.id}|${workflowSignature(displayedWorkflow)}|${locale}|${hostsSig}|${testOutputSig}`;
  }, [displayedWorkflow, locale, hosts, stepTestResults]);

  useEffect(() => {
    if (!displayedWorkflow || displayedWorkflow.nodes.length === 0) {
      setPlansByNodeId({});
      setPlansLoading(false);
      return;
    }
    let cancelled = false;
    const reqSeq = ++planReqSeqRef.current;

    const priorStepOutputs: Record<string, Record<string, unknown>> = {};
    const matchedRun =
      selectedRunRef.current && selectedRunRef.current.workflowId === displayedWorkflow.id
        ? selectedRunRef.current
        : null;
    for (const st of matchedRun?.steps ?? []) {
      if (st.nodeId && st.output && Object.keys(st.output).length > 0) {
        priorStepOutputs[st.nodeId] = st.output;
      }
    }
    for (const [nid, res] of Object.entries(stepTestResults)) {
      if (res.output && Object.keys(res.output).length > 0) {
        priorStepOutputs[nid] = res.output;
      }
    }

    const firstHostId = (displayedWorkflow.targetHostIds ?? [])[0] || hosts[0]?.id || '';
    const inputs: Record<string, unknown> = {
      ...(firstHostId ? { targetHostId: firstHostId } : {}),
      hostIds:
        (displayedWorkflow.targetHostIds ?? []).length > 0
          ? displayedWorkflow.targetHostIds
          : firstHostId
            ? [firstHostId]
            : [],
    };

    const runPreview = async () => {
      setPlansLoading(true);
      try {
        const rawMap = await WorkflowApi.previewWorkflowPlan({
          workflow: displayedWorkflow,
          inputs,
          priorStepOutputs,
          locale,
        });
        if (cancelled || reqSeq !== planReqSeqRef.current) return;
        const normalizedMap: Record<string, StepExecutionPlan> = {};
        if (rawMap && typeof rawMap === 'object') {
          for (const [nid, plan] of Object.entries(rawMap)) {
            normalizedMap[nid] = localizeStepPlanForLocale(
              normalizeStepExecutionPlan(plan),
              locale,
            );
          }
        }
        setPlansByNodeId(normalizedMap);
      } catch {
        // Keep last known preview plans cleanly on transient errors
      } finally {
        if (!cancelled && reqSeq === planReqSeqRef.current) {
          setPlansLoading(false);
        }
      }
    };

    const timer = window.setTimeout(() => {
      void runPreview();
    }, 60);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [planTriggerSig, displayedWorkflow, hosts, locale, stepTestResults]);

  const isDirty = useMemo(() => {
    if (!currentWorkflow || !savedBaseline) return false;
    if (savedBaseline.id !== currentWorkflow.id) return false;
    return workflowSignature(currentWorkflow) !== savedBaseline.sig;
  }, [currentWorkflow, savedBaseline]);

  const historyOptions = useMemo(() => {
    const wfId = currentWorkflow?.id;
    const filtered = wfId ? runs.filter((r) => !r.workflowId || r.workflowId === wfId) : runs;
    const list = filtered.length > 0 ? filtered : runs.slice(0, 10);
    if (selectedRun && !list.some((r) => r.id === selectedRun.id)) {
      return [selectedRun, ...list];
    }
    return list;
  }, [runs, currentWorkflow?.id, selectedRun]);

  // --- Host-First Binding Mutations ---

  const handleSetBoundHostIds = (nextIds: string[]) => {
    if (!currentWorkflow || isViewingHistory) return;
    const nextWf = bindPlaybookDefaultHosts(currentWorkflow, nextIds);
    updateActiveDraft(nextWf);
    setSelectedHostIds(nextIds);
  };

  const handleToggleBoundHost = (hostId: string) => {
    if (!currentWorkflow || isViewingHistory) return;
    const cur = currentWorkflow.targetHostIds ?? [];
    const next = cur.includes(hostId) ? cur.filter((id) => id !== hostId) : [...cur, hostId];
    handleSetBoundHostIds(next);
  };

  // --- Workflow Lifecycle Actions ---

  const handleCreateBlankWorkflow = (hostIds?: string[]) => {
    const now = new Date().toISOString();
    const initialHostIds =
      hostIds !== undefined
        ? hostIds
        : selectedHostIds.length > 0
          ? selectedHostIds
          : hosts.slice(0, 1).map((h) => h.id);
    const blank = normalizeWorkflowDefinition({
      id: `wf_${Date.now().toString(16)}_${Math.random().toString(16).slice(2, 5)}`,
      version: 2,
      name: isZh ? '新建运维剧本' : 'New Ops Playbook',
      description: '',
      isOfficial: false,
      targetHostIds: initialHostIds,
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      inputsSchema: [],
      nodes: [
        {
          id: 'trigger_form_01',
          type: 'trigger.form',
          label: isZh ? '手动启动' : 'Manual Launch',
          target: 'memory',
          position: { x: 48, y: 40 },
          config: { inputsSchema: [] },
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
    if (initialHostIds.length > 0) {
      setSelectedHostIds(initialHostIds);
    }
  };

  const handleCloneTemplate = async (tpl: OfficialTemplateMeta, explicitHostIds?: string[]) => {
    if (cloningLockRef.current) return;
    cloningLockRef.current = true;
    setCloningTemplateId(tpl.id);
    setErrorMsg('');
    try {
      const customName = isZh ? tpl.nameZh : tpl.nameEn;
      const targetIds =
        explicitHostIds !== undefined
          ? explicitHostIds
          : boundHostIds.length > 0
            ? boundHostIds
            : hosts.slice(0, 1).map((h) => h.id);
      const rawCloned = await WorkflowApi.cloneTemplate(tpl.id, customName, targetIds);
      const localized = await localizeAndPersistClone(rawCloned);
      const boundCloned =
        targetIds.length > 0 ? bindPlaybookDefaultHosts(localized, targetIds) : localized;
      setWorkflows((prev) => [boundCloned, ...prev.filter((w) => w.id !== boundCloned.id)]);
      selectWorkflowForEditing(boundCloned);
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
          target.targetHostIds ?? selectedHostIds,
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
    setLaunchDefaultHostIds(
      (target.targetHostIds ?? []).length > 0 ? (target.targetHostIds ?? []) : null,
    );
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
      const effectiveRunHostIds =
        hostIds.length > 0 ? hostIds : (target.targetHostIds ?? selectedHostIds);
      const run = normalizeRun(
        await WorkflowApi.runWorkflow({
          workflowId: target.id,
          inputs,
          hostIds: effectiveRunHostIds,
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

  // --- Playbook Structural Mutations ---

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
    const switchEpoch = workflowSwitchEpochRef.current;
    const originWfId = currentWorkflow.id;
    setErrorMsg('');
    try {
      const { subflowDef, parentWorkflow, callNode } = extractToSubflow(
        currentWorkflow,
        targetNodeId,
        { locale },
      );
      const savedSubflow = await WorkflowApi.saveWorkflow(subflowDef);
      setWorkflows((prev) => [savedSubflow, ...prev.filter((w) => w.id !== savedSubflow.id)]);
      if (switchEpoch !== workflowSwitchEpochRef.current || activeWorkflowIdRef.current !== originWfId) {
        return;
      }
      updateActiveDraft(parentWorkflow);
      setSelectedNodeId(callNode.id);
      setExpandedNodeIds(new Set([callNode.id]));
      showTransientNotice(t('workflow.runbook.extractSubflowSuccess'));
    } catch (e) {
      if (switchEpoch === workflowSwitchEpochRef.current) {
        setErrorMsg(e instanceof Error ? e.message : String(e));
      }
    }
  };

  const handleDropLocalPath = async (localPath: string, location: RunbookInsertLocation) => {
    if (!currentWorkflow || !localPath.trim()) return;
    const switchEpoch = workflowSwitchEpochRef.current;
    const originWfId = currentWorkflow.id;
    const existingIds = new Set(currentWorkflow.nodes.map((n) => n.id));
    let meta: LocalScriptMeta | null = null;
    try {
      meta = await WorkflowApi.inspectLocalScriptMeta(localPath.trim(), false);
    } catch {
      meta = null;
    }
    if (switchEpoch !== workflowSwitchEpochRef.current || activeWorkflowIdRef.current !== originWfId) {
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
    if (!currentWorkflow || testStepLockRef.current) return;
    const switchEpoch = workflowSwitchEpochRef.current;
    const reqSeq = ++testStepReqSeqRef.current;
    const originWfId = currentWorkflow.id;
    testStepLockRef.current = true;
    setTestingNodeId(node.id);
    setErrorMsg('');
    try {
      const priorStepOutputs: Record<string, Record<string, unknown>> = {};
      const matchedRun =
        selectedRun && selectedRun.workflowId === originWfId ? selectedRun : null;
      for (const st of matchedRun?.steps ?? []) {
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
        opts?.targetHostId ||
        node.hostId?.trim() ||
        boundHostIds[0] ||
        selectedHostIds[0] ||
        hosts[0]?.id ||
        undefined;

      const rawResult = await WorkflowApi.testStep({
        workflowId: originWfId,
        node,
        targetHostId,
        inputs: {
          ...(targetHostId ? { targetHostId } : {}),
          hostIds:
            boundHostIds.length > 0
              ? boundHostIds
              : selectedHostIds.length > 0
                ? selectedHostIds
                : targetHostId
                  ? [targetHostId]
                  : [],
        },
        priorStepOutputs,
        confirmed: Boolean(opts?.confirmed),
        approvalId: opts?.approvalId,
        tweakValues: opts?.tweakValues,
      });
      if (
        switchEpoch !== workflowSwitchEpochRef.current ||
        reqSeq !== testStepReqSeqRef.current ||
        activeWorkflowIdRef.current !== originWfId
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
        switchEpoch !== workflowSwitchEpochRef.current ||
        reqSeq !== testStepReqSeqRef.current ||
        activeWorkflowIdRef.current !== originWfId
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
      if (reqSeq === testStepReqSeqRef.current) {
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
    if (!officialId) return;
    const switchEpoch = workflowSwitchEpochRef.current;
    const originWfId = activeWorkflowIdRef.current;
    setErrorMsg('');
    try {
      const pristine = normalizeCustomNodeDef(
        await WorkflowApi.getOfficialCustomNodeDefault(officialId),
      );
      if (switchEpoch !== workflowSwitchEpochRef.current || activeWorkflowIdRef.current !== originWfId) {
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
      if (switchEpoch === workflowSwitchEpochRef.current) {
        setErrorMsg(e instanceof Error ? e.message : String(e));
      }
    }
  };

  // --- History Snapshot & JSON Import/Export ---

  const handleSelectHistory = async (val: string | null) => {
    const reqSeq = ++historyReqSeqRef.current;
    const switchEpoch = workflowSwitchEpochRef.current;
    if (!val || val === LIVE_EDIT_HISTORY_SENTINEL) {
      setViewingHistoryRunId(null);
      return;
    }
    setViewingHistoryRunId(val);
    const localHit = runs.find((r) => r.id === val);
    if (localHit) {
      setSelectedRun(localHit);
      setBatchRuns([localHit]);
    }
    try {
      const fresh = normalizeRun(await WorkflowApi.getRunDetail(val));
      if (reqSeq !== historyReqSeqRef.current || switchEpoch !== workflowSwitchEpochRef.current) {
        return;
      }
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
      hostIds: payload.hostId ? [payload.hostId] : boundHostIds.length > 0 ? boundHostIds : selectedHostIds,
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
  const matchingDisplayedRun =
    selectedRun && displayedWorkflow && selectedRun.workflowId === displayedWorkflow.id
      ? selectedRun
      : null;
  const hasPendingRunApproval = matchingDisplayedRun?.pendingApproval?.status === 'pending';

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
      {/* Ultra-Clean Single-Row 44px Top Bar: Title | History | Save | Run | AI Assist | More */}
      <div className="rh-pane-header flex-nowrap gap-2 px-3 py-1.5">
        <div className="flex min-w-0 flex-1 items-center gap-2">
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
              className="h-7 max-w-[300px] min-w-[120px] border-transparent bg-transparent px-1.5 text-[13.5px] font-semibold text-[var(--rh-text-primary)] hover:border-[var(--rh-border-subtle)] focus-visible:border-[var(--rh-primary)] focus-visible:bg-[var(--rh-bg-surface)]"
            />
          )}

          {currentWorkflow?.cronEnabled && !isViewingHistory && (
            <Badge variant="primary" className="hidden shrink-0 gap-1 md:inline-flex">
              <ClockIcon className="h-2.5 w-2.5" />
              {hasCjk(currentWorkflow.cronExpr || '') ? (
                <span>{currentWorkflow.cronExpr}</span>
              ) : (
                <span className="mono">{currentWorkflow.cronExpr || '0 * * * *'}</span>
              )}
            </Badge>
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

        <div className="flex shrink-0 flex-nowrap items-center gap-1.5">
          {/* 1. History Dropdown */}
          <Select
            value={viewingHistoryRunId ?? LIVE_EDIT_HISTORY_SENTINEL}
            onValueChange={(val) => void handleSelectHistory(val)}
          >
            <SelectTrigger
              aria-label={t('workflow.runbook.historyDropdownLabel')}
              data-testid="wf-history-select"
              className="h-7 w-auto max-w-[156px] shrink-0 gap-1 px-2 text-[11.5px]"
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

          {/* 2. Save */}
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

          {/* 3. Run */}
          <Button
            type="button"
            size="xs"
            variant="primary"
            disabled={launchingRun || !currentWorkflow}
            aria-label={t('workflow.topbar.runPlaybook')}
            data-testid="wf-run-canary-btn"
            onClick={() => openLaunchModal()}
          >
            {launchingRun ? (
              <Loader2 className="h-3 w-3 animate-spin" />
            ) : (
              <PlayIcon className="h-3 w-3" />
            )}
            <span>
              {launchingRun ? t('workflow.status.running') : t('workflow.topbar.runPlaybook')}
            </span>
          </Button>

          {/* 4. AI Assist */}
          <Button
            type="button"
            size="xs"
            variant="agent"
            aria-label={t('workflow.topbar.aiAssist')}
            data-testid="wf-ask-agent-btn"
            onClick={() =>
              onAskAgent({
                hostIds: boundHostIds.length > 0 ? boundHostIds : selectedHostIds,
                prompt: t('workflow.prompt.askAgentGenerate'),
                workflowId: currentWorkflow?.id,
                workflowName: activeWorkflowTitle || undefined,
              })
            }
          >
            <BotIcon className="h-3 w-3" />
            <span>{t('workflow.topbar.aiAssist')}</span>
          </Button>

          {/* 5. Compact More Overflow Menu (Topology, Logs/Artifacts Drawer, Schedule, JSON Import/Export) */}
          <Menu>
            <MenuTrigger
              render={
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  aria-label={t('workflow.topbar.moreActions')}
                  data-testid="wf-more-menu-btn"
                  className="relative px-1.5"
                >
                  <EllipsisIcon className="h-3.5 w-3.5" />
                  {hasPendingRunApproval && (
                    <span
                      className="absolute -top-0.5 -right-0.5 h-2 w-2 rounded-full bg-[var(--rh-warning)]"
                      aria-hidden="true"
                    />
                  )}
                </Button>
              }
            />
            <MenuPopup align="end">
              <MenuItem
                data-testid="wf-logs-drawer-btn"
                onClick={() => setArtifactsDrawerOpen((v) => !v)}
              >
                <PackageCheckIcon className="h-3.5 w-3.5" />
                <span className="flex-1">{t('workflow.runbook.drawerLogsBtn')}</span>
                {matchingDisplayedRun?.id && !hasCjk(matchingDisplayedRun.id.slice(-4)) && (
                  <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                    #{matchingDisplayedRun.id.slice(-4)}
                  </span>
                )}
              </MenuItem>
              <MenuItem
                data-testid="wf-topology-btn"
                disabled={!displayedWorkflow}
                onClick={() => setTopologyOpen(true)}
              >
                <NetworkIcon className="h-3.5 w-3.5" />
                <span>{t('workflow.runbook.topologyBtn')}</span>
              </MenuItem>
              {currentWorkflow && !currentWorkflow.isOfficial && !isViewingHistory && (
                <MenuItem
                  data-testid="wf-schedule-menu-item"
                  onClick={() => {
                    setScheduleCronExprDraft(currentWorkflow.cronExpr || '0 * * * *');
                    setScheduleDialogOpen(true);
                  }}
                >
                  <ClockIcon className="h-3.5 w-3.5" />
                  <span>{t('workflow.topbar.scheduleSettings')}</span>
                </MenuItem>
              )}
              <MenuSeparator />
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

      {/* Main 2-Column Body: Collapsible 220px Sidebar + Spacious Right Playbook Pane (+ On-Demand Artifacts Drawer) */}
      <div className="flex min-h-0 min-w-0 flex-1 overflow-hidden">
        <WorkflowSidebar
          locale={locale}
          workflows={workflows}
          templates={templates}
          runs={runs}
          selectedWorkflowId={currentWorkflow?.id ?? ''}
          collapsed={sidebarCollapsed}
          onToggleCollapse={() => setSidebarCollapsed((v) => !v)}
          busyCronWorkflowId={busyCronWorkflowId}
          deletingWorkflowId={deletingWorkflowId}
          onSelectWorkflow={selectWorkflowForEditing}
          onNewPlaybook={() => setNewPlaybookOpen(true)}
          onDuplicateWorkflow={handleDuplicateWorkflow}
          onToggleCron={handleToggleCron}
          onDeleteWorkflow={handleDeleteWorkflow}
        />

        {/* Right Primary Transparent Playbook Column */}
        <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
          {/* First-Class Connected Hosts Bar (`playbook-hosts-bar`) */}
          {displayedWorkflow && (
            <div
              data-testid="playbook-hosts-bar"
              className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]/90 px-5 py-2"
            >
              <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                <div className="flex shrink-0 items-center gap-1.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
                  <ServerIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                  <span>{t('workflow.hostsBar.label')}</span>
                </div>

                {boundHosts.length > 0 ? (
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    {boundHosts.map(({ id, record }) => {
                      const addr = record ? formatHostPort(record.host, record.port) : '';
                      const routeText = record ? routeModeLabel(locale, record.sshRouteMode) : '';
                      return (
                        <div
                          key={id}
                          data-testid={`playbook-bound-host-${id}`}
                          className="inline-flex max-w-full items-center gap-1.5 rounded-full border border-[var(--rh-primary)]/35 bg-[var(--rh-primary-soft)]/50 px-2.5 py-0.5 text-[11.5px]"
                        >
                          <span className="truncate font-medium text-[var(--rh-text-primary)]">
                            {record ? record.name : id}
                          </span>
                          {addr && !hasCjk(addr) && (
                            <span className="mono text-[11px] text-[var(--rh-text-secondary)]">
                              {addr}
                            </span>
                          )}
                          {routeText && (
                            <Badge variant="neutral" className="px-1.5 py-0 text-[10px]">
                              {routeText}
                            </Badge>
                          )}
                          {!record && (
                            <Badge variant="warning" className="px-1.5 py-0 text-[10px]">
                              {t('workflow.card.hostMissing')}
                            </Badge>
                          )}
                          {!isViewingHistory && boundHosts.length > 1 && (
                            <button
                              type="button"
                              aria-label={`${t('workflow.sidebar.deleteBtn')} ${record?.name ?? id}`}
                              data-testid={`playbook-remove-host-${id}`}
                              onClick={() => handleToggleBoundHost(id)}
                              className="ml-0.5 inline-flex h-4 w-4 cursor-pointer items-center justify-center rounded-full text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-danger)]"
                            >
                              <XIcon className="h-2.5 w-2.5" />
                            </button>
                          )}
                        </div>
                      );
                    })}
                    <span className="hidden text-[11px] text-[var(--rh-text-muted)] xl:inline">
                      {t('workflow.hostsBar.allAppliedHint')}
                    </span>
                  </div>
                ) : (
                  <div className="flex flex-wrap items-center gap-2 text-[11.5px] text-[var(--rh-text-muted)]">
                    <Badge variant="warning" className="gap-1">
                      <AlertTriangleIcon className="h-3 w-3" />
                      <span>{t('workflow.hostsBar.unbound')}</span>
                    </Badge>
                    <span>{t('workflow.hostsBar.unboundHint')}</span>
                  </div>
                )}
              </div>

              {!isViewingHistory && (
                <Popover open={hostPickerOpen} onOpenChange={setHostPickerOpen}>
                  <PopoverTrigger
                    render={
                      <Button
                        type="button"
                        size="xs"
                        variant={boundHosts.length > 0 ? 'outline' : 'primary'}
                        data-testid="playbook-hosts-picker-btn"
                        className="shrink-0 gap-1"
                      >
                        <PlusIcon className="h-3 w-3" />
                        <span>
                          {boundHosts.length > 0
                            ? t('workflow.hostsBar.switchBtn')
                            : t('workflow.hostsBar.addHostBtn')}
                        </span>
                      </Button>
                    }
                  />
                  <PopoverPopup
                    align="end"
                    className="w-[310px] p-2.5"
                    data-testid="playbook-hosts-picker-popup"
                  >
                    <div className="flex flex-col gap-2">
                      <div className="flex items-center justify-between border-b border-[var(--rh-border-subtle)] pb-1.5">
                        <span className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                          {t('workflow.hostsBar.label')}
                        </span>
                        <span className="text-[11px] text-[var(--rh-text-muted)]">
                          {t('workflow.hostsBar.selectedCount', { count: boundHostIds.length })}
                        </span>
                      </div>

                      {hosts.length === 0 ? (
                        <div className="py-3 text-center text-[11.5px] text-[var(--rh-text-muted)]">
                          {t('workflow.hostsBar.unbound')}
                        </div>
                      ) : (
                        <div className="flex max-h-[240px] flex-col gap-1 overflow-y-auto">
                          {hosts.map((h) => {
                            const checked = boundHostIds.includes(h.id);
                            const addr = formatHostPort(h.host, h.port);
                            return (
                              <div
                                key={h.id}
                                data-testid={`playbook-host-option-${h.id}`}
                                className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2 py-1.5 hover:bg-[var(--rh-bg-subtle)]"
                              >
                                <label className="flex min-w-0 flex-1 cursor-pointer items-center gap-2">
                                  <Checkbox
                                    checked={checked}
                                    onCheckedChange={() => handleToggleBoundHost(h.id)}
                                  />
                                  <div className="flex min-w-0 flex-col">
                                    <span className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                                      {h.name}
                                    </span>
                                    {addr && !hasCjk(addr) && (
                                      <span className="mono truncate text-[10.5px] text-[var(--rh-text-muted)]">
                                        {addr}
                                      </span>
                                    )}
                                  </div>
                                </label>
                                <Button
                                  type="button"
                                  size="xs"
                                  variant="ghost"
                                  data-testid={`playbook-host-only-${h.id}`}
                                  onClick={() => {
                                    handleSetBoundHostIds([h.id]);
                                    setHostPickerOpen(false);
                                  }}
                                  className="h-6 shrink-0 px-1.5 text-[10.5px]"
                                >
                                  {isZh ? '仅选此机' : 'Only'}
                                </Button>
                              </div>
                            );
                          })}
                        </div>
                      )}
                    </div>
                  </PopoverPopup>
                </Popover>
              )}
            </div>
          )}

          {displayedWorkflow && (
            <RunbookFlowView
              locale={locale}
              workflow={displayedWorkflow}
              blocks={blocks}
              customNodes={customNodes}
              allWorkflows={workflows}
              templates={templates}
              hosts={hosts}
              workflowTargetHostIds={boundHostIds}
              connectors={connectors}
              providers={providers}
              plansByNodeId={plansByNodeId}
              plansLoading={plansLoading}
              readOnly={isViewingHistory}
              selectedNodeId={selectedNodeId}
              expandedNodeIds={expandedNodeIds}
              selectedRun={matchingDisplayedRun}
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
              onOpenHostPicker={() => setHostPickerOpen(true)}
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
                matchingDisplayedRun
                  ? (nid) => void handleRerunFromNode(matchingDisplayedRun, nid)
                  : undefined
              }
              onAskAgentRescue={handleOpenAgentRescue}
              onAskAgentGenerate={(prompt) =>
                onAskAgent({
                  hostIds: boundHostIds.length > 0 ? boundHostIds : selectedHostIds,
                  prompt,
                  workflowId: currentWorkflow?.id,
                  workflowName: activeWorkflowTitle || undefined,
                })
              }
              onCloneTemplate={(tpl) => handleCloneTemplate(tpl)}
            />
          )}
        </div>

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

      {/* Wave 24 New Playbook Starter Modal (Blank / AI / 4 Single-Line Starters w/ Default Host) */}
      <NewPlaybookModal
        open={newPlaybookOpen}
        onOpenChange={setNewPlaybookOpen}
        locale={locale}
        hosts={hosts}
        templates={templates}
        defaultHostId={boundHostIds[0] || hosts[0]?.id}
        cloningTemplateId={cloningTemplateId}
        onCreateBlank={(hostIds) => handleCreateBlankWorkflow(hostIds)}
        onCloneTemplate={(tpl, hostIds) => handleCloneTemplate(tpl, hostIds)}
        onAskAiGenerate={(prompt, hostIds) =>
          onAskAgent({
            hostIds: hostIds.length > 0 ? hostIds : selectedHostIds,
            prompt,
          })
        }
      />

      {/* On-Demand Lazy Read-Only Topology Overview Modal (0 xyflow/elk cost until opened!) */}
      <TopologyOverviewModal
        open={topologyOpen}
        locale={locale}
        workflow={displayedWorkflow}
        blocks={blocks}
        customNodes={customNodes}
        hosts={hosts}
        selectedNodeId={selectedNodeId}
        selectedRun={matchingDisplayedRun}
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
        defaultHostIds={
          launchDefaultHostIds ?? (boundHostIds.length > 0 ? boundHostIds : selectedHostIds)
        }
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

      {/* Compact Schedule Settings Dialog (opened from More menu) */}
      <Dialog open={scheduleDialogOpen} onOpenChange={setScheduleDialogOpen}>
        <DialogPopup
          className="max-w-[420px]"
          closeLabel={t('core.agent.capsModal.close')}
          data-testid="wf-schedule-dialog"
        >
          <DialogHeader>
            <DialogTitle>{t('workflow.topbar.scheduleSettings')}</DialogTitle>
            <DialogDescription>
              {isZh
                ? '使用标准 5 段 Cron 表达式按本机时间自动定时执行当前剧本。'
                : 'Automatically run this playbook on a local 5-field cron schedule.'}
            </DialogDescription>
          </DialogHeader>
          {currentWorkflow && (
            <div className="flex flex-col gap-3 p-4">
              <div className="flex items-center justify-between gap-2">
                <span className="text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                  {t('workflow.sidebar.cronOn')}
                </span>
                <Switch
                  checked={Boolean(currentWorkflow.cronEnabled)}
                  disabled={busyCronWorkflowId === currentWorkflow.id}
                  aria-label={t('workflow.sidebar.cronOn')}
                  data-testid="wf-schedule-switch"
                  onCheckedChange={(checked) =>
                    void handleToggleCron(
                      currentWorkflow,
                      checked,
                      scheduleCronExprDraft.trim() || '0 * * * *',
                    )
                  }
                />
              </div>
              <div className="flex flex-col gap-1">
                <label className="text-[11.5px] text-[var(--rh-text-muted)]">
                  Cron
                </label>
                <Input
                  value={scheduleCronExprDraft}
                  onChange={(e) => setScheduleCronExprDraft(e.target.value)}
                  placeholder="0 * * * *"
                  data-testid="wf-schedule-cron-input"
                  className="text-[12px]"
                />
              </div>
            </div>
          )}
          <DialogFooter>
            <Button
              type="button"
              size="xs"
              variant="outline"
              onClick={() => setScheduleDialogOpen(false)}
            >
              {t('core.agent.capsModal.close')}
            </Button>
            {currentWorkflow && (
              <Button
                type="button"
                size="xs"
                variant="primary"
                disabled={busyCronWorkflowId === currentWorkflow.id}
                data-testid="wf-schedule-save-btn"
                onClick={async () => {
                  await handleToggleCron(
                    currentWorkflow,
                    Boolean(currentWorkflow.cronEnabled),
                    scheduleCronExprDraft.trim() || '0 * * * *',
                  );
                  setScheduleDialogOpen(false);
                }}
              >
                {t('workflow.action.saveWorkflow')}
              </Button>
            )}
          </DialogFooter>
        </DialogPopup>
      </Dialog>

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
              placeholder='{"name":"My Playbook","nodes":[...],"edges":[...]}'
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
