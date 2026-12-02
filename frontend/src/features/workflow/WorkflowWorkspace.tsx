import {
  AlertTriangleIcon,
  BotIcon,
  CheckIcon,
  ClockIcon,
  HistoryIcon,
  Loader2,
  PanelLeftCloseIcon,
  PanelLeftOpenIcon,
  PlayIcon,
  SaveIcon,
  ServerIcon,
  ShieldCheckIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { lazy, memo, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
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
  cn,
} from '@/components/ui';
import {
  ConnectorsApi,
  HostsApi,
  LogsApi,
  ProbeApi,
  SettingsApi,
  WorkflowApi,
  type HostRecord,
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import type { ConnectorConfig, TerminalSnippet } from '@/lib/settings-schema';
import {
  standaloneResolveHostSelector,
  validateWorkflowClient,
} from '@/lib/workflow-client-utils';
import {
  normalizeCustomNodeDef,
  normalizeHostSelector,
  normalizeStepExecutionPlan,
  normalizeTrustOverview,
  normalizeWorkflowDefinition,
  type BlockMeta,
  type CustomNodeDef,
  type GenerateStepDraft,
  type GenerateStepRequest,
  type HostSelector,
  type LocalScriptMeta,
  type OfficialTemplateMeta,
  type ResolveApprovalRequest,
  type ResolvedHostTarget,
  type RunDetail,
  type ScriptInterpreter,
  type StepExecutionPlan,
  type StepLogStreamChunk,
  type TestStepResult,
  type TrustOverview,
  type ValidationIssue,
  type WorkflowAgentHandoffPayload,
  type WorkflowArtifact,
  type WorkflowDefinition,
  type WorkflowNode,
  type WorkflowSeed,
} from '@/lib/workflow-types';
import { HostSelectorModal } from './HostSelectorModal';
import { NewPlaybookModal } from './NewPlaybookModal';
import {
  bindPlaybookDefaultHosts,
  createStepFromLocalPath,
  deleteStepFromWorkflow,
  insertStepIntoWorkflow,
  reorderWorkflowStep,
  updateStepInWorkflow,
} from './runbookAdapter';
import { RunbookFlowView, getOrderedActionSteps } from './RunbookFlowView';
import { TrustOverviewModal } from './TrustOverviewModal';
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

const LazyStepDetailModal = lazy(() =>
  import('./StepDetailModal').then((m) => ({ default: m.StepDetailModal })),
);
const LazyExecutionModal = lazy(() =>
  import('./ExecutionModal').then((m) => ({ default: m.ExecutionModal })),
);
const LazyInlineStepPicker = lazy(() =>
  import('./InlineStepPicker').then((m) => ({ default: m.InlineStepPicker })),
);

const WORKFLOW_SUBSCRIBED_EVENTS = [
  'workflow:run_updated',
  'workflow:run',
  'workflow:step_log',
  'workflow:custom_node',
  'workflow:artifact',
  'workflow:step',
  'workflow:approval',
  'workflow:updated',
  'workflow:event',
  'vps:updated',
  'probe:telemetry',
] as const;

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
  suppressSeedCard?: boolean;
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
  terminalSnippets?: TerminalSnippet[];
  agentDrawerOpen?: boolean;
  onToggleAgentDrawer?: () => void;
  onActiveWorkflowChange?: (wf: { id: string; name: string } | null) => void;
  onClearSeed: () => void;
  onClearPrefilledLaunch?: () => void;
  onClearDraftPreview?: () => void;
  onAskAgent: (payload: WorkflowAskAgentPayload) => void;
  onCronSessionsChanged?: () => void;
  onOpenProbeHubSettings?: () => void;
}

type RawRunEventPayload = Partial<RunDetail> & { runId?: string };

const CRON_PRESETS = [
  { expr: '', labelKey: 'workflow.cronModal.offOption' },
  { expr: '0 * * * *', labelKey: 'workflow.cronModal.hourlyOption' },
  { expr: '0 3 * * *', labelKey: 'workflow.cronModal.daily3Option' },
  { expr: '0 4 * * 1', labelKey: 'workflow.cronModal.weeklyOption' },
] as const;

const BUILTIN_PLAN_LINE_EN: Record<string, string> = {
  '隔离快测未达标，请结合上游画像、IP 质量与部署日志给出端口或协议调优建议。':
    'Isolated speedtest missed target. Review upstream system profile, IP quality, and deploy logs to propose port or protocol tuning.',
  '请诊断以下日志中的核心错误并给出安全修复建议：':
    'Diagnose root errors from the following logs and propose safe remediation steps:',
};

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
    failedHostIds: Array.isArray(run.failedHostIds) ? run.failedHostIds : [],
    trustOverview: run.trustOverview ? normalizeTrustOverview(run.trustOverview) : undefined,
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
    hostSelector: wf.hostSelector ?? null,
    batchFirstGuard: Boolean(wf.batchFirstGuard),
    isDraftFromChat: Boolean(wf.isDraftFromChat),
    defaultMode: wf.defaultMode,
    defaultFailPolicy: wf.defaultFailPolicy,
    cronExpr: wf.cronExpr ?? '',
    cronEnabled: Boolean(wf.cronEnabled),
    inputsSchema: wf.inputsSchema ?? [],
    nodes: wf.nodes,
    edges: wf.edges,
  });
}

/** Executable subset of a workflow (excludes cosmetic name/description/cron) so renaming does not re-trigger plan/trust RPCs. */
function executableWorkflowSignature(wf: WorkflowDefinition | null): string {
  if (!wf) return '';
  return JSON.stringify({
    targetHostIds: wf.targetHostIds ?? [],
    hostSelector: wf.hostSelector ?? null,
    batchFirstGuard: Boolean(wf.batchFirstGuard),
    defaultMode: wf.defaultMode,
    defaultFailPolicy: wf.defaultFailPolicy,
    inputsSchema: wf.inputsSchema ?? [],
    nodes: wf.nodes,
    edges: wf.edges,
  });
}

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

  const diagMatch = trimmed.match(
    /^AI\s*诊断建议[：:]\s*(.*?)(?:[。.]?\s*确认后将执行远端修复[。.]?)?$/,
  );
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

function isHostOnline(status?: string): boolean {
  const s = (status || '').trim().toLowerCase();
  if (!s) return true;
  return s !== 'offline' && s !== 'error' && s !== 'unreachable';
}

function formatCronButtonLabel(wf: WorkflowDefinition | null, locale: string): string {
  const isZh = isZhLocale(locale);
  if (!wf?.cronEnabled || !wf.cronExpr?.trim()) {
    return isZh ? '未定时' : 'No Schedule';
  }
  const expr = wf.cronExpr.trim();
  if (expr === '0 * * * *') return isZh ? '每小时整点' : 'Hourly';
  if (expr === '0 3 * * *') return isZh ? '每天 03:00' : 'Daily 03:00';
  if (expr === '0 4 * * 1') return isZh ? '每周一 04:00' : 'Weekly Mon 04:00';
  return expr;
}

function formatDynamicRuleLabel(sel: HostSelector | undefined, isZh: boolean): string {
  if (!sel) return isZh ? '全部在线' : 'All Online';
  const parts = [...(sel.tags ?? []), ...(sel.regions ?? [])].filter(Boolean);
  if (parts.length > 0) return parts.join(' + ');
  return sel.onlineOnly === false
    ? isZh
      ? '全部主机'
      : 'All Hosts'
    : isZh
      ? '全部在线'
      : 'All Online';
}

function effectiveHostSelectorFor(wf: WorkflowDefinition | null): HostSelector {
  if (!wf) {
    return { mode: 'static', hostIds: [], onlineOnly: true };
  }
  if (wf.hostSelector) {
    const norm = normalizeHostSelector(wf.hostSelector);
    if (norm) {
      if (
        norm.mode === 'static' &&
        (!norm.hostIds || norm.hostIds.length === 0) &&
        wf.targetHostIds &&
        wf.targetHostIds.length > 0
      ) {
        return { ...norm, hostIds: [...wf.targetHostIds] };
      }
      return norm;
    }
  }
  return {
    mode: 'static',
    hostIds: [...(wf.targetHostIds ?? [])],
    onlineOnly: true,
  };
}

/**
 * Wave 25 Ultimate Ops Playbook Workspace (v6.1).
 * - Minimalist 2-column layout: collapsible 208px `WorkflowSidebar` + centered `max-w-[680px]` Playbook view.
 * - Zero frontend topology canvas (`@xyflow/react` / `elkjs` completely removed).
 * - Content-addressed TrustDigest workflow security model (one-time TrustOverviewModal -> 0-popup auto run).
 * - Orchestrates all focused modals: HostSelectorModal, StepDetailModal, TrustOverviewModal,
 *   ExecutionModal, InlineStepPicker (Modal E), NewPlaybookModal (Modal F), and Simple Cron Modal.
 * - Live `workflow:updated` synchronization & implicit `activeWorkflow` handoff with right `AgentDrawer`.
 */
function WorkflowWorkspaceImpl({
  locale,
  seed,
  prefilledLaunch,
  draftPreviewEvent,
  terminalSnippets,
  agentDrawerOpen = false,
  onToggleAgentDrawer,
  onActiveWorkflowChange,
  onClearSeed,
  onClearPrefilledLaunch,
  onClearDraftPreview,
  onAskAgent,
  onCronSessionsChanged,
  onOpenProbeHubSettings,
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

  // Primary 2-column authoring state
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [activeWorkflow, setActiveWorkflow] = useState<WorkflowDefinition | null>(null);
  const [selectedHostIds, setSelectedHostIds] = useState<string[]>([]);
  const [resolvedPrimaryHosts, setResolvedPrimaryHosts] = useState<ResolvedHostTarget[]>([]);
  const [selectedNodeId, setSelectedNodeId] = useState<string>('');
  const [selectedRun, setSelectedRun] = useState<RunDetail | null>(null);
  const [validationIssues, setValidationIssues] = useState<ValidationIssue[]>([]);

  // Live transparent execution plan preview & TrustDigest state
  const [plansByNodeId, setPlansByNodeId] = useState<Record<string, StepExecutionPlan>>({});
  const [plansLoading, setPlansLoading] = useState(false);
  const [sampleHostId, setSampleHostId] = useState<string>('');
  const [sampleStepPlan, setSampleStepPlan] = useState<StepExecutionPlan | null>(null);
  const [samplePlanLoading, setSamplePlanLoading] = useState(false);
  const [trustOverview, setTrustOverview] = useState<TrustOverview | null>(null);
  const [trustBusy, setTrustBusy] = useState(false);
  const [trustError, setTrustError] = useState<string | null>(null);
  const [initFallbackHubBusy, setInitFallbackHubBusy] = useState(false);
  const [probeRefreshTick, setProbeRefreshTick] = useState(0);

  // Single-step test state (rendered inside ExecutionModal)
  const [stepTestResults, setStepTestResults] = useState<Record<string, TestStepResult>>({});
  const [testingNodeId, setTestingNodeId] = useState<string | null>(null);
  const [execTestNode, setExecTestNode] = useState<WorkflowNode | null>(null);

  // Focused Modals (v6.1 Modals A–G + Wave 17 Launch Handoff)
  const [hostModalOpen, setHostModalOpen] = useState(false);
  const [hostModalTarget, setHostModalTarget] = useState<'playbook' | string>('playbook');
  const [stepModalNodeId, setStepModalNodeId] = useState<string | null>(null);
  const [trustModalOpen, setTrustModalOpen] = useState(false);
  const [execModalOpen, setExecModalOpen] = useState(false);
  const [addStepModalOpen, setAddStepModalOpen] = useState(false);
  const [newPlaybookOpen, setNewPlaybookOpen] = useState(false);
  const [cronModalOpen, setCronModalOpen] = useState(false);
  const [cronExprDraft, setCronExprDraft] = useState('');

  // Wave 17 Host Overview -> 5-Step Provisioning Launch Modal handoff
  const [launchModalOpen, setLaunchModalOpen] = useState(false);
  const [launchModalWorkflow, setLaunchModalWorkflow] = useState<WorkflowDefinition | null>(null);
  const [launchDefaultHostIds, setLaunchDefaultHostIds] = useState<string[] | null>(null);

  // Legacy Agent hot-preview draft banner (`workflow:draft_preview`)
  const [draftBackup, setDraftBackup] = useState<WorkflowDefinition | null>(null);
  const [draftSummary, setDraftSummary] = useState('');

  // Async action & save state
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);
  const [savedBaseline, setSavedBaseline] = useState<{ id: string; sig: string } | null>(null);
  const [launchingRun, setLaunchingRun] = useState(false);
  const [retryingFailedHosts, setRetryingFailedHosts] = useState(false);
  const [resolvingApproval, setResolvingApproval] = useState(false);
  const [cloningTemplateId, setCloningTemplateId] = useState<string | null>(null);
  const [busyCronWorkflowId, setBusyCronWorkflowId] = useState<string | null>(null);
  const [deletingWorkflowId, setDeletingWorkflowId] = useState<string | null>(null);
  const [draftActionBusy, setDraftActionBusy] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');

  // Refs for race-safe async operations
  const localeRef = useRef(locale);
  localeRef.current = locale;
  const blocksRef = useRef<BlockMeta[]>([]);
  blocksRef.current = blocks;
  const templatesRef = useRef<OfficialTemplateMeta[]>([]);
  templatesRef.current = templates;
  const hostsRef = useRef<HostRecord[]>([]);
  hostsRef.current = hosts;
  const selectedHostIdsRef = useRef<string[]>([]);
  selectedHostIdsRef.current = selectedHostIds;
  const selectedRunRef = useRef<RunDetail | null>(null);
  selectedRunRef.current = selectedRun;
  const runsRef = useRef<RunDetail[]>([]);
  runsRef.current = runs;
  const activeWorkflowIdRef = useRef<string>('');
  const workflowSwitchEpochRef = useRef(0);
  const planReqSeqRef = useRef(0);
  const samplePlanReqSeqRef = useRef(0);
  const trustReqSeqRef = useRef(0);
  const hostResolveSeqRef = useRef(0);
  const testStepReqSeqRef = useRef(0);
  const testStepLockRef = useRef(false);
  const savingLockRef = useRef(false);
  const launchingLockRef = useRef(false);
  const cloningLockRef = useRef(false);
  const savedBadgeTimerRef = useRef<number | null>(null);
  const lastAppliedSeedNonceRef = useRef<number | null>(null);
  const lastAppliedLaunchNonceRef = useRef<number | null>(null);
  const lastAppliedDraftNonceRef = useRef<number | null>(null);

  const onClearSeedRef = useRef(onClearSeed);
  onClearSeedRef.current = onClearSeed;
  const onClearPrefilledLaunchRef = useRef(onClearPrefilledLaunch);
  onClearPrefilledLaunchRef.current = onClearPrefilledLaunch;
  const onClearDraftPreviewRef = useRef(onClearDraftPreview);
  onClearDraftPreviewRef.current = onClearDraftPreview;
  const onCronSessionsChangedRef = useRef(onCronSessionsChanged);
  onCronSessionsChangedRef.current = onCronSessionsChanged;
  const onActiveWorkflowChangeRef = useRef(onActiveWorkflowChange);
  onActiveWorkflowChangeRef.current = onActiveWorkflowChange;

  useEffect(
    () => () => {
      if (savedBadgeTimerRef.current !== null) {
        window.clearTimeout(savedBadgeTimerRef.current);
      }
      onActiveWorkflowChangeRef.current?.(null);
    },
    [],
  );

  const markCleanWorkflow = useCallback((wf: WorkflowDefinition | null) => {
    if (!wf) {
      setSavedBaseline(null);
      return;
    }
    setSavedBaseline({ id: wf.id, sig: workflowSignature(wf) });
  }, []);

  const applyAutoDefaultHost = useCallback(
    (wf: WorkflowDefinition, availableHosts: HostRecord[]): WorkflowDefinition => {
      const normalized = normalizeWorkflowDefinition(wf);
      if (normalized.hostSelector?.mode === 'dynamic') {
        return normalized;
      }
      if ((normalized.targetHostIds ?? []).length > 0) {
        return normalized;
      }
      if (normalized.hostSelector?.hostIds && normalized.hostSelector.hostIds.length > 0) {
        return { ...normalized, targetHostIds: [...normalized.hostSelector.hostIds] };
      }
      const fallbackId = selectedHostIdsRef.current[0] || availableHosts[0]?.id || '';
      if (!fallbackId) return normalized;
      return bindPlaybookDefaultHosts(normalized, [fallbackId]);
    },
    [],
  );

  const selectWorkflowForEditing = useCallback(
    (wf: WorkflowDefinition, opts?: { preserveRun?: boolean }) => {
      workflowSwitchEpochRef.current += 1;
      testStepReqSeqRef.current += 1;
      testStepLockRef.current = false;
      const hydrated = applyAutoDefaultHost(wf, hostsRef.current);
      activeWorkflowIdRef.current = hydrated.id;
      setTestingNodeId(null);
      setExecTestNode(null);
      setStepModalNodeId(null);
      setSampleHostId('');
      setSampleStepPlan(null);
      setActiveWorkflow(hydrated);
      markCleanWorkflow(hydrated);
      setValidationIssues([]);
      setErrorMsg('');
      setTrustError(null);
      setStepTestResults({});
      if (hydrated.targetHostIds && hydrated.targetHostIds.length > 0) {
        setSelectedHostIds(hydrated.targetHostIds);
      }
      const firstAction = getOrderedActionSteps(hydrated, localeRef.current)[0];
      setSelectedNodeId(firstAction?.id ?? hydrated.nodes[0]?.id ?? '');
      if (!opts?.preserveRun) {
        const wfLatestRun = runsRef.current.find((r) => r.workflowId === hydrated.id) ?? null;
        setSelectedRun(wfLatestRun);
      }
    },
    [applyAutoDefaultHost, markCleanWorkflow],
  );

  const updateActiveDraft = useCallback((next: WorkflowDefinition) => {
    const normalized = normalizeWorkflowDefinition(next);
    // Any draft edit invalidates cached trust locally until saved & re-verified by backend
    const invalidated: WorkflowDefinition = {
      ...normalized,
      isTrusted: false,
    };
    setActiveWorkflow(invalidated);
    setJustSaved(false);
    setValidationIssues([]);
  }, []);

  const localizeAndPersistClone = useCallback(
    async (rawCloned: WorkflowDefinition, explicitHostIds?: string[]): Promise<WorkflowDefinition> => {
      const normalized = normalizeWorkflowDefinition(rawCloned);
      const localized = localizeClonedWorkflow(
        normalized,
        localeRef.current,
        blocksRef.current,
        templatesRef.current,
      );
      const targetIds =
        explicitHostIds && explicitHostIds.length > 0
          ? explicitHostIds
          : (localized.targetHostIds ?? []).length > 0
            ? localized.targetHostIds!
            : hostsRef.current.slice(0, 1).map((h) => h.id);
      const bound = targetIds.length > 0 ? bindPlaybookDefaultHosts(localized, targetIds) : localized;
      const withSelector: WorkflowDefinition = {
        ...bound,
        hostSelector: {
          mode: 'static',
          hostIds: targetIds,
          onlineOnly: true,
        },
        batchFirstGuard: targetIds.length > 1 ? true : Boolean(bound.batchFirstGuard),
      };
      if (workflowSignature(withSelector) !== workflowSignature(normalized)) {
        try {
          return normalizeWorkflowDefinition(await WorkflowApi.saveWorkflow(withSelector));
        } catch {
          return withSelector;
        }
      }
      return withSelector;
    },
    [],
  );

  const reloadAll = useCallback(async () => {
    try {
      const [blk, cnodes, tpls, wfs, hostList, runList, connList, settings] = await Promise.all([
        WorkflowApi.listBlocks().catch(() => []),
        WorkflowApi.listCustomNodes().catch(() => []),
        WorkflowApi.listTemplates().catch(() => []),
        WorkflowApi.listWorkflows().catch(() => []),
        HostsApi.list().catch(() => []),
        WorkflowApi.listRuns('', 30).catch(() => []),
        ConnectorsApi.list().catch(() => []),
        SettingsApi.get().catch(() => null),
      ]);
      setBlocks(blk);
      setCustomNodes(cnodes);
      setTemplates(tpls);
      const normWfs = wfs.map((w) => normalizeWorkflowDefinition(w));
      setWorkflows(normWfs);
      setHosts(hostList);
      const normRuns = runList.map((r) => normalizeRun(r));
      setRuns(normRuns);
      setConnectors(connList);
      if (settings?.agent?.providers) {
        const provs = Object.entries(settings.agent.providers).map(([id, p]) => ({
          id,
          models: p.models ?? [],
        }));
        setProviders(provs);
      }

      setSelectedHostIds((prev) =>
        prev.length > 0 ? prev : hostList.slice(0, 1).map((h) => h.id),
      );

      let initialWfId = '';
      setActiveWorkflow((cur) => {
        if (cur) {
          const fresh = normWfs.find((w) => w.id === cur.id);
          const resolved = fresh ? applyAutoDefaultHost(fresh, hostList) : applyAutoDefaultHost(cur, hostList);
          initialWfId = resolved.id;
          return resolved;
        }
        const first = normWfs[0] ?? tpls[0]?.definition ?? null;
        if (!first) return null;
        const hydrated = applyAutoDefaultHost(first, hostList);
        initialWfId = hydrated.id;
        setSavedBaseline({ id: hydrated.id, sig: workflowSignature(hydrated) });
        const firstAction = getOrderedActionSteps(hydrated, localeRef.current)[0];
        setSelectedNodeId(firstAction?.id ?? hydrated.nodes[0]?.id ?? '');
        return hydrated;
      });

      const firstRun =
        (initialWfId ? normRuns.find((r) => r.workflowId === initialWfId) : normRuns[0]) ?? null;
      if (firstRun) {
        setSelectedRun((cur) => cur ?? firstRun);
        if (firstRun.id) {
          void WorkflowApi.getRunDetail(firstRun.id)
            .then((full) => {
              const nr = normalizeRun(full);
              if (!nr.id) return;
              setSelectedRun((cur) => (!cur || cur.id === nr.id ? nr : cur));
              setRuns((prev) => [nr, ...prev.filter((r) => r.id !== nr.id)]);
            })
            .catch(() => {});
        }
      }
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  }, [applyAutoDefaultHost]);

  // Real-time event subscriptions (incl. Wave 25 `workflow:updated`, topic-filtered & coalesced)
  useEffect(() => {
    void reloadAll();
    let active = true;
    let hostsRefreshTimer: number | null = null;
    const runDetailInFlight = new Set<string>();
    const runDetailQueued = new Set<string>();

    const fetchRunDetailSingleFlight = (rid: string, acceptWorkflowMatch: boolean) => {
      if (!rid) return;
      if (runDetailInFlight.has(rid)) {
        runDetailQueued.add(rid);
        return;
      }
      runDetailInFlight.add(rid);
      void WorkflowApi.getRunDetail(rid)
        .then((fresh) => {
          if (!active) return;
          const nr = normalizeRun(fresh);
          if (!nr.id) return;
          setSelectedRun((cur) =>
            !cur ||
            cur.id === nr.id ||
            (acceptWorkflowMatch && nr.workflowId === activeWorkflowIdRef.current)
              ? nr
              : cur,
          );
          setRuns((prev) => [nr, ...prev.filter((r) => r.id !== nr.id)]);
        })
        .catch(() => {})
        .finally(() => {
          runDetailInFlight.delete(rid);
          if (active && runDetailQueued.has(rid)) {
            runDetailQueued.delete(rid);
            fetchRunDetailSingleFlight(rid, acceptWorkflowMatch);
          }
        });
    };

    const unsub = LogsApi.subscribe(
      (ev, data) => {
        if ((ev === 'workflow:run_updated' || ev === 'workflow:run') && data && typeof data === 'object') {
          const raw = data as RawRunEventPayload;
          const rid = extractRunId(raw);
          if (!rid) return;
          if (isFullRunPayload(raw)) {
            const run = normalizeRun(raw);
            setSelectedRun((cur) =>
              !cur || cur.id === run.id || run.workflowId === activeWorkflowIdRef.current ? run : cur,
            );
            setRuns((prev) => [run, ...prev.filter((r) => r.id !== run.id)]);
          } else {
            const alreadyHaveFull =
              (selectedRunRef.current?.id === rid && isFullRunPayload(selectedRunRef.current)) ||
              runsRef.current.some((r) => r.id === rid && isFullRunPayload(r));
            setSelectedRun((cur) => (cur && cur.id === rid ? mergePartialRunStatus(cur, raw) : cur));
            setRuns((prev) =>
              prev.map((r) => (r.id === rid ? mergePartialRunStatus(r, raw) : r)),
            );
            if (!alreadyHaveFull) {
              fetchRunDetailSingleFlight(rid, true);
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
            fetchRunDetailSingleFlight(rid, false);
          }
        } else if (ev === 'workflow:updated') {
          const payload = (data && typeof data === 'object' ? data : {}) as {
            action?: string;
            workflowId?: string;
            workflow?: WorkflowDefinition;
          };
          void WorkflowApi.listWorkflows()
            .then((list) => {
              const normList = list.map((w) => normalizeWorkflowDefinition(w));
              setWorkflows(normList);
              const targetId = payload.workflowId || payload.workflow?.id || '';
              if (payload.action === 'delete' && targetId && targetId === activeWorkflowIdRef.current) {
                const fallback = normList[0] ?? templatesRef.current[0]?.definition ?? null;
                if (fallback) {
                  selectWorkflowForEditing(fallback);
                } else {
                  setActiveWorkflow(null);
                }
              } else if (targetId && targetId === activeWorkflowIdRef.current) {
                const updated =
                  payload.workflow
                    ? normalizeWorkflowDefinition(payload.workflow)
                    : normList.find((w) => w.id === targetId);
                if (updated) {
                  const hydrated = applyAutoDefaultHost(updated, hostsRef.current);
                  setActiveWorkflow(hydrated);
                  markCleanWorkflow(hydrated);
                }
              }
            })
            .catch(() => {});
          onCronSessionsChangedRef.current?.();
        } else if (ev === 'workflow:event') {
          void WorkflowApi.listWorkflows()
            .then((list) => setWorkflows(list.map((w) => normalizeWorkflowDefinition(w))))
            .catch(() => {});
          onCronSessionsChangedRef.current?.();
        } else if (ev === 'vps:updated') {
          if (hostsRefreshTimer === null) {
            hostsRefreshTimer = window.setTimeout(() => {
              hostsRefreshTimer = null;
              if (!active) return;
              void HostsApi.list()
                .then((list) => {
                  if (active) setHosts(list);
                })
                .catch(() => {});
            }, 150);
          }
        } else if (ev === 'probe:telemetry' && data && typeof data === 'object') {
          const evtType = (data as { eventType?: string }).eventType;
          if (evtType === 'status_change') {
            setProbeRefreshTick((v) => v + 1);
          }
        }
      },
      { events: WORKFLOW_SUBSCRIBED_EVENTS },
    );
    return () => {
      active = false;
      if (hostsRefreshTimer !== null) {
        window.clearTimeout(hostsRefreshTimer);
        hostsRefreshTimer = null;
      }
      runDetailQueued.clear();
      unsub();
    };
  }, [reloadAll, applyAutoDefaultHost, markCleanWorkflow, selectWorkflowForEditing]);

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
          const cloned = await localizeAndPersistClone(rawCloned, targetHostIds);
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
          setExecTestNode(null);
          setExecModalOpen(true);
          if (run.workflowId) {
            try {
              const wf = normalizeWorkflowDefinition(await WorkflowApi.getWorkflow(run.workflowId));
              selectWorkflowForEditing(wf, { preserveRun: true });
            } catch {
              if (run.definitionSnapshot && run.definitionSnapshot.nodes?.length > 0) {
                selectWorkflowForEditing(run.definitionSnapshot, { preserveRun: true });
              }
            }
          } else if (run.definitionSnapshot && run.definitionSnapshot.nodes?.length > 0) {
            selectWorkflowForEditing(run.definitionSnapshot, { preserveRun: true });
          }
          loaded = true;
        } catch {
          // fall back to workflowId below
        }
        if (!loaded && seed.workflowId) {
          try {
            const wf = normalizeWorkflowDefinition(await WorkflowApi.getWorkflow(seed.workflowId));
            selectWorkflowForEditing(wf);
            const wfRuns = await WorkflowApi.listRuns(wf.id, 1).catch(() => []);
            const firstRun = wfRuns[0] ? normalizeRun(wfRuns[0]) : null;
            setSelectedRun(firstRun);
            setExecTestNode(null);
            setExecModalOpen(true);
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
            setStepModalNodeId(seed.nodeId);
          }
          if (seed.subView === 'replay') {
            const wfRuns = await WorkflowApi.listRuns(wf.id, 1).catch(() => []);
            const firstRun = wfRuns[0] ? normalizeRun(wfRuns[0]) : null;
            setSelectedRun(firstRun);
            setExecTestNode(null);
            setExecModalOpen(true);
          }
        } catch {
          // ignore missing
        }
      } else if (seed.subView === 'replay') {
        setExecTestNode(null);
        setExecModalOpen(true);
      } else if (seed.subView === 'hub') {
        setSidebarCollapsed(false);
      }
      onClearSeedRef.current();
    })();
  }, [seed, localizeAndPersistClone, selectWorkflowForEditing]);

  // Apply Wave 17 prefilled launch handoff (Host Overview -> 5-Step Provisioning LaunchModal)
  useEffect(() => {
    if (!prefilledLaunch) return;
    if (lastAppliedLaunchNonceRef.current === prefilledLaunch.nonce) return;
    lastAppliedLaunchNonceRef.current = prefilledLaunch.nonce;
    void (async () => {
      try {
        const list =
          templatesRef.current.length > 0
            ? templatesRef.current
            : await WorkflowApi.listTemplates().catch(() => []);
        if (list.length > 0 && templatesRef.current.length === 0) {
          setTemplates(list);
        }
        const tpl = list.find(
          (item) =>
            item.id === prefilledLaunch.templateId || item.code === prefilledLaunch.templateId,
        );
        if (tpl) {
          const targetIds = prefilledLaunch.targetHostId ? [prefilledLaunch.targetHostId] : [];
          const customName = isZhLocale(localeRef.current) ? tpl.nameZh : tpl.nameEn;
          const rawCloned = await WorkflowApi.cloneTemplate(tpl.id, customName, targetIds);
          const cloned = await localizeAndPersistClone(rawCloned, targetIds);
          setWorkflows((prev) => [cloned, ...prev.filter((w) => w.id !== cloned.id)]);
          selectWorkflowForEditing(cloned);
          setSelectedHostIds(targetIds);
          setLaunchModalWorkflow(cloned);
          setLaunchDefaultHostIds(targetIds);
          setLaunchModalOpen(true);
        }
      } finally {
        onClearPrefilledLaunchRef.current?.();
      }
    })();
  }, [prefilledLaunch, localizeAndPersistClone, selectWorkflowForEditing]);

  // Apply Agent hot-preview draft event (`workflow:draft_preview`)
  useEffect(() => {
    if (!draftPreviewEvent) return;
    if (lastAppliedDraftNonceRef.current === draftPreviewEvent.nonce) return;
    const cur = activeWorkflow ?? templatesRef.current[0]?.definition ?? null;
    if (!cur) return;
    lastAppliedDraftNonceRef.current = draftPreviewEvent.nonce;

    const payload = draftPreviewEvent.payload;
    const summaryText =
      typeof payload.summary === 'string' && payload.summary.trim()
        ? payload.summary.trim()
        : t('workflow.preview.defaultSummary');

    setDraftBackup((prev) => prev ?? structuredClone(cur));
    setDraftSummary(summaryText);

    if (Array.isArray(payload.nodes) && payload.nodes.length > 0) {
      const nextWf = normalizeWorkflowDefinition({
        ...cur,
        ...(typeof payload.name === 'string' && payload.name.trim()
          ? { name: payload.name.trim() }
          : {}),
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
  const currentWorkflowRef = useRef<WorkflowDefinition | null>(currentWorkflow);
  currentWorkflowRef.current = currentWorkflow;
  const stepTestResultsRef = useRef(stepTestResults);
  stepTestResultsRef.current = stepTestResults;

  const activeWorkflowTitle = currentWorkflow
    ? localizeWorkflowName(currentWorkflow, locale, templates)
    : '';

  // Notify App.tsx of active workflow for AgentDrawer implicit context awareness
  useEffect(() => {
    if (currentWorkflow?.id) {
      onActiveWorkflowChangeRef.current?.({
        id: currentWorkflow.id,
        name: activeWorkflowTitle || currentWorkflow.name,
      });
    } else {
      onActiveWorkflowChangeRef.current?.(null);
    }
  }, [currentWorkflow?.id, activeWorkflowTitle, currentWorkflow?.name]);

  const effectiveSelector = useMemo(
    () => effectiveHostSelectorFor(currentWorkflow),
    [currentWorkflow],
  );
  const effectiveSelectorRef = useRef(effectiveSelector);
  effectiveSelectorRef.current = effectiveSelector;

  // Resolve primary hosts (supports both static multi-host and dynamic tag/region rules)
  const hasCurrentWorkflow = Boolean(currentWorkflow);
  const selectorSig = useMemo(
    () =>
      `${JSON.stringify(effectiveSelector)}|${hosts.map((h) => `${h.id}:${h.status}:${h.region}:${h.tagsJson}:${h.autoTagsJson ?? ''}:${h.host}:${h.port}`).join(',')}`,
    [effectiveSelector, hosts],
  );

  useEffect(() => {
    if (!hasCurrentWorkflow) {
      setResolvedPrimaryHosts([]);
      return;
    }
    const sel = effectiveSelectorRef.current;
    const curHosts = hostsRef.current;
    // Immediate optimistic local resolution so 0ms first-paint shows real hosts
    const localResolved = standaloneResolveHostSelector(sel, curHosts);
    setResolvedPrimaryHosts(localResolved);

    let cancelled = false;
    const reqSeq = ++hostResolveSeqRef.current;
    void WorkflowApi.resolveHostSelector(sel)
      .then((res) => {
        if (cancelled || reqSeq !== hostResolveSeqRef.current) return;
        if (Array.isArray(res) && (res.length > 0 || sel.mode === 'dynamic' || (sel.hostIds?.length ?? 0) === 0)) {
          setResolvedPrimaryHosts(res);
        }
      })
      .catch(() => {
        // Keep localResolved fallback cleanly
      });

    return () => {
      cancelled = true;
    };
  }, [selectorSig, hasCurrentWorkflow]);

  const boundHostIds = useMemo(
    () => resolvedPrimaryHosts.map((h) => h.id).filter(Boolean),
    [resolvedPrimaryHosts],
  );
  const boundHostIdsRef = useRef<string[]>(boundHostIds);
  boundHostIdsRef.current = boundHostIds;

  const actionSteps = useMemo(
    () => (currentWorkflow ? getOrderedActionSteps(currentWorkflow, locale) : []),
    [currentWorkflow, locale],
  );

  const execSig = useMemo(
    () => executableWorkflowSignature(currentWorkflow),
    [currentWorkflow],
  );

  // Live batched WorkflowApi.previewWorkflowPlan effect (0 N+1, race-safe, ignores cosmetic name/description edits)
  const planTriggerSig = useMemo(() => {
    if (!currentWorkflow) return '';
    const testOutputSig = Object.entries(stepTestResults)
      .filter(([, r]) => r.output && Object.keys(r.output).length > 0)
      .map(([nid, r]) => `${nid}:${JSON.stringify(r.output)}`)
      .join('|');
    const hostsSig = hosts
      .map(
        (h) =>
          `${h.id}:${h.host}:${h.port}:${h.sshRouteMode ?? ''}:${h.status ?? ''}:${h.autoTagsJson ?? ''}:${h.factsJson?.length ?? 0}`,
      )
      .join(',');
    const effectiveHostIds =
      boundHostIds.length > 0
        ? boundHostIds
        : (currentWorkflow.targetHostIds ?? []).length > 0
          ? currentWorkflow.targetHostIds!
          : hosts[0]?.id
            ? [hosts[0].id]
            : [];
    const boundSig = effectiveHostIds.join(',');
    return `${currentWorkflow.id}|${execSig}|${locale}|${hostsSig}|${boundSig}|${testOutputSig}|probe:${probeRefreshTick}`;
  }, [currentWorkflow?.id, currentWorkflow?.targetHostIds, execSig, locale, hosts, boundHostIds, stepTestResults, probeRefreshTick]);

  const lastPlanWfIdRef = useRef<string>('');
  useEffect(() => {
    const wf = currentWorkflowRef.current;
    if (!wf || wf.nodes.length === 0) {
      lastPlanWfIdRef.current = '';
      setPlansByNodeId({});
      setPlansLoading(false);
      return;
    }
    let cancelled = false;
    const reqSeq = ++planReqSeqRef.current;
    const curBoundHostIds = boundHostIdsRef.current;
    const curHosts = hostsRef.current;
    const curTestResults = stepTestResultsRef.current;

    const priorStepOutputs: Record<string, Record<string, unknown>> = {};
    const curRun = selectedRunRef.current;
    if (curRun && curRun.workflowId === wf.id) {
      for (const st of curRun.steps ?? []) {
        if (st.nodeId && st.output && Object.keys(st.output).length > 0) {
          priorStepOutputs[st.nodeId] = st.output;
        }
      }
    }
    for (const [nid, res] of Object.entries(curTestResults)) {
      if (res.output && Object.keys(res.output).length > 0) {
        priorStepOutputs[nid] = res.output;
      }
    }

    const firstHostId = curBoundHostIds[0] || wf.targetHostIds?.[0] || curHosts[0]?.id || '';
    const inputs: Record<string, unknown> = {
      ...(firstHostId ? { targetHostId: firstHostId } : {}),
      hostIds:
        curBoundHostIds.length > 0
          ? curBoundHostIds
          : (wf.targetHostIds ?? []).length > 0
            ? wf.targetHostIds
            : firstHostId
              ? [firstHostId]
              : [],
    };

    const runPreview = async () => {
      setPlansLoading(true);
      try {
        const rawMap = await WorkflowApi.previewWorkflowPlan({
          workflow: wf,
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

    const isWorkflowSwitch = lastPlanWfIdRef.current !== wf.id;
    lastPlanWfIdRef.current = wf.id;
    const delayMs = isWorkflowSwitch ? 20 : 200;
    const timer = window.setTimeout(() => {
      void runPreview();
    }, delayMs);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [planTriggerSig, locale]);

  // Live per-sample-host preview inside StepDetailModal when multi-host user switches sample host
  useEffect(() => {
    const wf = currentWorkflowRef.current;
    if (!stepModalNodeId || !sampleHostId || !wf) {
      setSampleStepPlan(null);
      setSamplePlanLoading(false);
      return;
    }
    let cancelled = false;
    const reqSeq = ++samplePlanReqSeqRef.current;
    setSamplePlanLoading(true);
    void WorkflowApi.previewStepPlan({
      workflow: wf,
      nodeId: stepModalNodeId,
      sampleHostId,
      inputs: { targetHostId: sampleHostId, hostIds: boundHostIdsRef.current },
      locale,
    })
      .then((raw) => {
        if (cancelled || reqSeq !== samplePlanReqSeqRef.current) return;
        setSampleStepPlan(localizeStepPlanForLocale(normalizeStepExecutionPlan(raw), locale));
      })
      .catch(() => {
        if (!cancelled && reqSeq === samplePlanReqSeqRef.current) {
          setSampleStepPlan(null);
        }
      })
      .finally(() => {
        if (!cancelled && reqSeq === samplePlanReqSeqRef.current) {
          setSamplePlanLoading(false);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [stepModalNodeId, sampleHostId, execSig, boundHostIds, locale, probeRefreshTick]);

  // Live TrustDigest overview computation (drives topbar Trust Badge & Run CTA label; ignores cosmetic renames)
  const trustTriggerSig = useMemo(() => {
    if (!currentWorkflow) return '';
    return `${currentWorkflow.id}|${execSig}|${currentWorkflow.isTrusted ? '1' : '0'}|${currentWorkflow.trustedDigest ?? ''}|${currentWorkflow.isDraftFromChat ? '1' : '0'}|${locale}|probe:${probeRefreshTick}`;
  }, [
    currentWorkflow?.id,
    execSig,
    currentWorkflow?.isTrusted,
    currentWorkflow?.trustedDigest,
    currentWorkflow?.isDraftFromChat,
    locale,
    probeRefreshTick,
  ]);

  const lastTrustWfIdRef = useRef<string>('');
  useEffect(() => {
    const wf = currentWorkflowRef.current;
    if (!wf) {
      lastTrustWfIdRef.current = '';
      setTrustOverview(null);
      return;
    }
    let cancelled = false;
    const reqSeq = ++trustReqSeqRef.current;
    const isWorkflowSwitch = lastTrustWfIdRef.current !== wf.id;
    lastTrustWfIdRef.current = wf.id;
    const delayMs = isWorkflowSwitch ? 20 : 200;
    const timer = window.setTimeout(() => {
      void WorkflowApi.getTrustOverview(wf, locale)
        .then((raw) => {
          if (cancelled || reqSeq !== trustReqSeqRef.current) return;
          setTrustOverview(normalizeTrustOverview(raw));
        })
        .catch(() => {
          // Keep previous overview on transient errors
        });
    }, delayMs);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [trustTriggerSig, locale]);

  const isDirty = useMemo(() => {
    if (!currentWorkflow || !savedBaseline) return false;
    if (savedBaseline.id !== currentWorkflow.id) return false;
    return workflowSignature(currentWorkflow) !== savedBaseline.sig;
  }, [currentWorkflow, savedBaseline]);

  const hasWriteSteps = useMemo(() => {
    if (trustOverview) return trustOverview.hasMutatingSteps;
    return actionSteps.some((n) => {
      const p = plansByNodeId[n.id];
      if (p) return p.riskLevel === 'write_confirm' || p.requiresApproval;
      return n.type === 'sftp.render' || n.type === 'ssh.exec' || n.type === 'custom.node';
    });
  }, [trustOverview, actionSteps, plansByNodeId]);

  const hasAnyMutatingOrLocal = useMemo(() => {
    if (trustOverview) return trustOverview.hasMutatingSteps || trustOverview.hasLocalSteps;
    return hasWriteSteps;
  }, [trustOverview, hasWriteSteps]);

  const isTrustedForAutoRun = useMemo(() => {
    if (!currentWorkflow) return false;
    if (isDirty) return false;
    if (trustOverview) {
      if (!trustOverview.requiresTrust) return true;
      return Boolean(trustOverview.isTrusted && !trustOverview.scriptDrifted);
    }
    if (!hasAnyMutatingOrLocal) return true;
    return Boolean(currentWorkflow.isTrusted);
  }, [currentWorkflow, isDirty, trustOverview, hasAnyMutatingOrLocal]);

  const trustBadgeMeta = useMemo(() => {
    if (currentWorkflow?.isDraftFromChat) {
      return {
        dotClass: 'bg-[var(--rh-warning)]',
        textClass: 'text-[var(--rh-warning)]',
        label: t('workflow.trust.badgeDraft'),
        state: 'draft' as const,
      };
    }
    if (!hasAnyMutatingOrLocal) {
      return {
        dotClass: 'bg-[var(--rh-success)]',
        textClass: 'text-[var(--rh-success)]',
        label: t('workflow.trust.badgeReadOnly'),
        state: 'read_only' as const,
      };
    }
    if (trustOverview?.scriptDrifted) {
      return {
        dotClass: 'bg-[var(--rh-danger)]',
        textClass: 'text-[var(--rh-danger)]',
        label: t('workflow.trust.badgeDrifted'),
        state: 'drifted' as const,
      };
    }
    if (isTrustedForAutoRun) {
      return {
        dotClass: 'bg-[var(--rh-success)]',
        textClass: 'text-[var(--rh-success)]',
        label: t('workflow.trust.badgeTrusted'),
        state: 'trusted' as const,
      };
    }
    return {
      dotClass: 'bg-[var(--rh-warning)]',
      textClass: 'text-[var(--rh-warning)]',
      label: t('workflow.trust.badgeUntrusted'),
      state: 'untrusted' as const,
    };
  }, [currentWorkflow?.isDraftFromChat, hasAnyMutatingOrLocal, trustOverview?.scriptDrifted, isTrustedForAutoRun, locale]);

  const matchingDisplayedRun =
    selectedRun && currentWorkflow && selectedRun.workflowId === currentWorkflow.id
      ? selectedRun
      : null;

  const recentRunsForWorkflow = useMemo(() => {
    if (!currentWorkflow) return [];
    const filtered = runs.filter((r) => !r.workflowId || r.workflowId === currentWorkflow.id);
    if (matchingDisplayedRun && !filtered.some((r) => r.id === matchingDisplayedRun.id)) {
      return [matchingDisplayedRun, ...filtered];
    }
    return filtered;
  }, [runs, currentWorkflow, matchingDisplayedRun]);

  // --- Host Selector & Step Override Mutations ---

  const handleApplyHostSelector = (sel: HostSelector, resolved: ResolvedHostTarget[]) => {
    if (!currentWorkflow) return;
    const nextIds =
      sel.mode === 'static'
        ? [...(sel.hostIds ?? [])]
        : resolved.map((h) => h.id).filter(Boolean);
    const baseBound =
      sel.mode === 'static' ? bindPlaybookDefaultHosts(currentWorkflow, nextIds) : currentWorkflow;
    const nextWf: WorkflowDefinition = {
      ...baseBound,
      targetHostIds: sel.mode === 'static' ? nextIds : baseBound.targetHostIds,
      hostSelector: normalizeHostSelector(sel),
      batchFirstGuard:
        resolved.length > 1 && baseBound.batchFirstGuard === undefined
          ? true
          : baseBound.batchFirstGuard,
    };
    updateActiveDraft(nextWf);
    setResolvedPrimaryHosts(resolved);
    if (nextIds.length > 0) {
      setSelectedHostIds(nextIds);
    }
  };

  const handleSelectStepOverrideHost = (hostId: string | null) => {
    if (!currentWorkflow || hostModalTarget === 'playbook') return;
    const targetNode = currentWorkflow.nodes.find((n) => n.id === hostModalTarget);
    if (!targetNode) return;
    const nextConfig: Record<string, unknown> = { ...(targetNode.config ?? {}) };
    if (hostId) {
      nextConfig.hostRef = hostId;
      delete nextConfig.targetHostId;
      if (nextConfig.inputValues && typeof nextConfig.inputValues === 'object') {
        const iv = { ...(nextConfig.inputValues as Record<string, unknown>) };
        delete iv.targetHostId;
        nextConfig.inputValues = iv;
      }
    } else {
      delete nextConfig.hostRef;
      delete nextConfig.targetHostId;
      if (nextConfig.inputValues && typeof nextConfig.inputValues === 'object') {
        const iv = { ...(nextConfig.inputValues as Record<string, unknown>) };
        delete iv.targetHostId;
        nextConfig.inputValues = iv;
      }
    }
    handleUpdateNode(hostModalTarget, {
      hostId: hostId ?? undefined,
      config: nextConfig,
    });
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
      hostSelector: { mode: 'static', hostIds: initialHostIds, onlineOnly: true },
      batchFirstGuard: initialHostIds.length > 1,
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
    activeWorkflowIdRef.current = blank.id;
    setTestingNodeId(null);
    setExecTestNode(null);
    setStepModalNodeId(null);
    setActiveWorkflow(blank);
    setSavedBaseline(null);
    setSelectedRun(null);
    setStepTestResults({});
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
      const targetIds =
        explicitHostIds && explicitHostIds.length > 0
          ? explicitHostIds
          : selectedHostIds.length > 0
            ? selectedHostIds
            : hosts.slice(0, 1).map((h) => h.id);
      const customName = isZh ? tpl.nameZh : tpl.nameEn;
      const rawCloned = await WorkflowApi.cloneTemplate(tpl.id, customName, targetIds);
      const cloned = await localizeAndPersistClone(rawCloned, targetIds);
      setWorkflows((prev) => [cloned, ...prev.filter((w) => w.id !== cloned.id)]);
      selectWorkflowForEditing(cloned);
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
      const copy: WorkflowDefinition = normalizeWorkflowDefinition({
        ...structuredClone(wf),
        id: `wf_copy_${Date.now().toString(16)}_${Math.random().toString(16).slice(2, 5)}`,
        name: `${localizeWorkflowName(wf, locale, templates)} (${isZh ? '副本' : 'Copy'})`,
        isOfficial: false,
        isDraftFromChat: false,
        trustedDigest: '',
        trustedAt: '',
        isTrusted: false,
        cronEnabled: false,
      });
      const saved = normalizeWorkflowDefinition(await WorkflowApi.saveWorkflow(copy));
      setWorkflows((prev) => [saved, ...prev.filter((w) => w.id !== saved.id)]);
      selectWorkflowForEditing(saved);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleSaveWorkflow = async (
    overrideWf?: WorkflowDefinition,
  ): Promise<WorkflowDefinition | null> => {
    const target = overrideWf ?? currentWorkflow;
    if (!target || savingLockRef.current) return null;

    const report = validateWorkflowClient(target);
    if (!report.valid) {
      setValidationIssues(report.issues ?? []);
      setErrorMsg(report.issues?.[0]?.message || t('workflow.err.cycleDetected'));
      return null;
    }

    savingLockRef.current = true;
    setSaving(true);
    setErrorMsg('');
    try {
      const payload: WorkflowDefinition = target.isOfficial
        ? {
            ...target,
            id: `wf_custom_${Date.now().toString(16)}`,
            isOfficial: false,
            name: `${localizeWorkflowName(target, locale, templates)} (${isZh ? '自定义' : 'Custom'})`,
          }
        : target;
      const saved = normalizeWorkflowDefinition(await WorkflowApi.saveWorkflow(payload));
      setWorkflows((prev) => [saved, ...prev.filter((w) => w.id !== saved.id)]);
      setActiveWorkflow(saved);
      markCleanWorkflow(saved);
      setValidationIssues([]);
      setDraftBackup(null);
      setDraftSummary('');
      setJustSaved(true);
      if (savedBadgeTimerRef.current !== null) {
        window.clearTimeout(savedBadgeTimerRef.current);
      }
      savedBadgeTimerRef.current = window.setTimeout(() => {
        setJustSaved(false);
        savedBadgeTimerRef.current = null;
      }, 2400);
      return saved;
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
      return null;
    } finally {
      savingLockRef.current = false;
      setSaving(false);
    }
  };

  const handleDeleteWorkflow = async (wf: WorkflowDefinition) => {
    setDeletingWorkflowId(wf.id);
    setErrorMsg('');
    try {
      await WorkflowApi.deleteWorkflow(wf.id);
      const remaining = workflows.filter((w) => w.id !== wf.id);
      setWorkflows(remaining);
      if (currentWorkflow?.id === wf.id) {
        const next = remaining[0] ?? templates[0]?.definition ?? null;
        if (next) {
          selectWorkflowForEditing(next);
        } else {
          setActiveWorkflow(null);
          markCleanWorkflow(null);
        }
      }
      onCronSessionsChanged?.();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setDeletingWorkflowId(null);
    }
  };

  // Draft Review Banner actions (for /flow distilled drafts)
  const handleApproveSaveAndTrustDraft = async () => {
    if (!currentWorkflow || draftActionBusy) return;
    setDraftActionBusy(true);
    setErrorMsg('');
    try {
      const cleanedName = currentWorkflow.name
        .replace(/（对话固化）|\(Chat Draft\)|\(对话草稿\)/g, '')
        .trim();
      const draftToSave: WorkflowDefinition = {
        ...currentWorkflow,
        name: cleanedName || currentWorkflow.name,
        isDraftFromChat: false,
      };
      const saved = await handleSaveWorkflow(draftToSave);
      if (!saved) return;
      const overview = normalizeTrustOverview(
        await WorkflowApi.getTrustOverview(saved, locale),
      );
      setTrustOverview(overview);
      if (overview.currentDigest) {
        const trusted = normalizeWorkflowDefinition(
          await WorkflowApi.trustWorkflow(saved.id, overview.currentDigest),
        );
        setWorkflows((prev) => [trusted, ...prev.filter((w) => w.id !== trusted.id)]);
        setActiveWorkflow(trusted);
        markCleanWorkflow(trusted);
        const refreshed = normalizeTrustOverview(
          await WorkflowApi.getTrustOverview(trusted, locale),
        );
        setTrustOverview(refreshed);
      }
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setDraftActionBusy(false);
    }
  };

  const handleDiscardDraft = async () => {
    if (!currentWorkflow || draftActionBusy) return;
    setDraftActionBusy(true);
    try {
      await handleDeleteWorkflow(currentWorkflow);
    } finally {
      setDraftActionBusy(false);
    }
  };

  const handleToggleCron = async (
    wf: WorkflowDefinition,
    enabled: boolean,
    expr?: string,
  ) => {
    setBusyCronWorkflowId(wf.id);
    setErrorMsg('');
    try {
      const cronExpr = (expr ?? wf.cronExpr ?? '0 * * * *').trim() || '0 * * * *';
      const updated = normalizeWorkflowDefinition(
        await WorkflowApi.setCronEnabled(wf.id, cronExpr, enabled),
      );
      setWorkflows((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
      if (currentWorkflow?.id === updated.id) {
        setActiveWorkflow(updated);
        markCleanWorkflow(updated);
      }
      onCronSessionsChanged?.();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyCronWorkflowId(null);
    }
  };

  // --- TrustDigest, Wave 26 Pre-Flight 3-Way Fallback & Playbook Execution ---

  const isExplicitTruthyFlag = (val: unknown): boolean =>
    val === true || (typeof val === 'string' && val.trim().toLowerCase() === 'true');

  const workflowHasExplicitSkipProbe = (wf: WorkflowDefinition): boolean =>
    wf.nodes.some((n) => {
      const cfg = (n.config ?? {}) as Record<string, unknown>;
      const cid = n.customNodeId || n.inlineDef?.id || (typeof cfg.customNodeId === 'string' ? cfg.customNodeId : '');
      if (cid !== 'official.probe.cfsm' && n.id !== 'step5_cfsm') return false;
      const iv =
        cfg.inputValues && typeof cfg.inputValues === 'object'
          ? (cfg.inputValues as Record<string, unknown>)
          : {};
      return isExplicitTruthyFlag(cfg.skipProbeIfUnready) || isExplicitTruthyFlag(iv.skipProbeIfUnready);
    });

  const executeWorkflowNow = async (
    wf: WorkflowDefinition,
    opts?: { trustAndRun?: boolean; expectedDigest?: string; skipProbeIfUnready?: boolean },
  ) => {
    if (launchingLockRef.current) return;
    launchingLockRef.current = true;
    setLaunchingRun(true);
    setErrorMsg('');
    setTrustError(null);
    try {
      const hostIds =
        boundHostIds.length > 0
          ? boundHostIds
          : (wf.targetHostIds ?? []).length > 0
            ? wf.targetHostIds!
            : selectedHostIds;
      const firstHostId = hostIds[0] || '';
      const mode =
        wf.batchFirstGuard && hostIds.length > 1
          ? 'canary'
          : wf.defaultMode || (hostIds.length > 1 ? 'parallel' : 'serial');
      const skipProbe = Boolean(opts?.skipProbeIfUnready || workflowHasExplicitSkipProbe(wf));
      const run = normalizeRun(
        await WorkflowApi.runWorkflow({
          workflowId: wf.id,
          definition: wf,
          hostIds,
          inputs: {
            ...(firstHostId ? { targetHostId: firstHostId } : {}),
            hostIds,
            ...(skipProbe ? { skipProbeIfUnready: true } : {}),
          },
          mode,
          failPolicy: wf.defaultFailPolicy || 'stop_on_error',
          triggerSource: 'manual',
          trustAndRun: opts?.trustAndRun,
          expectedDigest: opts?.expectedDigest,
          ...(skipProbe ? { skipProbeIfUnready: true } : {}),
        }),
      );
      if (run.status === 'waiting_trust' && run.trustOverview) {
        setTrustOverview(run.trustOverview);
        setTrustModalOpen(true);
        return;
      }
      setTrustModalOpen(false);
      setExecTestNode(null);
      setSelectedRun(run);
      setRuns((prev) => [run, ...prev.filter((r) => r.id !== run.id)]);
      setExecModalOpen(true);

      if (opts?.trustAndRun && !wf.isOfficial) {
        try {
          const freshWf = normalizeWorkflowDefinition(await WorkflowApi.getWorkflow(wf.id));
          setWorkflows((prev) => prev.map((w) => (w.id === freshWf.id ? freshWf : w)));
          if (activeWorkflowIdRef.current === freshWf.id) {
            setActiveWorkflow(freshWf);
            markCleanWorkflow(freshWf);
          }
          const refreshedOverview = normalizeTrustOverview(
            await WorkflowApi.getTrustOverview(freshWf, locale),
          );
          setTrustOverview(refreshedOverview);
        } catch {
          // ignore secondary refresh failure
        }
      }
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setErrorMsg(msg);
      setTrustError(msg);
    } finally {
      launchingLockRef.current = false;
      setLaunchingRun(false);
    }
  };

  const handleRunPlaybookClick = async () => {
    if (!currentWorkflow || launchingLockRef.current) return;
    if (actionSteps.length === 0) {
      setErrorMsg(
        isZh ? '请先添加至少 1 个执行步骤。' : 'Please add at least 1 step before running.',
      );
      return;
    }

    let wfToRun = currentWorkflow;
    if (!wfToRun.isOfficial && isDirty) {
      const saved = await handleSaveWorkflow(wfToRun);
      if (!saved) return;
      wfToRun = saved;
    }

    setTrustError(null);
    try {
      const freshOverview = normalizeTrustOverview(
        await WorkflowApi.getTrustOverview(wfToRun, locale),
      );
      setTrustOverview(freshOverview);
      const explicitSkip = workflowHasExplicitSkipProbe(wfToRun);
      if (
        (freshOverview.requiresTrust && (!freshOverview.isTrusted || freshOverview.scriptDrifted)) ||
        (freshOverview.probeHubUnready && !explicitSkip)
      ) {
        setTrustModalOpen(true);
        return;
      }
      await executeWorkflowNow(wfToRun, explicitSkip ? { skipProbeIfUnready: true } : undefined);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleOpenTrustModal = async () => {
    if (!currentWorkflow) return;
    setTrustError(null);
    setTrustModalOpen(true);
    try {
      const fresh = normalizeTrustOverview(
        await WorkflowApi.getTrustOverview(currentWorkflow, locale),
      );
      setTrustOverview(fresh);
    } catch (e) {
      setTrustError(e instanceof Error ? e.message : String(e));
    }
  };

  const handleConfirmTrustAndRun = async (
    rememberTrust: boolean,
    opts?: { skipProbeIfUnready?: boolean },
  ) => {
    if (!currentWorkflow || !trustOverview) return;
    // Capture the exact digest reviewed by the operator BEFORE saving/running to preserve TOCTOU defense!
    const reviewedDigest = trustOverview.currentDigest;
    let wfToRun = currentWorkflow;
    if (!wfToRun.isOfficial && (isDirty || wfToRun.isDraftFromChat)) {
      const saved = await handleSaveWorkflow({ ...wfToRun, isDraftFromChat: false });
      if (!saved) return;
      wfToRun = saved;
    }
    setTrustBusy(true);
    try {
      await executeWorkflowNow(wfToRun, {
        trustAndRun: rememberTrust,
        expectedDigest: reviewedDigest,
        skipProbeIfUnready: opts?.skipProbeIfUnready,
      });
    } finally {
      setTrustBusy(false);
    }
  };

  const handleConfirmSkipProbeAndRun = async (rememberTrust: boolean) => {
    await handleConfirmTrustAndRun(rememberTrust, { skipProbeIfUnready: true });
  };

  const handleOpenProbeHubSettingsFromWorkflow = () => {
    setTrustModalOpen(false);
    setStepModalNodeId(null);
    setExecModalOpen(false);
    onOpenProbeHubSettings?.();
  };

  const handleInitFallbackProbeHub = async (hostId: string) => {
    if (!hostId || initFallbackHubBusy) return;
    setInitFallbackHubBusy(true);
    setTrustError(null);
    setErrorMsg('');
    try {
      const res = await ProbeApi.deployHostHub({
        hostId,
        confirmCaddyInit: true,
      });
      if (!res.ok) {
        const msg = res.message || (isZh ? '兜底探针中枢初始化失败' : 'Failed to initialize fallback probe hub');
        setTrustError(msg);
        setErrorMsg(msg);
        throw new Error(msg);
      }
      const freshHosts = await HostsApi.list().catch(() => []);
      if (freshHosts.length > 0) setHosts(freshHosts);
      setProbeRefreshTick((v) => v + 1);
      if (currentWorkflow) {
        try {
          const freshOverview = normalizeTrustOverview(
            await WorkflowApi.getTrustOverview(currentWorkflow, locale),
          );
          setTrustOverview(freshOverview);
        } catch {
          // secondary refresh handled by probeRefreshTick effect
        }
      }
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setTrustError(msg);
      setErrorMsg(msg);
      throw e instanceof Error ? e : new Error(msg);
    } finally {
      setInitFallbackHubBusy(false);
    }
  };

  const handleSkipProbeIfUnreadyOnNode = (nodeId: string) => {
    if (!currentWorkflow) return;
    const target = currentWorkflow.nodes.find((n) => n.id === nodeId);
    if (target) {
      const cfg = (target.config ?? {}) as Record<string, unknown>;
      const iv =
        cfg.inputValues && typeof cfg.inputValues === 'object'
          ? (cfg.inputValues as Record<string, unknown>)
          : {};
      if (!isExplicitTruthyFlag(cfg.skipProbeIfUnready) || !isExplicitTruthyFlag(iv.skipProbeIfUnready)) {
        handleUpdateNode(nodeId, {
          config: {
            ...cfg,
            skipProbeIfUnready: true,
            inputValues: {
              ...iv,
              skipProbeIfUnready: true,
            },
          },
        });
      }
    }
    setProbeRefreshTick((v) => v + 1);
  };

  const handleRunSkipProbeIfUnreadyFromExec = async () => {
    if (!currentWorkflow) return;
    await executeWorkflowNow(currentWorkflow, { skipProbeIfUnready: true });
  };

  const handleAttachStopLossGate = (
    afterNodeId: string,
    kind: 'ai_stop_early' | 'manual_pause',
  ) => {
    if (!currentWorkflow) return;
    const afterNode = currentWorkflow.nodes.find((n) => n.id === afterNodeId);
    const isSpeedStep =
      afterNode?.id === 'step4_speed' ||
      afterNode?.customNodeId === 'official.speedtest.nic' ||
      afterNode?.inlineDef?.id === 'official.speedtest.nic';
    const existingIds = new Set(currentWorkflow.nodes.map((n) => n.id));
    let nextId = kind === 'ai_stop_early' ? `ai_stoploss_${afterNodeId}` : `pause_stoploss_${afterNodeId}`;
    let suffix = 2;
    while (existingIds.has(nextId)) {
      nextId = `${kind === 'ai_stop_early' ? 'ai_stoploss' : 'pause_stoploss'}_${afterNodeId}_${suffix++}`;
    }

    const gateNode: WorkflowNode =
      kind === 'ai_stop_early'
        ? {
            id: nextId,
            type: 'ai.step',
            label: isZh
              ? isSpeedStep
                ? 'AI 测速止损判断'
                : 'AI IP 质量止损判断'
              : isSpeedStep
                ? 'AI Speed Stop-Loss Check'
                : 'AI IP Quality Stop-Loss Check',
            target: 'ai',
            position: { x: 48, y: 40 },
            ruleSummary: isZh
              ? isSpeedStep
                ? '速率偏慢时提前终止并跳过装探针'
                : '高风控或受限时提前终止并跳过后续部署'
              : isSpeedStep
                ? 'Stop early and skip probe install when speed is slow'
                : 'Stop early when IP risk is high or streaming is restricted',
            config: {
              stopOnFalse: true,
              prompt: isSpeedStep
                ? isZh
                  ? '评估上一步本机网卡快测结果。如速率偏慢或连接不可达，返回 decision="stop_early" 建议弃用并跳过装探针；否则继续执行。'
                  : 'Evaluate the previous isolated speedtest output. If speed is slow or unreachable, return decision="stop_early" to skip probe installation; otherwise continue.'
                : isZh
                  ? '评估上一步隐私 IP 检验结果。如风控偏高或严重受限，返回 decision="stop_early" 建议弃用并跳过后续部署与装探针；否则继续执行。'
                  : 'Evaluate the previous IP quality output. If risk is high or heavily restricted, return decision="stop_early" to stop before deployment; otherwise continue.',
            },
          }
        : {
            id: nextId,
            type: 'hitl.approve',
            label: isZh
              ? isSpeedStep
                ? '测速结果人工确认'
                : 'IP 质量人工确认'
              : isSpeedStep
                ? 'Speed Result Review'
                : 'IP Quality Review',
            target: 'memory',
            position: { x: 48, y: 40 },
            ruleSummary: isZh
              ? '人工确认结果后再继续后续部署与装探针'
              : 'Pause for operator review before continuing',
            config: {
              prompt: isZh
                ? isSpeedStep
                  ? '请确认本机网卡测速结果是否达标；不满意可直接取消并跳过安装探针。'
                  : '请确认 IP 类型、风控与解锁结果是否满意；不满意可直接取消跳过后续步骤。'
                : isSpeedStep
                  ? 'Review isolated speedtest metrics before installing the probe.'
                  : 'Review IP quality, risk score, and unlock matrix before deploying.',
            },
          };

    const nextWf = insertStepIntoWorkflow(
      currentWorkflow,
      gateNode,
      { kind: 'root', afterNodeId },
      locale,
    );
    updateActiveDraft(nextWf);
  };

  const handleTrustOnly = async () => {
    if (!currentWorkflow) return;
    setTrustBusy(true);
    setTrustError(null);
    try {
      const reviewedDigest = trustOverview?.currentDigest?.trim() || '';
      let wfTarget = currentWorkflow;
      if (!wfTarget.isOfficial && (isDirty || wfTarget.isDraftFromChat)) {
        const saved = await handleSaveWorkflow({ ...wfTarget, isDraftFromChat: false });
        if (!saved) return;
        wfTarget = saved;
      }
      const expectedDigest =
        reviewedDigest ||
        normalizeTrustOverview(await WorkflowApi.getTrustOverview(wfTarget, locale)).currentDigest;
      const trusted = normalizeWorkflowDefinition(
        await WorkflowApi.trustWorkflow(wfTarget.id, expectedDigest),
      );
      setWorkflows((prev) => [trusted, ...prev.filter((w) => w.id !== trusted.id)]);
      setActiveWorkflow(trusted);
      markCleanWorkflow(trusted);
      const refreshed = normalizeTrustOverview(
        await WorkflowApi.getTrustOverview(trusted, locale),
      );
      setTrustOverview(refreshed);
      setTrustModalOpen(false);
    } catch (e) {
      setTrustError(e instanceof Error ? e.message : String(e));
    } finally {
      setTrustBusy(false);
    }
  };

  const handleRevokeTrust = async () => {
    if (!currentWorkflow) return;
    setTrustBusy(true);
    setTrustError(null);
    try {
      const updated = normalizeWorkflowDefinition(
        await WorkflowApi.revokeWorkflowTrust(currentWorkflow.id),
      );
      setWorkflows((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
      setActiveWorkflow(updated);
      markCleanWorkflow(updated);
      const refreshed = normalizeTrustOverview(
        await WorkflowApi.getTrustOverview(updated, locale),
      );
      setTrustOverview(refreshed);
      setTrustModalOpen(false);
    } catch (e) {
      setTrustError(e instanceof Error ? e.message : String(e));
    } finally {
      setTrustBusy(false);
    }
  };

  // Wave 17 Launch Modal submission handlers (kept for Host Overview -> 5-Step Provisioning handoff)
  const handleLaunchSingleFromModal = async (
    inputs: Record<string, unknown>,
    hostIds: string[],
  ) => {
    const wf = launchModalWorkflow ?? currentWorkflow;
    if (!wf || launchingLockRef.current) return;
    launchingLockRef.current = true;
    setLaunchingRun(true);
    setErrorMsg('');
    try {
      const run = normalizeRun(
        await WorkflowApi.runWorkflow({
          workflowId: wf.id,
          definition: wf,
          inputs,
          hostIds,
          mode: wf.defaultMode || 'canary',
          failPolicy: wf.defaultFailPolicy || 'stop_on_error',
          triggerSource: 'manual',
          trustAndRun: false,
        }),
      );
      setLaunchModalOpen(false);
      if (run.status === 'waiting_trust' && run.trustOverview) {
        setTrustOverview(run.trustOverview);
        setTrustModalOpen(true);
        return;
      }
      setExecTestNode(null);
      setSelectedRun(run);
      setRuns((prev) => [run, ...prev.filter((r) => r.id !== run.id)]);
      setExecModalOpen(true);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      launchingLockRef.current = false;
      setLaunchingRun(false);
    }
  };

  const handleLaunchBatchFromModal = async (batchInputs: Record<string, unknown>[]) => {
    const wf = launchModalWorkflow ?? currentWorkflow;
    if (!wf || launchingLockRef.current) return;
    launchingLockRef.current = true;
    setLaunchingRun(true);
    setErrorMsg('');
    try {
      const batch = await WorkflowApi.startBatchRun({
        workflowId: wf.id,
        batchInputs,
        definition: wf,
      });
      const normBatch = (batch.runs ?? []).map((r) => normalizeRun(r));
      setLaunchModalOpen(false);
      setExecTestNode(null);
      if (normBatch[0]) {
        setSelectedRun(normBatch[0]);
        setRuns((prev) => [
          ...normBatch,
          ...prev.filter((r) => !normBatch.some((nr) => nr.id === r.id)),
        ]);
      }
      setExecModalOpen(true);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      launchingLockRef.current = false;
      setLaunchingRun(false);
    }
  };

  // --- Step Authoring Handlers ---

  const handleInsertNode = (node: WorkflowNode) => {
    if (!currentWorkflow) return;
    const nextWf = insertStepIntoWorkflow(currentWorkflow, node, { kind: 'root' }, locale);
    updateActiveDraft(nextWf);
    setSelectedNodeId(node.id);
    setAddStepModalOpen(false);
    // Match v6.1: open StepDetailModal immediately on the newly added step!
    setSampleHostId('');
    setStepModalNodeId(node.id);
  };

  const handleUpdateNode = (nodeId: string, patch: Partial<WorkflowNode>) => {
    if (!currentWorkflow) return;
    const nextWf = updateStepInWorkflow(currentWorkflow, nodeId, patch);
    updateActiveDraft(nextWf);
  };

  const handleDeleteNode = (nodeId: string) => {
    if (!currentWorkflow) return;
    const nextWf = deleteStepFromWorkflow(currentWorkflow, nodeId);
    updateActiveDraft(nextWf);
    if (stepModalNodeId === nodeId) {
      setStepModalNodeId(null);
    }
    if (selectedNodeId === nodeId) {
      setSelectedNodeId(getOrderedActionSteps(nextWf, locale)[0]?.id ?? '');
    }
    setStepTestResults((prev) => {
      if (!(nodeId in prev)) return prev;
      const next = { ...prev };
      delete next[nodeId];
      return next;
    });
  };

  const handleReorderStep = (nodeId: string, direction: 'up' | 'down') => {
    if (!currentWorkflow) return;
    const nextWf = reorderWorkflowStep(currentWorkflow, nodeId, direction, locale);
    updateActiveDraft(nextWf);
  };

  const handleDropLocalPath = async (localPath: string) => {
    if (!currentWorkflow || !localPath.trim()) return;
    let meta: LocalScriptMeta | null = null;
    try {
      meta = await WorkflowApi.inspectLocalScriptMeta(localPath.trim(), false);
    } catch {
      meta = null;
    }
    const newStep = createStepFromLocalPath(localPath.trim(), {
      isDir: meta?.isDir ?? false,
      interpreter: meta?.detectedInterpreter as ScriptInterpreter | undefined,
      locale,
      existingIds: new Set(currentWorkflow.nodes.map((n) => n.id)),
    });
    handleInsertNode(newStep);
  };

  const handleGenerateStepFromPrompt = async (
    req: GenerateStepRequest,
  ): Promise<GenerateStepDraft> => {
    return WorkflowApi.generateStepFromPrompt({
      ...req,
      targetHostId: req.targetHostId || boundHostIds[0] || hosts[0]?.id,
      hostIds: req.hostIds && req.hostIds.length > 0 ? req.hostIds : boundHostIds,
      locale: req.locale || locale,
    });
  };

  // --- Single-Step Test & Execution Modal Actions ---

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
    testStepLockRef.current = true;
    const reqSeq = ++testStepReqSeqRef.current;
    const switchEpoch = workflowSwitchEpochRef.current;
    const originWfId = currentWorkflow.id;

    setStepModalNodeId(null);
    setExecTestNode(node);
    setTestingNodeId(node.id);
    setExecModalOpen(true);
    setErrorMsg('');

    try {
      const priorStepOutputs: Record<string, Record<string, unknown>> = {};
      if (selectedRun && selectedRun.workflowId === currentWorkflow.id) {
        for (const st of selectedRun.steps ?? []) {
          if (st.nodeId && st.output && Object.keys(st.output).length > 0) {
            priorStepOutputs[st.nodeId] = st.output;
          }
        }
      }
      for (const [nid, res] of Object.entries(stepTestResults)) {
        if (res.output && Object.keys(res.output).length > 0) {
          priorStepOutputs[nid] = res.output;
        }
      }
      const targetHostId =
        opts?.targetHostId ||
        node.hostId ||
        (typeof node.config?.hostRef === 'string' && !node.config.hostRef.includes('{{')
          ? node.config.hostRef
          : '') ||
        boundHostIds[0] ||
        selectedHostIds[0] ||
        hosts[0]?.id ||
        '';
      const result = await WorkflowApi.testStep({
        workflowId: currentWorkflow.id,
        node,
        targetHostId: targetHostId || undefined,
        inputs: {
          ...(targetHostId ? { targetHostId } : {}),
          hostIds: boundHostIds.length > 0 ? boundHostIds : selectedHostIds,
        },
        priorStepOutputs,
        confirmed: Boolean(opts?.confirmed),
        approvalId: opts?.approvalId,
        tweakValues: opts?.tweakValues,
      });
      if (
        reqSeq !== testStepReqSeqRef.current ||
        switchEpoch !== workflowSwitchEpochRef.current ||
        activeWorkflowIdRef.current !== originWfId
      ) {
        return;
      }
      setStepTestResults((prev) => ({ ...prev, [node.id]: result }));
    } catch (e) {
      if (
        reqSeq === testStepReqSeqRef.current &&
        switchEpoch === workflowSwitchEpochRef.current &&
        activeWorkflowIdRef.current === originWfId
      ) {
        setStepTestResults((prev) => ({
          ...prev,
          [node.id]: {
            runId: `err_${Date.now()}`,
            nodeId: node.id,
            status: 'failed',
            durationMs: 0,
            error: e instanceof Error ? e.message : String(e),
          },
        }));
      }
    } finally {
      testStepLockRef.current = false;
      if (reqSeq === testStepReqSeqRef.current) {
        setTestingNodeId(null);
      }
    }
  };

  const handleRejectStepApproval = async (approvalId: string) => {
    setStepTestResults((prev) => {
      const next: Record<string, TestStepResult> = {};
      for (const [k, v] of Object.entries(prev)) {
        if (v.approval?.approvalId !== approvalId) next[k] = v;
      }
      return next;
    });
  };

  const handleResolveRunApproval = async (req: ResolveApprovalRequest) => {
    setResolvingApproval(true);
    setErrorMsg('');
    try {
      const updated = normalizeRun(await WorkflowApi.resolveApproval(req));
      setSelectedRun(updated);
      setRuns((prev) => [updated, ...prev.filter((r) => r.id !== updated.id)]);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setResolvingApproval(false);
    }
  };

  const handleRetryFailedHosts = async (runId: string) => {
    setRetryingFailedHosts(true);
    setErrorMsg('');
    try {
      const updated = normalizeRun(await WorkflowApi.retryFailedHosts(runId));
      setExecTestNode(null);
      setSelectedRun(updated);
      setRuns((prev) => [updated, ...prev.filter((r) => r.id !== updated.id)]);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setRetryingFailedHosts(false);
    }
  };

  const handleRerunFromNode = async (runId: string, nodeId: string) => {
    setErrorMsg('');
    try {
      const nextRun = normalizeRun(await WorkflowApi.rerunFromNode({ runId, nodeId }));
      setExecTestNode(null);
      setSelectedRun(nextRun);
      setRuns((prev) => [nextRun, ...prev.filter((r) => r.id !== nextRun.id)]);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleSelectExecutionRun = async (runId: string) => {
    setExecTestNode(null);
    const hit = runs.find((r) => r.id === runId);
    if (hit) setSelectedRun(hit);
    try {
      const fresh = normalizeRun(await WorkflowApi.getRunDetail(runId));
      setSelectedRun(fresh);
      setRuns((prev) => [fresh, ...prev.filter((r) => r.id !== fresh.id)]);
    } catch {
      // keep local hit
    }
  };

  const handleSaveAsFavorite = async (def: CustomNodeDef) => {
    setErrorMsg('');
    try {
      const saved = normalizeCustomNodeDef(await WorkflowApi.saveCustomNode(def));
      setCustomNodes((prev) => [saved, ...prev.filter((c) => c.id !== saved.id)]);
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

  const handleOpenAgentRescue = (payload: WorkflowAgentHandoffPayload) => {
    setExecModalOpen(false);
    const localizedName = localizeWorkflowName(
      { name: payload.workflowName },
      locale,
      templates,
    );
    const errorPart = payload.error ? `\n\nError: ${payload.error}` : '';
    const logsPart = payload.logsExcerpt ? `\n\nLogs:\n${payload.logsExcerpt.slice(-800)}` : '';
    onAskAgent({
      hostIds: payload.hostId
        ? [payload.hostId]
        : boundHostIds.length > 0
          ? boundHostIds
          : selectedHostIds,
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

  // Active StepDetailModal node lookup
  const activeStepModalIndex = stepModalNodeId
    ? actionSteps.findIndex((s) => s.id === stepModalNodeId)
    : -1;
  const activeStepModalNode =
    stepModalNodeId && currentWorkflow
      ? currentWorkflow.nodes.find((n) => n.id === stepModalNodeId) ?? null
      : null;
  const activeStepModalPlan =
    stepModalNodeId
      ? sampleHostId && sampleStepPlan
        ? sampleStepPlan
        : plansByNodeId[stepModalNodeId] ?? null
      : null;

  const cronLabel = formatCronButtonLabel(currentWorkflow, locale);
  const cronLabelIsAscii = !hasCjk(cronLabel) && Boolean(currentWorkflow?.cronEnabled);
  const showBatchGuardrail = resolvedPrimaryHosts.length > 1 && hasWriteSteps;
  const dynamicRuleLabel = formatDynamicRuleLabel(effectiveSelector, isZh);

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col" data-testid="workflow-workspace">
      {/* v6.1 Minimal Single-Row 44px Header: Sidebar Toggle | Title | Trust Badge | Cron | Runs | Save | Run | AI Assistant */}
      <header className="rh-pane-header flex-nowrap gap-2 px-3 py-1.5">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <Button
            type="button"
            size="icon"
            variant="outline"
            aria-label={
              sidebarCollapsed ? t('workflow.sidebar.expand') : t('workflow.sidebar.collapse')
            }
            aria-expanded={!sidebarCollapsed}
            data-testid="wf-topbar-sidebar-toggle-btn"
            onClick={() => setSidebarCollapsed((v) => !v)}
            className="h-7 w-7 shrink-0"
          >
            {sidebarCollapsed ? (
              <PanelLeftOpenIcon className="h-3.5 w-3.5" />
            ) : (
              <PanelLeftCloseIcon className="h-3.5 w-3.5" />
            )}
          </Button>

          {currentWorkflow && (
            <Input
              value={activeWorkflowTitle}
              readOnly={Boolean(currentWorkflow.isOfficial)}
              aria-label={isZh ? '流程名称' : 'Playbook name'}
              data-testid="wf-title-input"
              onChange={(e) => {
                if (currentWorkflow.isOfficial) return;
                updateActiveDraft({ ...currentWorkflow, name: e.target.value });
              }}
              className="h-7 max-w-[260px] min-w-[110px] border-transparent bg-transparent px-1.5 text-[13.5px] font-semibold text-[var(--rh-text-primary)] hover:border-[var(--rh-border-subtle)] focus-visible:border-[var(--rh-primary)] focus-visible:bg-[var(--rh-bg-surface)]"
            />
          )}

          {currentWorkflow && (
            <button
              type="button"
              data-testid="wf-trust-badge-btn"
              data-trust-state={trustBadgeMeta.state}
              onClick={() => void handleOpenTrustModal()}
              aria-label={trustBadgeMeta.label}
              className="hidden h-6 shrink-0 cursor-pointer items-center gap-1.5 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] px-2.5 text-[11px] font-medium transition-colors hover:border-[var(--rh-primary)] sm:inline-flex"
            >
              <span
                className={cn('h-1.5 w-1.5 shrink-0 rounded-full', trustBadgeMeta.dotClass)}
                aria-hidden="true"
              />
              <span className={cn('truncate', trustBadgeMeta.textClass)}>
                {trustBadgeMeta.label}
              </span>
            </button>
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
          {/* 1. Simple Cron Schedule Button */}
          {currentWorkflow && !currentWorkflow.isOfficial && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              aria-label={t('workflow.cronModal.title')}
              data-testid="wf-cron-btn"
              onClick={() => {
                setCronExprDraft(currentWorkflow.cronEnabled ? currentWorkflow.cronExpr || '0 * * * *' : '');
                setCronModalOpen(true);
              }}
              className="hidden gap-1 lg:inline-flex"
            >
              <ClockIcon
                className={cn(
                  'h-3 w-3 shrink-0',
                  currentWorkflow.cronEnabled
                    ? 'text-[var(--rh-primary)]'
                    : 'text-[var(--rh-text-muted)]',
                )}
              />
              <span className={cn(cronLabelIsAscii && 'mono')}>{cronLabel}</span>
            </Button>
          )}

          {/* 2. Execution Records Button -> Opens ExecutionModal (Modal D) */}
          <Button
            type="button"
            size="xs"
            variant="outline"
            aria-label={t('workflow.runbook.drawerLogsBtn')}
            data-testid="wf-exec-history-btn"
            onClick={() => {
              setExecTestNode(null);
              setExecModalOpen(true);
            }}
            className="gap-1.5"
          >
            <HistoryIcon className="h-3 w-3 text-[var(--rh-text-muted)]" />
            <span>{isZh ? '执行记录' : 'Runs'}</span>
            {matchingDisplayedRun && (
              <Badge
                variant={runStatusBadgeVariant(matchingDisplayedRun.status)}
                className="px-1.5 py-0 text-[10px]"
                data-testid="wf-exec-status-pill"
              >
                {localizeRunStatus(locale, matchingDisplayedRun.status)}
              </Badge>
            )}
          </Button>

          {/* 3. Save */}
          <Button
            type="button"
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
            <span>{saving ? t('workflow.status.saving') : t('workflow.action.saveWorkflow')}</span>
          </Button>

          {/* 4. Primary Run Button (Auto Run vs Review & Run) */}
          <Button
            type="button"
            size="xs"
            variant="primary"
            disabled={launchingRun || !currentWorkflow}
            aria-label={
              isTrustedForAutoRun
                ? t('workflow.trust.runAutoBtn')
                : t('workflow.trust.runReviewBtn')
            }
            data-testid="wf-run-all-btn"
            onClick={() => void handleRunPlaybookClick()}
          >
            {launchingRun ? (
              <Loader2 className="h-3 w-3 animate-spin" />
            ) : (
              <PlayIcon className="h-3 w-3" />
            )}
            <span>
              {launchingRun
                ? t('workflow.status.running')
                : isTrustedForAutoRun
                  ? t('workflow.trust.runAutoBtn')
                  : t('workflow.trust.runReviewBtn')}
            </span>
          </Button>

          {/* 5. AI Assistant Drawer Toggle */}
          <Button
            type="button"
            size="xs"
            variant={agentDrawerOpen ? 'agent' : 'outline'}
            aria-label={isZh ? 'AI 助手' : 'AI Assistant'}
            aria-pressed={agentDrawerOpen}
            data-testid="wf-toggle-agent-btn"
            onClick={() => {
              if (onToggleAgentDrawer) {
                onToggleAgentDrawer();
              } else {
                onAskAgent({
                  hostIds: boundHostIds.length > 0 ? boundHostIds : selectedHostIds,
                  prompt: '',
                  workflowId: currentWorkflow?.id,
                  workflowName: activeWorkflowTitle || undefined,
                  suppressSeedCard: true,
                });
              }
            }}
            className="gap-1"
          >
            <BotIcon className="h-3.5 w-3.5" />
            <span>{isZh ? 'AI 助手' : 'AI Assistant'}</span>
          </Button>
        </div>
      </header>

      {/* Legacy Agent Hot-Preview Draft Banner (`workflow:draft_preview`) */}
      {draftBackup && (
        <div className="rh-banner" data-testid="workflow-draft-preview-banner">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="agent">{t('workflow.preview.badge')}</Badge>
            <span className="text-[12px] text-[var(--rh-text-primary)]">{draftSummary}</span>
          </div>
          <div className="flex items-center gap-1.5">
            <Button
              type="button"
              size="xs"
              variant="primary"
              data-testid="wf-draft-save-btn"
              onClick={() => void handleSaveWorkflow()}
            >
              {t('workflow.preview.save')}
            </Button>
            <Button
              type="button"
              size="xs"
              variant="outline"
              data-testid="wf-draft-undo-btn"
              onClick={() => {
                setActiveWorkflow(draftBackup);
                markCleanWorkflow(draftBackup);
                setDraftBackup(null);
                setDraftSummary('');
              }}
            >
              {t('workflow.preview.undo')}
            </Button>
          </div>
        </div>
      )}

      {/* Main 2-Column Body: Slim 208px Sidebar + Spacious Centered Playbook Column */}
      <div className="flex min-h-0 flex-1 overflow-hidden">
        <WorkflowSidebar
          locale={locale}
          workflows={workflows}
          hosts={hosts}
          templates={templates}
          runs={runs}
          selectedWorkflowId={currentWorkflow?.id ?? ''}
          collapsed={sidebarCollapsed}
          onToggleCollapse={() => setSidebarCollapsed((v) => !v)}
          busyCronWorkflowId={busyCronWorkflowId}
          deletingWorkflowId={deletingWorkflowId}
          onSelectWorkflow={(wf) => selectWorkflowForEditing(wf)}
          onNewPlaybook={() => setNewPlaybookOpen(true)}
          onDuplicateWorkflow={handleDuplicateWorkflow}
          onToggleCron={handleToggleCron}
          onDeleteWorkflow={handleDeleteWorkflow}
        />

        <main className="min-h-0 min-w-0 flex-1 overflow-y-auto px-5 py-5 sm:px-8">
          <div className="mx-auto flex w-full max-w-[680px] flex-col gap-4">
            {errorMsg && (
              <Alert variant="danger" data-testid="wf-error-banner">
                <AlertTriangleIcon className="h-4 w-4 shrink-0" />
                <span className="min-w-0 flex-1 text-[12px]">{errorMsg}</span>
                <Button
                  type="button"
                  size="icon"
                  variant="ghost"
                  aria-label={t('core.agent.capsModal.close')}
                  onClick={() => setErrorMsg('')}
                  className="h-6 w-6"
                >
                  <XIcon className="h-3.5 w-3.5" />
                </Button>
              </Alert>
            )}

            {/* Wave 25 /flow Distilled Draft Review Banner */}
            {currentWorkflow?.isDraftFromChat && (
              <section
                data-testid="wf-draft-review-banner"
                className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--rh-primary)] bg-[var(--rh-bg-elevated)] px-4 py-3 text-[12px]"
              >
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex items-center gap-1.5 font-semibold text-[var(--rh-primary)]">
                    <ShieldCheckIcon className="h-3.5 w-3.5 shrink-0" />
                    <span>{t('workflow.draftBanner.title')}</span>
                  </div>
                  <p className="m-0 text-[11.5px] leading-relaxed text-[var(--rh-text-muted)]">
                    {t('workflow.draftBanner.desc')}
                  </p>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={draftActionBusy}
                    data-testid="wf-draft-discard-btn"
                    onClick={() => void handleDiscardDraft()}
                  >
                    <Trash2Icon className="h-3 w-3" />
                    <span>{t('workflow.draftBanner.discardBtn')}</span>
                  </Button>
                  <Button
                    type="button"
                    size="xs"
                    variant="primary"
                    disabled={draftActionBusy}
                    data-testid="wf-draft-approve-save-btn"
                    onClick={() => void handleApproveSaveAndTrustDraft()}
                  >
                    {draftActionBusy ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                      <CheckIcon className="h-3 w-3" />
                    )}
                    <span>{t('workflow.draftBanner.approveSaveBtn')}</span>
                  </Button>
                </div>
              </section>
            )}

            {/* Scalable Constant-1-Row Target Host Bar + Optional Multi-Host Write Guardrail */}
            {currentWorkflow && (
              <section
                className="overflow-hidden rounded-xl border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)]"
                data-testid="playbook-hosts-bar"
              >
                <div className="flex items-center justify-between gap-3 px-4 py-3">
                  <div className="flex min-w-0 flex-1 items-center gap-2.5">
                    <span className="inline-flex shrink-0 items-center gap-1.5 text-[12px] font-medium text-[var(--rh-text-muted)]">
                      <ServerIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                      <span>{t('workflow.hostsBar.label')}</span>
                    </span>

                    <div
                      className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden"
                      data-testid="playbook-hosts-summary"
                    >
                      {effectiveSelector.mode === 'dynamic' ? (
                        <span
                          data-testid="playbook-hosts-dynamic-pill"
                          className="inline-flex min-w-0 items-center gap-1.5 truncate rounded-md border border-[var(--rh-primary)] bg-[var(--rh-primary-soft)]/35 px-2.5 py-1 text-[12px] font-medium text-[var(--rh-primary)]"
                        >
                          <span
                            className="h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--rh-primary)]"
                            aria-hidden="true"
                          />
                          <span className="truncate">
                            {t('workflow.hostsBar.dynamicSummary', {
                              rule: dynamicRuleLabel,
                              count: resolvedPrimaryHosts.length,
                            })}
                          </span>
                        </span>
                      ) : resolvedPrimaryHosts.length === 0 ? (
                        <span className="truncate text-[12px] text-[var(--rh-warning)]">
                          {t('workflow.hostsBar.unbound')}
                        </span>
                      ) : (
                        <>
                          {resolvedPrimaryHosts.slice(0, 2).map((h) => {
                            const safeAddr =
                              h.address && !hasCjk(h.address) ? stripCjkInMono(h.address) : '';
                            const online = !h.missing && isHostOnline(h.status);
                            return (
                              <span
                                key={h.id}
                                data-testid={`playbook-host-chip-${h.id}`}
                                className="inline-flex shrink-0 items-center gap-1.5 rounded-md border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] px-2.5 py-1 text-[12px]"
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
                          {resolvedPrimaryHosts.length > 2 && (
                            <span
                              data-testid="playbook-hosts-overflow-chip"
                              className="shrink-0 rounded-md bg-[var(--rh-bg-subtle)] px-2 py-1 text-[11.5px] font-medium text-[var(--rh-text-primary)]"
                            >
                              {t('workflow.hostsBar.moreHostsCount', {
                                count: resolvedPrimaryHosts.length - 2,
                              })}
                            </span>
                          )}
                        </>
                      )}
                    </div>
                  </div>

                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="playbook-hosts-picker-btn"
                    onClick={() => {
                      setHostModalTarget('playbook');
                      setHostModalOpen(true);
                    }}
                    className="shrink-0 gap-1"
                  >
                    <span>{t('workflow.hostsBar.switchBtn')}</span>
                    <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                      ({hosts.length})
                    </span>
                  </Button>
                </div>

                {/* Optional Multi-Host Write Batch-First Guardrail */}
                {showBatchGuardrail && resolvedPrimaryHosts[0] && (
                  <div
                    data-testid="playbook-batch-guardrail-bar"
                    className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)] px-4 py-2 text-[11.5px]"
                  >
                    <label className="flex cursor-pointer items-center gap-2 text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]">
                      <Checkbox
                        checked={Boolean(currentWorkflow.batchFirstGuard)}
                        data-testid="playbook-batch-first-check"
                        onCheckedChange={(checked) =>
                          updateActiveDraft({
                            ...currentWorkflow,
                            batchFirstGuard: Boolean(checked),
                          })
                        }
                      />
                      <span>
                        {t('workflow.hostsBar.batchGuardText', {
                          firstHost: resolvedPrimaryHosts[0].name,
                          restCount: resolvedPrimaryHosts.length - 1,
                        })}
                      </span>
                    </label>
                    <span className="shrink-0 text-[11px] text-[var(--rh-text-muted)]">
                      {t('workflow.hostsBar.hostIsolatedNote')}
                    </span>
                  </div>
                )}
              </section>
            )}

            {/* Environment-Grouped Ultra-Clean Step Rows */}
            {currentWorkflow && (
              <RunbookFlowView
                locale={locale}
                workflow={currentWorkflow}
                blocks={blocks}
                customNodes={customNodes}
                hosts={hosts}
                resolvedPrimaryHosts={resolvedPrimaryHosts}
                plansByNodeId={plansByNodeId}
                selectedNodeId={selectedNodeId}
                validationIssues={validationIssues}
                readOnly={false}
                onOpenStepDetail={(nid) => {
                  setSelectedNodeId(nid);
                  setSampleHostId('');
                  setSampleStepPlan(null);
                  setStepModalNodeId(nid);
                }}
                onOpenAddStep={() => setAddStepModalOpen(true)}
              />
            )}
          </div>
        </main>
      </div>

      {/* MODAL A: Scalable Host Selector (Playbook Static/Dynamic OR Per-Step Override) */}
      <HostSelectorModal
        open={hostModalOpen}
        onOpenChange={setHostModalOpen}
        locale={locale}
        hosts={hosts}
        mode={hostModalTarget === 'playbook' ? 'playbook' : 'step-override'}
        selector={effectiveSelector}
        selectedHostIds={
          effectiveSelector.mode === 'static'
            ? (effectiveSelector.hostIds ?? boundHostIds)
            : boundHostIds
        }
        overrideHostId={
          hostModalTarget !== 'playbook'
            ? currentWorkflow?.nodes.find((n) => n.id === hostModalTarget)?.hostId || ''
            : ''
        }
        onApplySelector={handleApplyHostSelector}
        onSelectOverrideHost={handleSelectStepOverrideHost}
      />

      {/* MODAL B: Focused Step Detail Window (lazy-loaded on first open) */}
      {currentWorkflow && Boolean(stepModalNodeId && activeStepModalNode) && (
        <Suspense fallback={null}>
          <LazyStepDetailModal
            open={true}
            onOpenChange={(nextOpen) => {
              if (!nextOpen) {
                setStepModalNodeId(null);
                setSampleHostId('');
                setSampleStepPlan(null);
              }
            }}
            locale={locale}
            workflow={currentWorkflow}
            node={activeStepModalNode}
            stepIndex={Math.max(0, activeStepModalIndex)}
            totalCount={actionSteps.length}
            canMoveUp={activeStepModalIndex > 0}
            canMoveDown={
              activeStepModalIndex >= 0 && activeStepModalIndex < actionSteps.length - 1
            }
            blocks={blocks}
            hosts={hosts}
            playbookResolvedHosts={resolvedPrimaryHosts}
            connectors={connectors}
            customNodes={customNodes}
            allWorkflows={workflows}
            providers={providers}
            terminalSnippets={terminalSnippets}
            plan={activeStepModalPlan}
            planLoading={sampleHostId ? samplePlanLoading : plansLoading}
            sampleHostId={sampleHostId}
            onChangeSampleHostId={setSampleHostId}
            stepTestResults={stepTestResults}
            latestRun={matchingDisplayedRun}
            validationIssues={
              activeStepModalNode
                ? validationIssues.filter((i) => i.nodeId === activeStepModalNode.id)
                : []
            }
            onUpdateNode={(patch) => {
              if (activeStepModalNode) {
                handleUpdateNode(activeStepModalNode.id, patch);
              }
            }}
            onDeleteNode={() => {
              if (activeStepModalNode) {
                handleDeleteNode(activeStepModalNode.id);
              }
            }}
            onMoveUp={
              activeStepModalNode
                ? () => handleReorderStep(activeStepModalNode.id, 'up')
                : undefined
            }
            onMoveDown={
              activeStepModalNode
                ? () => handleReorderStep(activeStepModalNode.id, 'down')
                : undefined
            }
            onOpenHostOverride={(nid) => {
              setHostModalTarget(nid);
              setHostModalOpen(true);
            }}
            onTestStep={(node, opts) => void handleTestStep(node, opts)}
            onSaveAsFavorite={handleSaveAsFavorite}
            onResetOfficialDefault={handleResetOfficialDefault}
            onInspectLocalPath={(path, isDir) => WorkflowApi.inspectLocalScriptMeta(path, isDir)}
            onPickLocalPath={(mode) => WorkflowApi.pickLocalScriptPath(mode)}
            onGenerateStepFromPrompt={handleGenerateStepFromPrompt}
            onOpenProbeHubSettings={handleOpenProbeHubSettingsFromWorkflow}
            onInitFallbackProbeHub={handleInitFallbackProbeHub}
            initFallbackHubBusy={initFallbackHubBusy}
            onSkipProbeIfUnready={handleSkipProbeIfUnreadyOnNode}
            onAttachStopLossGate={handleAttachStopLossGate}
          />
        </Suspense>
      )}

      {/* MODAL C: One-Time TrustDigest Overview Confirmation */}
      <TrustOverviewModal
        open={trustModalOpen}
        onOpenChange={setTrustModalOpen}
        locale={locale}
        overview={trustOverview}
        busy={trustBusy || launchingRun}
        error={trustError}
        onConfirmAndRun={handleConfirmTrustAndRun}
        onTrustOnly={
          currentWorkflow && !currentWorkflow.isOfficial ? handleTrustOnly : undefined
        }
        onRevokeTrust={
          currentWorkflow && !currentWorkflow.isOfficial && trustOverview?.isTrusted
            ? handleRevokeTrust
            : undefined
        }
        onOpenProbeHubSettings={handleOpenProbeHubSettingsFromWorkflow}
        onInitFallbackProbeHub={handleInitFallbackProbeHub}
        initFallbackHubBusy={initFallbackHubBusy}
        onConfirmSkipProbeAndRun={handleConfirmSkipProbeAndRun}
      />

      {/* MODAL D: Dedicated Execution Window (lazy-loaded on first open) */}
      {currentWorkflow && execModalOpen && (
        <Suspense fallback={null}>
          <LazyExecutionModal
            open={execModalOpen}
            onOpenChange={(nextOpen) => {
              setExecModalOpen(nextOpen);
              if (!nextOpen) {
                setExecTestNode(null);
              }
            }}
            locale={locale}
            workflow={currentWorkflow}
            hosts={hosts}
            runDetail={execTestNode ? null : matchingDisplayedRun}
            recentRuns={recentRunsForWorkflow}
            testStepNode={execTestNode}
            testStepResult={execTestNode ? stepTestResults[execTestNode.id] ?? null : null}
            testStepRunning={Boolean(execTestNode && testingNodeId === execTestNode.id)}
            liveLogChunks={
              matchingDisplayedRun?.id ? liveStepLogs[matchingDisplayedRun.id] ?? [] : []
            }
            running={launchingRun}
            retryingFailedHosts={retryingFailedHosts}
            resolvingApproval={resolvingApproval}
            onSelectRun={(rid) => void handleSelectExecutionRun(rid)}
            onRerunAll={() => void handleRunPlaybookClick()}
            onRerunTestStep={(node, opts) => void handleTestStep(node, opts)}
            onRejectTestStepApproval={(aid) => void handleRejectStepApproval(aid)}
            onRetryFailedHosts={(rid) => void handleRetryFailedHosts(rid)}
            onRerunFromNode={(rid, nid) => void handleRerunFromNode(rid, nid)}
            onResolveApproval={(req) => void handleResolveRunApproval(req)}
            onAskAgentRescue={handleOpenAgentRescue}
            onOpenProbeHubSettings={handleOpenProbeHubSettingsFromWorkflow}
            onInitFallbackProbeHub={handleInitFallbackProbeHub}
            initFallbackHubBusy={initFallbackHubBusy}
            onRunSkipProbeIfUnready={handleRunSkipProbeIfUnreadyFromExec}
          />
        </Suspense>
      )}

      {/* MODAL E: Add Step Modal (lazy-loaded on first open) */}
      {currentWorkflow && addStepModalOpen && (
        <Suspense fallback={null}>
          <LazyInlineStepPicker
            open={addStepModalOpen}
            onOpenChange={setAddStepModalOpen}
            hideTrigger={true}
            locale={locale}
            blocks={blocks}
            customNodes={customNodes}
            allWorkflows={workflows}
            currentWorkflowId={currentWorkflow.id}
            existingNodeIds={currentWorkflow.nodes.map((n) => n.id)}
            targetHostId={boundHostIds[0] || hosts[0]?.id}
            hostIds={boundHostIds}
            onInsertNode={handleInsertNode}
            onDeleteFavorite={handleDeleteFavorite}
            onDropLocalPath={handleDropLocalPath}
            onPickLocalPath={(mode) => WorkflowApi.pickLocalScriptPath(mode)}
            onGenerateStepFromPrompt={handleGenerateStepFromPrompt}
            onAskAgentGenerate={(prompt) => {
              setAddStepModalOpen(false);
              onAskAgent({
                hostIds: boundHostIds.length > 0 ? boundHostIds : selectedHostIds,
                prompt,
                workflowId: currentWorkflow.id,
                workflowName: activeWorkflowTitle || undefined,
              });
            }}
          />
        </Suspense>
      )}

      {/* MODAL F: Clean New Playbook Modal (+ /flow Agent CTA) */}
      <NewPlaybookModal
        open={newPlaybookOpen}
        onOpenChange={setNewPlaybookOpen}
        locale={locale}
        hosts={hosts}
        templates={templates}
        defaultHostId={boundHostIds[0] || selectedHostIds[0] || hosts[0]?.id}
        cloningTemplateId={cloningTemplateId}
        onCreateBlank={(hostIds) => handleCreateBlankWorkflow(hostIds)}
        onCloneTemplate={(tpl, hostIds) => handleCloneTemplate(tpl, hostIds)}
        onAskAiGenerate={(prompt, hostIds) =>
          onAskAgent({
            hostIds: hostIds.length > 0 ? hostIds : boundHostIds,
            prompt,
            workflowId: currentWorkflow?.id,
            workflowName: activeWorkflowTitle || undefined,
          })
        }
        onGoToAgentFlow={() => {
          setNewPlaybookOpen(false);
          onAskAgent({
            hostIds: boundHostIds.length > 0 ? boundHostIds : selectedHostIds,
            prompt: '/flow',
            workflowId: currentWorkflow?.id,
            workflowName: activeWorkflowTitle || undefined,
            suppressSeedCard: true,
          });
        }}
      />

      {/* MODAL G: Simple Unattended Cron Schedule Picker */}
      <Dialog open={cronModalOpen} onOpenChange={setCronModalOpen}>
        <DialogPopup
          className="max-w-[420px]"
          closeLabel={t('core.agent.capsModal.close')}
          data-testid="wf-cron-modal"
        >
          <DialogHeader>
            <DialogTitle>{t('workflow.cronModal.title')}</DialogTitle>
            <DialogDescription>{t('workflow.cronModal.desc')}</DialogDescription>
          </DialogHeader>
          {currentWorkflow && (
            <div className="flex flex-col gap-3 px-4 pb-2 pt-1 text-[12px]">
              {!isTrustedForAutoRun && hasAnyMutatingOrLocal && (
                <Alert variant="warning" data-testid="wf-cron-untrusted-warn">
                  <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0" />
                  <span className="text-[11.5px]">{t('workflow.cronModal.untrustedWarn')}</span>
                </Alert>
              )}

              <div className="flex flex-col gap-1.5">
                {CRON_PRESETS.map((preset) => {
                  const selected = cronExprDraft.trim() === preset.expr;
                  return (
                    <button
                      key={preset.expr || 'off'}
                      type="button"
                      data-testid={`wf-cron-preset-${preset.expr ? preset.expr.replace(/\s+/g, '_') : 'off'}`}
                      onClick={() => setCronExprDraft(preset.expr)}
                      className={cn(
                        'flex w-full cursor-pointer items-center justify-between rounded-lg border px-3 py-2 text-left text-[12px] transition-colors',
                        selected
                          ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)]/35 font-medium text-[var(--rh-text-primary)]'
                          : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] text-[var(--rh-text-secondary)] hover:border-[var(--rh-border-strong)]',
                      )}
                    >
                      <span>{t(preset.labelKey)}</span>
                      {selected && <CheckIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />}
                    </button>
                  );
                })}
              </div>

              <div className="flex flex-col gap-1">
                <label className="text-[11px] text-[var(--rh-text-muted)]">
                  {t('workflow.cron.exprPlaceholder')}
                </label>
                <Input
                  value={cronExprDraft}
                  onChange={(e) => setCronExprDraft(e.target.value)}
                  placeholder="0 3 * * *"
                  data-testid="wf-cron-custom-input"
                  className="h-8 text-[12px]"
                />
              </div>
            </div>
          )}
          <DialogFooter>
            <Button
              type="button"
              size="xs"
              variant="outline"
              onClick={() => setCronModalOpen(false)}
            >
              {t('core.agent.capsModal.close')}
            </Button>
            {currentWorkflow && (
              <Button
                type="button"
                size="xs"
                variant="primary"
                disabled={busyCronWorkflowId === currentWorkflow.id}
                data-testid="wf-cron-save-btn"
                onClick={async () => {
                  const expr = cronExprDraft.trim();
                  await handleToggleCron(currentWorkflow, Boolean(expr), expr || '0 * * * *');
                  setCronModalOpen(false);
                }}
              >
                {t('workflow.cronModal.saveBtn')}
              </Button>
            )}
          </DialogFooter>
        </DialogPopup>
      </Dialog>

      {/* Wave 17 Prefilled 5-Step Provisioning Launch Modal (Host Overview handoff) */}
      <WorkflowLaunchModal
        open={launchModalOpen}
        locale={locale}
        workflow={launchModalWorkflow ?? currentWorkflow}
        hosts={hosts}
        defaultHostIds={
          launchDefaultHostIds ?? (boundHostIds.length > 0 ? boundHostIds : selectedHostIds)
        }
        busy={launchingRun}
        onOpenChange={(nextOpen) => {
          setLaunchModalOpen(nextOpen);
          if (!nextOpen) {
            setLaunchDefaultHostIds(null);
            setLaunchModalWorkflow(null);
          }
        }}
        onLaunchSingle={handleLaunchSingleFromModal}
        onLaunchBatch={handleLaunchBatchFromModal}
      />
    </div>
  );
}

export const WorkflowWorkspace = memo(WorkflowWorkspaceImpl);
