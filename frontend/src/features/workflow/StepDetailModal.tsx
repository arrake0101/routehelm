import {
  ActivityIcon,
  AlertTriangleIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  BotIcon,
  CheckCircle2Icon,
  CheckIcon,
  Code2Icon,
  EyeIcon,
  EyeOffIcon,
  FileCode2Icon,
  FolderOpenIcon,
  GlobeIcon,
  LaptopIcon,
  Loader2Icon,
  PlayIcon,
  PlusIcon,
  RotateCcwIcon,
  ServerIcon,
  SettingsIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  SkipForwardIcon,
  SparklesIcon,
  StarIcon,
  TerminalIcon,
  Trash2Icon,
  WorkflowIcon,
  XCircleIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  CodeBlock,
  ConfirmDialog,
  Dialog,
  DialogFooter,
  DialogPopup,
  Input,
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
  cn,
} from '@/components/ui';
import { WorkflowApi, type HostRecord } from '@/lib/bridge';
import { hasCjk, resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';
import {
  DEFAULT_TERMINAL_SNIPPETS,
  type ConnectorConfig,
  type TerminalSnippet,
} from '@/lib/settings-schema';
import {
  ATOMIC_BLOCKS,
  CUSTOM_NODE_TYPE,
  isCustomNode,
  normalizeCustomNodeDef,
  normalizeStepExecutionPlan,
  type ArtifactKind,
  type ArtifactSpec,
  type BatchStrategy,
  type BlockMeta,
  type BranchCase,
  type CustomNodeDef,
  type CustomNodeInputField,
  type ExecPolicy,
  type GenerateStepDraft,
  type GenerateStepRequest,
  type LocalScriptMeta,
  type PreFlightCheckItem,
  type PreviewStepPlanRequest,
  type ResolvedHostTarget,
  type RunDetail,
  type ScriptInterpreter,
  type StepExecutionPlan,
  type StepPlanTargetKind,
  type TestStepResult,
  type ValidationIssue,
  type WorkflowDefinition,
  type WorkflowInputField,
  type WorkflowInputFieldType,
  type WorkflowNode,
} from '@/lib/workflow-types';
import { resolveStepHostTargets, summarizeRunbookStep } from './runbookAdapter';
import { VariablePicker, insertVariableAtCursor } from './VariablePicker';
import { isZhLocale, localizeWorkflowName, localizeWorkflowText } from './workflowLocalization';

export interface StepDetailModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  workflow: WorkflowDefinition;
  node: WorkflowNode | null;
  stepIndex: number;
  totalCount: number;
  readOnly?: boolean;
  canMoveUp?: boolean;
  canMoveDown?: boolean;
  blocks?: BlockMeta[];
  hosts?: HostRecord[];
  /** Playbook resolved hosts (static or dynamic) for display & multi-host sample preview switching */
  playbookResolvedHosts?: ResolvedHostTarget[];
  connectors?: ConnectorConfig[];
  customNodes?: CustomNodeDef[];
  allWorkflows?: WorkflowDefinition[];
  providers?: Array<{ id: string; models: string[] }>;
  terminalSnippets?: TerminalSnippet[];
  plan?: StepExecutionPlan | null;
  planLoading?: boolean;
  sampleHostId?: string;
  onChangeSampleHostId?: (hostId: string) => void;
  stepTestResults?: Record<string, TestStepResult>;
  latestRun?: RunDetail | null;
  validationIssues?: ValidationIssue[];
  onUpdateNode: (patch: Partial<WorkflowNode>) => void;
  onDeleteNode: () => void;
  onMoveUp?: () => void;
  onMoveDown?: () => void;
  /** Opens HostSelectorModal in single-step override mode (falls back to inline popover if omitted) */
  onOpenHostOverride?: (nodeId: string) => void;
  /** Triggers single-step test (caller typically closes StepDetailModal & opens ExecutionModal) */
  onTestStep?: (node: WorkflowNode, opts?: { targetHostId?: string }) => Promise<void> | void;
  onSaveAsFavorite?: (def: CustomNodeDef) => Promise<void> | void;
  onResetOfficialDefault?: (node: WorkflowNode) => Promise<void> | void;
  onInspectLocalPath?: (path: string, isDir: boolean) => Promise<LocalScriptMeta>;
  onPickLocalPath?: (mode: 'file' | 'dir') => Promise<string>;
  onGenerateStepFromPrompt?: (req: GenerateStepRequest) => Promise<GenerateStepDraft>;
  /** Wave 26: Navigate directly to Settings -> Probe Hub when Probe Hub is unready */
  onOpenProbeHubSettings?: () => void;
  /** Wave 26: Initialize a fallback Probe Hub on an eligible public-IP host (guarded by ConfirmDialog) */
  onInitFallbackProbeHub?: (hostId: string) => Promise<void> | void;
  /** Wave 26: Loading flag while initializing fallback Probe Hub */
  initFallbackHubBusy?: boolean;
  /** Wave 26: Explicitly skip probe installation for this run and tag host 待装探针 */
  onSkipProbeIfUnready?: (nodeId: string) => void;
  /** Wave 26: Attach optional stop-loss gate (AI stop-early or manual pause) after Step 2 or Step 4 */
  onAttachStopLossGate?: (afterNodeId: string, kind: 'ai_stop_early' | 'manual_pause') => void;
}

type CustomActionTab = 'ai' | 'snippet' | 'local' | 'manual';

const NONE_SENTINEL = '__routehelm_none__';
const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'] as const;
const ARTIFACT_KINDS: ArtifactKind[] = ['url_copy', 'qr', 'metrics_table', 'text_file'];
const INTERPRETERS: ScriptInterpreter[] = ['auto', 'sh', 'bash', 'python3', 'pwsh', 'node'];
const INPUT_FIELD_TYPES: WorkflowInputFieldType[] = [
  'text',
  'textarea',
  'secret',
  'host',
  'hosts',
  'select',
  'number',
  'boolean',
];

const AI_STEP_PRESETS = [
  {
    id: 'clean-logs',
    labelZh: '清理日志看磁盘',
    labelEn: 'Clean logs & disk',
    promptZh: '清理 7 天前系统日志并查看磁盘剩余',
    promptEn: 'Clean systemd journal logs older than 7 days and check root disk usage',
  },
  {
    id: 'check-ports',
    labelZh: '查端口与服务',
    labelEn: 'Check ports & service',
    promptZh: '检查 443 和 11443 端口监听与 sing-box 状态',
    promptEn: 'Check ports 443 and 11443 listeners and sing-box service status',
  },
  {
    id: 'enable-bbr',
    labelZh: '开启 BBR 调优',
    labelEn: 'Enable BBR',
    promptZh: '开启 BBR 拥塞控制并重载内核网络参数',
    promptEn: 'Enable fq + bbr TCP congestion control and reload sysctl',
  },
] as const;

type WorkflowApiWave25 = typeof WorkflowApi & {
  generateStepFromPrompt?: (req: GenerateStepRequest) => Promise<GenerateStepDraft>;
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
  const isZh = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');
  let out = isZh ? zhFallback : enFallback;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      out = out.replaceAll(`{{${k}}}`, String(v)).replaceAll(`{${k}}`, String(v));
    }
  }
  return out;
}

function isPureAscii(text: string): boolean {
  return Array.from(text).every((ch) => ch.charCodeAt(0) <= 0x7f);
}

function isTruthyConfigFlag(val: unknown): boolean {
  if (val === true) return true;
  if (typeof val === 'string') {
    const low = val.trim().toLowerCase();
    return low === 'true' || low === '1' || low === 'yes';
  }
  return false;
}

function deepClone<T>(v: T): T {
  return typeof structuredClone === 'function'
    ? structuredClone(v)
    : (JSON.parse(JSON.stringify(v)) as T);
}

function inferTargetKind(
  node: WorkflowNode,
  effectiveCustomDef: CustomNodeDef | null,
): StepPlanTargetKind {
  if (node.type === 'ssh.exec' || node.type === 'sftp.render') return 'host';
  if (node.type === 'local.exec') return 'local';
  if (node.type === 'connector.http') return 'connector';
  if (node.type === 'ai.step') return 'ai';
  if (isCustomNode(node)) {
    const rk = effectiveCustomDef?.runner.kind;
    if (rk === 'script_local') return 'local';
    if (rk === 'connector_http') return 'connector';
    if (rk === 'subflow') return 'control';
    if (node.target === 'local' || effectiveCustomDef?.defaultTarget === 'local') return 'local';
    if (node.target === 'memory' || effectiveCustomDef?.defaultTarget === 'memory') return 'control';
    return 'host';
  }
  if (node.target === 'host') return 'host';
  if (node.target === 'local') return 'local';
  if (node.target === 'connector') return 'connector';
  if (node.target === 'ai') return 'ai';
  return 'control';
}

function deriveFallbackExactContent(
  node: WorkflowNode,
  effectiveCustomDef: CustomNodeDef | null,
  locale: string,
): { content: string; targetPath?: string; httpMethod?: string; httpUrl?: string } {
  const cfg = (node.config ?? {}) as Record<string, unknown>;
  if (node.type === 'ssh.exec') {
    return { content: String(cfg.script ?? cfg.command ?? '').trim() };
  }
  if (node.type === 'sftp.render') {
    return {
      content: String(cfg.template ?? cfg.content ?? '').trim(),
      targetPath: String(cfg.remotePath ?? '').trim() || undefined,
    };
  }
  if (node.type === 'connector.http') {
    const method = String(cfg.method ?? 'GET').toUpperCase();
    const path = String(cfg.path ?? '/');
    const body = typeof cfg.body === 'string' ? cfg.body.trim() : '';
    return { content: body, httpMethod: method, httpUrl: path };
  }
  if (node.type === 'local.exec') {
    return { content: String(cfg.command ?? '').trim() };
  }
  if (node.type === 'ai.step') {
    const rawPrompt = String(cfg.promptTemplate ?? '').trim();
    return { content: rawPrompt ? localizeWorkflowText(rawPrompt, locale) : '' };
  }
  if (node.type === 'hitl.approve') {
    const rawSummary = String(cfg.summary ?? '').trim();
    return { content: rawSummary ? localizeWorkflowText(rawSummary, locale) : '' };
  }
  if (isCustomNode(node) && effectiveCustomDef) {
    const src = effectiveCustomDef.runner.source;
    if (src?.kind === 'inline' && src.inlineScript?.trim()) {
      return { content: src.inlineScript.trim() };
    }
    if (src?.kind === 'local_file' && src.localPath?.trim()) {
      return { content: `${src.interpreter || 'sh'} ${src.localPath.trim()}` };
    }
    if (src?.kind === 'local_bundle' && src.localDir?.trim()) {
      return {
        content: [src.localDir.trim(), src.entryCommand?.trim()].filter(Boolean).join(' -> '),
      };
    }
    if (src?.kind === 'remote_url' && src.url?.trim()) {
      return { content: src.url.trim() };
    }
  }
  return { content: '' };
}

function synthesizeLocalStepFallback(promptText: string, locale: string): GenerateStepDraft {
  const isZh = isZhLocale(locale);
  const p = promptText.trim();
  if (/日志|disk|磁盘|清理|journal/i.test(p)) {
    const cmd = 'journalctl --vacuum-time=7d && df -h / | tail -n 1';
    const explanation = isZh
      ? '回收 7 天前的 systemd 日志，并输出清理后的根目录磁盘余量'
      : 'Vacuum systemd journal logs older than 7 days and print remaining root disk space';
    return {
      node: {
        id: `ssh_ai_${Date.now()}`,
        type: 'ssh.exec',
        label: isZh ? '清理 7 天前日志并检查磁盘' : 'Clean 7-day logs & check disk',
        target: 'host',
        position: { x: 0, y: 0 },
        ruleSummary: explanation,
        config: { script: cmd, requiresApproval: true },
      },
      summary: explanation,
      riskLevel: 'write_confirm',
      explanation,
      command: cmd,
    };
  }
  if (/bbr|拥塞|调优|sysctl/i.test(p)) {
    const cmd =
      'printf "net.core.default_qdisc=fq\\nnet.ipv4.tcp_congestion_control=bbr\\n" > /etc/sysctl.d/99-bbr.conf\nsysctl --system >/dev/null && sysctl net.ipv4.tcp_congestion_control';
    const explanation = isZh
      ? '写入 /etc/sysctl.d/99-bbr.conf 开启 fq + bbr 并重载内核网络参数'
      : 'Write /etc/sysctl.d/99-bbr.conf to enable fq + bbr and reload kernel network parameters';
    return {
      node: {
        id: `ssh_ai_${Date.now()}`,
        type: 'ssh.exec',
        label: isZh ? '开启 BBR 拥塞控制调优' : 'Enable BBR congestion control',
        target: 'host',
        position: { x: 0, y: 0 },
        ruleSummary: explanation,
        config: { script: cmd, requiresApproval: true },
      },
      summary: explanation,
      riskLevel: 'write_confirm',
      explanation,
      command: cmd,
    };
  }
  if (/端口|443|11443|sing-box|监听|状态|port/i.test(p)) {
    const cmd =
      'ss -tulnp | grep -E "443|11443|10443" || true\nsystemctl is-active sing-box || echo "sing-box inactive"';
    const explanation = isZh
      ? '只读核查 443 / 11443 / 10443 端口监听与 sing-box 服务状态（不改动任何文件）'
      : 'Read-only check of ports 443/11443/10443 and sing-box service status';
    return {
      node: {
        id: `ssh_ai_${Date.now()}`,
        type: 'ssh.exec',
        label: isZh ? '检查端口监听与 sing-box 状态' : 'Check ports & sing-box status',
        target: 'host',
        position: { x: 0, y: 0 },
        ruleSummary: explanation,
        config: { script: cmd, requiresApproval: false },
      },
      summary: explanation,
      riskLevel: 'read_only',
      explanation,
      command: cmd,
    };
  }
  const cmd = 'uptime && free -m && df -h / | tail -n 1';
  const explanation = isZh
    ? `根据你的描述（「${p || '系统检查'}」）生成的只读健康检查命令`
    : `Read-only health check command generated for "${p || 'system check'}"`;
  return {
    node: {
      id: `ssh_ai_${Date.now()}`,
      type: 'ssh.exec',
      label: p ? p.slice(0, 22) : isZh ? '主机健康状态检查' : 'Host Health Check',
      target: 'host',
      position: { x: 0, y: 0 },
      ruleSummary: explanation,
      config: { script: cmd, requiresApproval: false },
    },
    summary: explanation,
    riskLevel: 'read_only',
    explanation,
    command: cmd,
  };
}

interface ModalVarFieldProps {
  locale: string;
  workflow: WorkflowDefinition;
  nodeId: string;
  customNodes?: CustomNodeDef[];
  stepTestResults?: Record<string, TestStepResult>;
  latestRun?: RunDetail | null;
  label: string;
  value: string;
  onChange: (next: string) => void;
  multiline?: boolean;
  rows?: number;
  placeholder?: string;
  disabled?: boolean;
  testId?: string;
}

function ModalVarField({
  locale,
  workflow,
  nodeId,
  customNodes,
  stepTestResults,
  latestRun,
  label,
  value,
  onChange,
  multiline = false,
  rows = 3,
  placeholder,
  disabled = false,
  testId,
}: ModalVarFieldProps): React.ReactElement {
  const inputRef = useRef<HTMLInputElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  const handleInsert = (token: string) => {
    const el = multiline ? textareaRef.current : inputRef.current;
    insertVariableAtCursor(el, value, token, onChange);
  };

  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center justify-between gap-1.5">
        <span className="text-[11.5px] font-medium text-[var(--rh-text-secondary)]">{label}</span>
        {!disabled && (
          <VariablePicker
            locale={locale}
            workflow={workflow}
            currentNodeId={nodeId}
            customNodes={customNodes}
            stepTestResults={stepTestResults}
            latestRun={latestRun}
            onInsert={handleInsert}
          />
        )}
      </div>
      {multiline ? (
        <Textarea
          ref={textareaRef}
          aria-label={label}
          data-testid={testId}
          disabled={disabled}
          placeholder={placeholder}
          rows={rows}
          className="min-h-[70px] text-[12px]"
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      ) : (
        <Input
          ref={inputRef}
          aria-label={label}
          data-testid={testId}
          disabled={disabled}
          placeholder={placeholder}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </div>
  );
}

export function StepDetailModal({
  open,
  onOpenChange,
  locale,
  workflow,
  node,
  stepIndex,
  totalCount,
  readOnly = false,
  canMoveUp = false,
  canMoveDown = false,
  blocks = ATOMIC_BLOCKS,
  hosts = [],
  playbookResolvedHosts,
  connectors = [],
  customNodes = [],
  allWorkflows = [],
  providers = [],
  terminalSnippets,
  plan: externalPlan = null,
  planLoading: externalPlanLoading = false,
  sampleHostId: controlledSampleHostId,
  onChangeSampleHostId,
  stepTestResults,
  latestRun = null,
  validationIssues = [],
  onUpdateNode,
  onDeleteNode,
  onMoveUp,
  onMoveDown,
  onOpenHostOverride,
  onTestStep,
  onSaveAsFavorite,
  onResetOfficialDefault,
  onInspectLocalPath,
  onPickLocalPath,
  onGenerateStepFromPrompt,
  onOpenProbeHubSettings,
  onInitFallbackProbeHub,
  initFallbackHubBusy = false,
  onSkipProbeIfUnready,
  onAttachStopLossGate,
}: StepDetailModalProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const t = (k: string) => translate(locale, k);

  const [showRawCmd, setShowRawCmd] = useState(false);
  const [internalSampleHostId, setInternalSampleHostId] = useState('');
  const [localPlan, setLocalPlan] = useState<StepExecutionPlan | null>(null);
  const [localPlanLoading, setLocalPlanLoading] = useState(false);
  const [planRefreshNonce, setPlanRefreshNonce] = useState(0);

  // Wave 26: Probe Hub fallback initialization ConfirmDialog state
  const [fallbackConfirmOpen, setFallbackConfirmOpen] = useState(false);
  const [localFallbackBusy, setLocalFallbackBusy] = useState(false);
  const [fallbackError, setFallbackError] = useState('');
  const [fallbackReadyNotice, setFallbackReadyNotice] = useState(false);

  // Custom host action 4-tab state (AI 1-sentence [default] / Terminal Snippets / Local Script / Manual Edit)
  const [customTab, setCustomTab] = useState<CustomActionTab>('ai');
  const [aiPrompt, setAiPrompt] = useState('');
  const [aiGenerating, setAiGenerating] = useState(false);
  const [aiError, setAiError] = useState('');

  // Local script/bundle state
  const [localSubMode, setLocalSubMode] = useState<'local_file' | 'local_bundle'>('local_file');
  const [localMeta, setLocalMeta] = useState<LocalScriptMeta | null>(null);
  const [inspectingLocal, setInspectingLocal] = useState(false);
  const [inspectError, setInspectError] = useState('');

  // Inline host override fallback popover (when onOpenHostOverride is not supplied)
  const [hostPopoverOpen, setHostPopoverOpen] = useState(false);
  const [hostSearch, setHostSearch] = useState('');

  // Official custom script advanced swap toggle
  const [showOfficialSourceEditor, setShowOfficialSourceEditor] = useState(false);

  const effectiveSampleHostId =
    controlledSampleHostId !== undefined ? controlledSampleHostId : internalSampleHostId;

  const effectiveCustomDef = useMemo<CustomNodeDef | null>(() => {
    if (!node || !isCustomNode(node)) return null;
    if (node.inlineDef) return normalizeCustomNodeDef(node.inlineDef);
    if (node.customNodeId) {
      const found = customNodes.find((c) => c.id === node.customNodeId);
      if (found) return normalizeCustomNodeDef(found);
    }
    return null;
  }, [node, customNodes]);

  // Reset modal transient states whenever opened for a different step
  useEffect(() => {
    if (!open || !node) return;
    setShowRawCmd(false);
    setAiError('');
    setInspectError('');
    setLocalMeta(null);
    setShowOfficialSourceEditor(false);
    setInternalSampleHostId('');
    setFallbackConfirmOpen(false);
    setFallbackError('');
    setFallbackReadyNotice(false);

    const cfg = (node.config ?? {}) as Record<string, unknown>;
    const existingPrompt = typeof cfg.aiPrompt === 'string' ? cfg.aiPrompt : '';
    setAiPrompt(existingPrompt);

    // Choose smart default tab for custom host action
    if (isCustomNode(node) && effectiveCustomDef) {
      const sk = effectiveCustomDef.runner.source?.kind;
      if (sk === 'local_file' || sk === 'local_bundle') {
        setCustomTab('local');
        setLocalSubMode(sk);
      } else {
        setCustomTab('ai');
      }
    } else if (node.type === 'ssh.exec') {
      const sourceMode = String(cfg.sourceMode ?? '');
      if (sourceMode === 'snippet') setCustomTab('snippet');
      else if (sourceMode === 'local') setCustomTab('local');
      else if (sourceMode === 'manual') setCustomTab('manual');
      else setCustomTab('ai');
    } else {
      setCustomTab('ai');
    }
  }, [open, node?.id]);

  // Resolve target kind and candidate hosts
  const targetKind: StepPlanTargetKind = useMemo(() => {
    if (!node) return 'control';
    return externalPlan?.targetKind ?? inferTargetKind(node, effectiveCustomDef);
  }, [node, externalPlan?.targetKind, effectiveCustomDef]);

  const resolvedHosts = useMemo<ResolvedHostTarget[]>(() => {
    if (!node || targetKind !== 'host') return [];
    if (node.hostId) {
      const h = hosts.find((x) => x.id === node.hostId);
      if (h) {
        return [
          {
            id: h.id,
            name: h.name,
            address: `${h.host}:${h.port}`,
            sshRouteMode: 'system',
            region: h.region,
            status: h.status,
            inherited: false,
          },
        ];
      }
    }
    if (playbookResolvedHosts && playbookResolvedHosts.length > 0) {
      return playbookResolvedHosts;
    }
    return resolveStepHostTargets(workflow, node, hosts);
  }, [node, targetKind, hosts, playbookResolvedHosts, workflow]);

  const activeSampleHost = useMemo<ResolvedHostTarget | null>(() => {
    if (resolvedHosts.length === 0) return null;
    if (effectiveSampleHostId) {
      const hit = resolvedHosts.find((h) => h.id === effectiveSampleHostId);
      if (hit) return hit;
    }
    return resolvedHosts[0] ?? null;
  }, [resolvedHosts, effectiveSampleHostId]);

  // Re-fetch StepExecutionPlan locally when user switches sample host locally, or after fallback init when unmanaged
  useEffect(() => {
    if (!open || !node) return;
    if (!effectiveSampleHostId && (planRefreshNonce === 0 || Boolean(externalPlan))) {
      setLocalPlan(null);
      return;
    }
    if (controlledSampleHostId !== undefined && externalPlan) {
      setLocalPlan(null);
      return;
    }
    let cancelled = false;
    setLocalPlanLoading(true);
    const req: PreviewStepPlanRequest = {
      workflow,
      nodeId: node.id,
      sampleHostId: effectiveSampleHostId || activeSampleHost?.id || undefined,
      locale,
    };
    void WorkflowApi.previewStepPlan(req)
      .then((res) => {
        if (!cancelled) setLocalPlan(normalizeStepExecutionPlan(res));
      })
      .catch(() => {
        if (!cancelled) setLocalPlan(null);
      })
      .finally(() => {
        if (!cancelled) setLocalPlanLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [
    open,
    node,
    workflow,
    effectiveSampleHostId,
    activeSampleHost?.id,
    controlledSampleHostId,
    externalPlan,
    locale,
    planRefreshNonce,
  ]);

  const activePlan = localPlan ?? externalPlan;
  const isPlanLoading = localPlanLoading || externalPlanLoading;

  const effectiveCustomId = effectiveCustomDef?.id || node?.customNodeId || '';
  const isStopLossEligibleStep = Boolean(
    node &&
      (effectiveCustomId === 'official.ip.quality' ||
        effectiveCustomId === 'official.speedtest.nic' ||
        node.id === 'step2_ipq' ||
        node.id === 'step4_speed'),
  );

  const hasFollowingStopLossGate = useMemo(() => {
    if (!node || !isStopLossEligibleStep) return false;
    const nodeById = new Map(workflow.nodes.map((n) => [n.id, n]));
    const outEdges = (workflow.edges ?? []).filter((e) => e.source === node.id);
    if (outEdges.length > 0) {
      for (const e of outEdges) {
        const next = nodeById.get(e.target);
        if (next && (next.type === 'ai.step' || next.type === 'hitl.approve')) {
          return true;
        }
      }
      return false;
    }
    const execNodes = workflow.nodes.filter(
      (n) => n.type !== 'trigger.form' && n.type !== 'trigger.cron',
    );
    const idx = execNodes.findIndex((n) => n.id === node.id);
    const next = idx >= 0 ? execNodes[idx + 1] : undefined;
    return Boolean(next && (next.type === 'ai.step' || next.type === 'hitl.approve'));
  }, [node, isStopLossEligibleStep, workflow.nodes, workflow.edges]);

  const snippetsList = useMemo<TerminalSnippet[]>(
    () => (terminalSnippets && terminalSnippets.length > 0 ? terminalSnippets : DEFAULT_TERMINAL_SNIPPETS),
    [terminalSnippets],
  );

  const filteredPopoverHosts = useMemo(() => {
    const kw = hostSearch.trim().toLowerCase();
    if (!kw) return hosts;
    return hosts.filter((h) =>
      `${h.name} ${h.host} ${h.region} ${h.role} ${h.id}`.toLowerCase().includes(kw),
    );
  }, [hosts, hostSearch]);

  if (!node) {
    return (
      <Dialog open={false} onOpenChange={onOpenChange}>
        <DialogPopup className="max-w-[660px]" />
      </Dialog>
    );
  }

  const nodeConfig = (node.config ?? {}) as Record<string, unknown>;
  const isTemplateDerived = Boolean(workflow.templateId || workflow.isOfficial);
  const blockMeta = blocks.find((b) => b.type === node.type) ?? null;

  const summary = summarizeRunbookStep(node, {
    locale,
    customNodes,
    hosts,
    connectors,
    workflowTargetHostIds: workflow.targetHostIds,
    plan: activePlan,
    isTemplateDerived,
  });

  const updateConfig = (patch: Record<string, unknown>) => {
    onUpdateNode({ config: { ...nodeConfig, ...patch } });
  };

  const updatePolicy = (patch: Partial<ExecPolicy>) => {
    onUpdateNode({ policy: { ...(node.policy ?? {}), ...patch } });
  };

  const updateInlineDef = (updater: (prev: CustomNodeDef) => CustomNodeDef) => {
    const base: CustomNodeDef = effectiveCustomDef
      ? deepClone(effectiveCustomDef)
      : normalizeCustomNodeDef({
          id: node.customNodeId || `inline_${node.id}`,
          version: 1,
          name: node.label || 'Custom Step',
          description: '',
          category: 'remote',
          origin: 'user',
          riskLevel: 'write_confirm',
          defaultTarget: node.target === 'local' ? 'local' : 'host',
          inputs: [],
          runner: {
            kind: node.target === 'local' ? 'script_local' : 'script_remote',
            source: {
              kind: 'inline',
              inlineScript: String(nodeConfig.script ?? nodeConfig.command ?? ''),
              interpreter: 'sh',
            },
            timeoutSec: 60,
          },
          outputs: [{ key: 'stdout', label: 'stdout', type: 'string', extractor: 'stdout' }],
        });
    const next = normalizeCustomNodeDef(updater(base));
    onUpdateNode({
      type: CUSTOM_NODE_TYPE,
      target: next.defaultTarget,
      inlineDef: next,
    });
  };

  const runInspectLocal = async (pathVal: string, isDir: boolean) => {
    if (!onInspectLocalPath || !pathVal.trim()) return;
    setInspectingLocal(true);
    setInspectError('');
    try {
      const meta = await onInspectLocalPath(pathVal.trim(), isDir);
      setLocalMeta(meta);
      if (meta.error) setInspectError(meta.error);
    } catch (e) {
      setInspectError(e instanceof Error ? e.message : String(e));
    } finally {
      setInspectingLocal(false);
    }
  };

  const handleAiGenerateCommand = async (promptOverride?: string) => {
    const promptVal = (promptOverride ?? aiPrompt).trim();
    if (!promptVal || readOnly) return;
    setAiPrompt(promptVal);
    setAiGenerating(true);
    setAiError('');
    try {
      const req: GenerateStepRequest = {
        prompt: promptVal,
        targetHostId: node.hostId || activeSampleHost?.id || workflow.targetHostIds?.[0],
        hostIds: resolvedHosts.map((h) => h.id),
        locale,
      };
      const api = WorkflowApi as WorkflowApiWave25;
      const draft = onGenerateStepFromPrompt
        ? await onGenerateStepFromPrompt(req)
        : typeof api.generateStepFromPrompt === 'function'
          ? await api.generateStepFromPrompt(req)
          : synthesizeLocalStepFallback(promptVal, locale);

      const generatedScript =
        draft.command ||
        String((draft.node.config ?? {}).script ?? (draft.node.config ?? {}).command ?? '') ||
        draft.node.inlineDef?.runner.source?.inlineScript ||
        '';
      const explanation = draft.explanation || draft.summary || '';
      const isWrite = draft.riskLevel !== 'read_only';

      if (isCustomNode(node) && effectiveCustomDef) {
        updateInlineDef((prev) => ({
          ...prev,
          riskLevel: isWrite ? 'write_confirm' : 'read_only',
          runner: {
            ...prev.runner,
            kind: 'script_remote',
            source: {
              kind: 'inline',
              interpreter: prev.runner.source?.interpreter ?? 'sh',
              inlineScript: generatedScript,
            },
          },
        }));
        onUpdateNode({
          label: draft.node.label || node.label,
          ruleSummary: explanation,
          config: { ...nodeConfig, aiPrompt: promptVal, sourceMode: 'ai' },
        });
      } else {
        onUpdateNode({
          type: 'ssh.exec',
          label: draft.node.label || node.label,
          ruleSummary: explanation,
          config: {
            ...nodeConfig,
            script: generatedScript,
            requiresApproval: isWrite,
            aiPrompt: promptVal,
            sourceMode: 'ai',
          },
        });
      }
    } catch (e) {
      setAiError(e instanceof Error ? e.message : String(e));
    } finally {
      setAiGenerating(false);
    }
  };

  const handleApplySnippet = (snippet: TerminalSnippet) => {
    if (readOnly) return;
    const explain = isZh
      ? `执行终端快捷指令：${snippet.label}`
      : `Run terminal snippet: ${snippet.label}`;
    if (isCustomNode(node) && effectiveCustomDef) {
      updateInlineDef((prev) => ({
        ...prev,
        runner: {
          ...prev.runner,
          kind: 'script_remote',
          source: {
            kind: 'inline',
            interpreter: 'sh',
            inlineScript: snippet.command,
          },
        },
      }));
      onUpdateNode({
        label: snippet.label,
        ruleSummary: explain,
        config: { ...nodeConfig, sourceMode: 'snippet' },
      });
    } else {
      onUpdateNode({
        type: 'ssh.exec',
        label: snippet.label,
        ruleSummary: explain,
        config: {
          ...nodeConfig,
          script: snippet.command,
          sourceMode: 'snippet',
        },
      });
    }
  };

  // Determine whether this step uses the 4-tab Custom Host Action editor
  const isOfficialPreset = Boolean(
    isCustomNode(node) &&
      (effectiveCustomDef?.origin === 'official' ||
        (node.customNodeId ?? '').startsWith('official.')),
  );
  const isCustomHostAction =
    node.type === 'ssh.exec' ||
    (isCustomNode(node) &&
      !isOfficialPreset &&
      effectiveCustomDef?.runner.kind !== 'subflow' &&
      (effectiveCustomDef?.inputs ?? []).filter((f) => f.key !== 'targetHostId').length === 0);

  const fallbackContent = deriveFallbackExactContent(node, effectiveCustomDef, locale);
  const exactContent = (activePlan?.exactContent || fallbackContent.content || '').trim();
  const plainSummary =
    (activePlan?.actionSummary && localizeWorkflowText(activePlan.actionSummary, locale)) ||
    (node.ruleSummary && localizeWorkflowText(node.ruleSummary, locale)) ||
    summary.primaryLine;

  const isMutating =
    activePlan?.requiresApproval ||
    summary.riskLevel === 'write_confirm' ||
    summary.riskLevel === 'local_confirm';

  const riskNote =
    node.type === 'ai.step'
      ? tFallback(
          locale,
          'workflow.stepModal.riskAi',
          'AI 智能步骤 · 仅此步消耗少量 Token，默认只读分析',
          'AI step · Uses tokens only for this step (read-only analysis)',
        )
      : targetKind === 'local'
        ? tFallback(
            locale,
            'workflow.stepModal.riskLocal',
            '本机网卡沙箱 · 直接从本机发出，不经远端 SSH',
            'Local NIC sandbox · Runs directly from your machine',
          )
        : node.type === 'hitl.approve'
          ? tFallback(
              locale,
              'workflow.stepModal.riskControl',
              '显式人工停顿点 · 运行至此暂停等待确认',
              'Explicit manual pause · Pauses until approved',
            )
          : isMutating
            ? tFallback(
                locale,
                'workflow.stepModal.riskWrite',
                '写入变更 · 信任当前版本后全自动执行',
                'Write operation · Runs automatically once playbook version is trusted',
              )
            : tFallback(
                locale,
                'workflow.stepModal.riskReadOnly',
                '只读操作 · 不会改动主机任何文件',
                'Read-only · Makes zero changes to target hosts',
              );

  const currentScriptText = isCustomNode(node)
    ? (effectiveCustomDef?.runner.source?.inlineScript ?? '')
    : String(nodeConfig.script ?? nodeConfig.command ?? '');
  const currentInterpreter: ScriptInterpreter =
    (isCustomNode(node)
      ? effectiveCustomDef?.runner.source?.interpreter
      : (nodeConfig.interpreter as ScriptInterpreter | undefined)) || 'sh';

  const renderCustomHostTabs = () => {
    const src = effectiveCustomDef?.runner.source;
    const tabs: Array<{ id: CustomActionTab; label: string }> = [
      {
        id: 'ai',
        label: tFallback(locale, 'workflow.stepModal.tabAi', '一句话 AI 生成', 'AI Prompt'),
      },
      {
        id: 'snippet',
        label: tFallback(locale, 'workflow.stepModal.tabSnippet', '终端快捷指令', 'Snippets'),
      },
      {
        id: 'local',
        label: tFallback(locale, 'workflow.stepModal.tabLocal', '本地脚本或目录包', 'Local Script'),
      },
      {
        id: 'manual',
        label: tFallback(locale, 'workflow.stepModal.tabManual', '手动编辑', 'Manual Edit'),
      },
    ];

    return (
      <div
        className="flex flex-col gap-3 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3"
        data-testid="step-modal-custom-tabs"
      >
        <div className="flex flex-wrap gap-1 border-b border-[var(--rh-border-subtle)] pb-2">
          {tabs.map((tab) => (
            <button
              key={tab.id}
              type="button"
              data-testid={`step-modal-tab-${tab.id}`}
              onClick={() => setCustomTab(tab.id)}
              className={cn(
                'cursor-pointer rounded-[var(--rh-radius-sm)] px-2.5 py-1 text-[11.5px] font-medium transition-colors',
                customTab === tab.id
                  ? 'bg-[var(--rh-primary)] text-[var(--rh-primary-fg)]'
                  : 'text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]',
              )}
            >
              {tab.label}
            </button>
          ))}
        </div>

        {customTab === 'ai' && (
          <div className="flex flex-col gap-2">
            <div className="flex items-center gap-2">
              <Input
                value={aiPrompt}
                disabled={readOnly || aiGenerating}
                data-testid="step-modal-ai-prompt-input"
                aria-label={tFallback(
                  locale,
                  'workflow.stepModal.aiPlaceholder',
                  '说清楚要做什么，例如：检查 443 端口占用并清理 7 天前日志',
                  'Describe what to do, e.g. check port 443 and clean 7-day logs',
                )}
                placeholder={tFallback(
                  locale,
                  'workflow.stepModal.aiPlaceholder',
                  '说清楚要做什么，例如：检查 443 端口占用并清理 7 天前日志',
                  'Describe what to do, e.g. check port 443 and clean 7-day logs',
                )}
                onChange={(e) => setAiPrompt(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    void handleAiGenerateCommand();
                  }
                }}
              />
              <Button
                type="button"
                size="sm"
                variant="primary"
                disabled={readOnly || aiGenerating || !aiPrompt.trim()}
                data-testid="step-modal-ai-gen-btn"
                onClick={() => void handleAiGenerateCommand()}
                className="shrink-0"
              >
                {aiGenerating ? (
                  <Loader2Icon className="h-3.5 w-3.5 animate-spin motion-reduce:animate-none" />
                ) : (
                  <SparklesIcon className="h-3.5 w-3.5" />
                )}
                <span>
                  {aiGenerating
                    ? tFallback(locale, 'workflow.stepModal.aiGenerating', '生成中...', 'Generating...')
                    : tFallback(locale, 'workflow.stepModal.aiGenerateBtn', '生成命令', 'Generate')}
                </span>
              </Button>
            </div>
            <div className="flex flex-wrap gap-1.5">
              {AI_STEP_PRESETS.map((preset, idx) => (
                <button
                  key={preset.id}
                  type="button"
                  disabled={readOnly || aiGenerating}
                  data-testid={`step-modal-ai-preset-${idx}`}
                  onClick={() =>
                    void handleAiGenerateCommand(isZh ? preset.promptZh : preset.promptEn)
                  }
                  className="cursor-pointer rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-0.5 text-[11px] text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-primary)] hover:text-[var(--rh-text-primary)] disabled:opacity-50"
                >
                  {isZh ? preset.labelZh : preset.labelEn}
                </button>
              ))}
            </div>
            {aiError && (
              <Alert variant="danger" className="text-[11px]">
                {aiError}
              </Alert>
            )}
          </div>
        )}

        {customTab === 'snippet' && (
          <div className="flex flex-col gap-1.5" data-testid="step-modal-snippet-list">
            {snippetsList.length === 0 ? (
              <div className="py-3 text-center text-[11.5px] text-[var(--rh-text-muted)]">
                {tFallback(
                  locale,
                  'workflow.stepModal.snippetEmpty',
                  '暂无终端快捷指令，可在设置中保存常用命令。',
                  'No terminal snippets saved yet.',
                )}
              </div>
            ) : (
              snippetsList.map((sn) => {
                const asciiCmd = isPureAscii(sn.command);
                return (
                  <button
                    key={sn.id}
                    type="button"
                    disabled={readOnly}
                    data-testid={`step-modal-snippet-${sn.id}`}
                    onClick={() => handleApplySnippet(sn)}
                    className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2 text-left transition-colors hover:border-[var(--rh-primary)]"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                        {sn.label}
                      </div>
                      <div
                        className={
                          asciiCmd
                            ? 'mono mt-0.5 truncate text-[10.5px] text-[var(--rh-text-muted)]'
                            : 'mt-0.5 truncate text-[10.5px] text-[var(--rh-text-muted)]'
                        }
                      >
                        {sn.command}
                      </div>
                    </div>
                    <Badge variant="neutral" className="shrink-0 text-[10px]">
                      {tFallback(locale, 'workflow.stepModal.importSnippet', '选用', 'Use')}
                    </Badge>
                  </button>
                );
              })
            )}
          </div>
        )}

        {customTab === 'local' && (
          <div className="flex flex-col gap-2.5" data-testid="step-modal-local-pane">
            <div className="flex flex-wrap items-center gap-1.5">
              <Button
                type="button"
                size="xs"
                variant={localSubMode === 'local_file' ? 'primary' : 'outline'}
                disabled={readOnly}
                data-testid="step-modal-local-mode-file"
                onClick={() => {
                  setLocalSubMode('local_file');
                  updateInlineDef((prev) => ({
                    ...prev,
                    runner: {
                      ...prev.runner,
                      kind: 'script_remote',
                      source: {
                        ...(prev.runner.source ?? {}),
                        kind: 'local_file',
                        interpreter: prev.runner.source?.interpreter ?? 'auto',
                        convertCrlfToLf: true,
                      },
                    },
                  }));
                }}
              >
                <FileCode2Icon className="h-3 w-3" />
                <span>{t('workflow.custom.source.localFile')}</span>
              </Button>
              <Button
                type="button"
                size="xs"
                variant={localSubMode === 'local_bundle' ? 'primary' : 'outline'}
                disabled={readOnly}
                data-testid="step-modal-local-mode-dir"
                onClick={() => {
                  setLocalSubMode('local_bundle');
                  updateInlineDef((prev) => ({
                    ...prev,
                    runner: {
                      ...prev.runner,
                      kind: 'script_remote',
                      source: {
                        ...(prev.runner.source ?? {}),
                        kind: 'local_bundle',
                        interpreter: prev.runner.source?.interpreter ?? 'auto',
                        convertCrlfToLf: true,
                      },
                    },
                  }));
                }}
              >
                <FolderOpenIcon className="h-3 w-3" />
                <span>{t('workflow.custom.source.localBundle')}</span>
              </Button>
            </div>

            {localSubMode === 'local_file' ? (
              <div className="flex items-center gap-1.5">
                <Input
                  aria-label={t('workflow.custom.source.localFile')}
                  data-testid="step-modal-local-path-input"
                  disabled={readOnly}
                  placeholder="/path/to/script.sh"
                  value={src?.localPath ?? ''}
                  onChange={(e) =>
                    updateInlineDef((prev) => ({
                      ...prev,
                      runner: {
                        ...prev.runner,
                        kind: 'script_remote',
                        source: {
                          ...(prev.runner.source ?? {}),
                          kind: 'local_file',
                          localPath: e.target.value,
                        },
                      },
                    }))
                  }
                />
                {onPickLocalPath && !readOnly && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="step-modal-pick-file-btn"
                    onClick={async () => {
                      const picked = (await onPickLocalPath('file')).trim();
                      if (!picked) return;
                      updateInlineDef((prev) => ({
                        ...prev,
                        runner: {
                          ...prev.runner,
                          kind: 'script_remote',
                          source: {
                            ...(prev.runner.source ?? {}),
                            kind: 'local_file',
                            localPath: picked,
                          },
                        },
                      }));
                      void runInspectLocal(picked, false);
                    }}
                  >
                    <FolderOpenIcon className="h-3.5 w-3.5" />
                    <span>
                      {tFallback(locale, 'workflow.stepModal.localPickFile', '选择文件', 'Browse')}
                    </span>
                  </Button>
                )}
                {onInspectLocalPath && !readOnly && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={inspectingLocal || !(src?.localPath ?? '').trim()}
                    aria-label={t('workflow.custom.pinTrust')}
                    onClick={() => void runInspectLocal(src?.localPath ?? '', false)}
                  >
                    {inspectingLocal ? (
                      <Loader2Icon className="h-3.5 w-3.5 animate-spin motion-reduce:animate-none" />
                    ) : (
                      <ShieldCheckIcon className="h-3.5 w-3.5" />
                    )}
                  </Button>
                )}
              </div>
            ) : (
              <div className="flex flex-col gap-2">
                <div className="flex items-center gap-1.5">
                  <Input
                    aria-label={t('workflow.custom.source.localBundle')}
                    data-testid="step-modal-local-dir-input"
                    disabled={readOnly}
                    placeholder="/path/to/bundle-dir"
                    value={src?.localDir ?? ''}
                    onChange={(e) =>
                      updateInlineDef((prev) => ({
                        ...prev,
                        runner: {
                          ...prev.runner,
                          kind: 'script_remote',
                          source: {
                            ...(prev.runner.source ?? {}),
                            kind: 'local_bundle',
                            localDir: e.target.value,
                          },
                        },
                      }))
                    }
                  />
                  {onPickLocalPath && !readOnly && (
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="step-modal-pick-dir-btn"
                      onClick={async () => {
                        const picked = (await onPickLocalPath('dir')).trim();
                        if (!picked) return;
                        updateInlineDef((prev) => ({
                          ...prev,
                          runner: {
                            ...prev.runner,
                            kind: 'script_remote',
                            source: {
                              ...(prev.runner.source ?? {}),
                              kind: 'local_bundle',
                              localDir: picked,
                            },
                          },
                        }));
                        void runInspectLocal(picked, true);
                      }}
                    >
                      <FolderOpenIcon className="h-3.5 w-3.5" />
                      <span>
                        {tFallback(locale, 'workflow.stepModal.localPickDir', '选择目录', 'Folder')}
                      </span>
                    </Button>
                  )}
                </div>
                <Input
                  aria-label="Entry command"
                  data-testid="step-modal-entry-cmd-input"
                  disabled={readOnly}
                  placeholder="sh deploy.sh"
                  value={src?.entryCommand ?? ''}
                  onChange={(e) =>
                    updateInlineDef((prev) => ({
                      ...prev,
                      runner: {
                        ...prev.runner,
                        kind: 'script_remote',
                        source: {
                          ...(prev.runner.source ?? {}),
                          kind: 'local_bundle',
                          entryCommand: e.target.value,
                        },
                      },
                    }))
                  }
                />
              </div>
            )}

            {src?.trustedSha256 && (
              <div className="flex items-center gap-1.5 text-[10.5px] text-[var(--rh-success)]">
                <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                <span className="mono truncate">
                  SHA-256: {stripCjkInMono(src.trustedSha256.slice(0, 24))}...
                </span>
              </div>
            )}
            {localMeta?.sha256 && localMeta.sha256 !== src?.trustedSha256 && !readOnly && (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5 text-[11px]">
                <span className="mono truncate text-[var(--rh-text-secondary)]">
                  SHA-256: {stripCjkInMono(localMeta.sha256.slice(0, 20))}...
                </span>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={() =>
                    updateInlineDef((prev) => ({
                      ...prev,
                      runner: {
                        ...prev.runner,
                        source: {
                          kind: prev.runner.source?.kind ?? localSubMode,
                          ...(prev.runner.source ?? {}),
                          trustedSha256: localMeta.sha256,
                        },
                      },
                    }))
                  }
                >
                  <ShieldCheckIcon className="h-3 w-3" />
                  <span>{t('workflow.custom.pinTrust')}</span>
                </Button>
              </div>
            )}
            {inspectError && (
              <Alert variant="danger" className="text-[11px]">
                {inspectError}
              </Alert>
            )}
          </div>
        )}

        {customTab === 'manual' && (
          <div className="flex flex-col gap-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Select
                  value={currentInterpreter}
                  disabled={readOnly}
                  onValueChange={(v) => {
                    if (!v) return;
                    if (isCustomNode(node)) {
                      updateInlineDef((prev) => ({
                        ...prev,
                        runner: {
                          ...prev.runner,
                          source: {
                            kind: 'inline',
                            ...(prev.runner.source ?? {}),
                            interpreter: v as ScriptInterpreter,
                          },
                        },
                      }));
                    } else {
                      updateConfig({ interpreter: v, sourceMode: 'manual' });
                    }
                  }}
                >
                  <SelectTrigger className="h-7 w-[108px] text-[11px]">
                    <SelectValue>{currentInterpreter}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    {INTERPRETERS.map((interp) => (
                      <SelectItem key={interp} value={interp}>
                        {interp}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
                <label className="flex items-center gap-1.5 text-[11px] text-[var(--rh-text-secondary)]">
                  <Switch
                    checked={
                      isCustomNode(node)
                        ? effectiveCustomDef?.riskLevel !== 'read_only'
                        : Boolean(nodeConfig.requiresApproval)
                    }
                    disabled={readOnly}
                    aria-label={t('workflow.inspector.requiresApproval')}
                    onCheckedChange={(checked) => {
                      if (isCustomNode(node)) {
                        updateInlineDef((prev) => ({
                          ...prev,
                          riskLevel: checked ? 'write_confirm' : 'read_only',
                        }));
                      } else {
                        updateConfig({ requiresApproval: checked, sourceMode: 'manual' });
                      }
                    }}
                  />
                  <span>{tFallback(locale, 'workflow.stepModal.mutatingFlag', '属于写入变更', 'Mutating step')}</span>
                </label>
              </div>
              {!readOnly && (
                <VariablePicker
                  locale={locale}
                  workflow={workflow}
                  currentNodeId={node.id}
                  customNodes={customNodes}
                  stepTestResults={stepTestResults}
                  latestRun={latestRun}
                  onInsert={(token) => {
                    const next = `${currentScriptText}${token}`;
                    if (isCustomNode(node)) {
                      updateInlineDef((prev) => ({
                        ...prev,
                        runner: {
                          ...prev.runner,
                          source: {
                            kind: 'inline',
                            ...(prev.runner.source ?? {}),
                            inlineScript: next,
                          },
                        },
                      }));
                    } else {
                      updateConfig({ script: next, sourceMode: 'manual' });
                    }
                  }}
                />
              )}
            </div>
            <Textarea
              aria-label={t('workflow.inspector.sshScript')}
              data-testid="step-modal-manual-script"
              disabled={readOnly}
              rows={5}
              className={cn(
                'min-h-[100px] text-[11.5px]',
                isPureAscii(currentScriptText) ? 'mono' : '',
              )}
              placeholder="#!/usr/bin/env sh&#10;uname -a && df -h /"
              value={currentScriptText}
              onChange={(e) => {
                const next = e.target.value;
                if (isCustomNode(node)) {
                  updateInlineDef((prev) => ({
                    ...prev,
                    runner: {
                      ...prev.runner,
                      source: {
                        kind: 'inline',
                        ...(prev.runner.source ?? {}),
                        inlineScript: next,
                      },
                    },
                  }));
                } else {
                  updateConfig({ script: next, sourceMode: 'manual' });
                }
              }}
            />
          </div>
        )}
      </div>
    );
  };

  const renderOfficialOrCustomInputs = () => {
    const def = effectiveCustomDef;
    if (!def) return null;
    const inputValues =
      nodeConfig.inputValues &&
      typeof nodeConfig.inputValues === 'object' &&
      !Array.isArray(nodeConfig.inputValues)
        ? (nodeConfig.inputValues as Record<string, unknown>)
        : {};
    const declaredInputs: CustomNodeInputField[] = (def.inputs ?? []).filter(
      (f) => f.key !== 'targetHostId',
    );
    const setCustomInputValue = (key: string, val: unknown) => {
      updateConfig({ inputValues: { ...inputValues, [key]: val } });
    };
    const otherWorkflows = allWorkflows.filter((w) => w.id !== workflow.id);

    return (
      <div className="flex flex-col gap-3">
        {def.runner.kind === 'subflow' && (
          <div className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
            <label className="flex flex-col gap-1.5 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
              <span>{t('workflow.custom.source.subflow')}</span>
              <Select
                value={def.runner.subflowWorkflowId || NONE_SENTINEL}
                disabled={readOnly}
                onValueChange={(v) => {
                  if (v === null) return;
                  updateInlineDef((prev) => ({
                    ...prev,
                    runner: {
                      ...prev.runner,
                      kind: 'subflow',
                      subflowWorkflowId: v === NONE_SENTINEL ? '' : v,
                    },
                  }));
                }}
              >
                <SelectTrigger data-testid="step-modal-subflow-select">
                  <SelectValue>
                    {(() => {
                      const wf = otherWorkflows.find((w) => w.id === def.runner.subflowWorkflowId);
                      return wf ? localizeWorkflowName(wf, locale) : def.runner.subflowWorkflowId || '-';
                    })()}
                  </SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value={NONE_SENTINEL}>-</SelectItem>
                  {otherWorkflows.map((w) => (
                    <SelectItem key={w.id} value={w.id}>
                      {localizeWorkflowName(w, locale)}
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </label>
          </div>
        )}

        {declaredInputs.length > 0 && (
          <div
            className="grid grid-cols-1 gap-3 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3 sm:grid-cols-2"
            data-testid="step-modal-official-inputs"
          >
            {declaredInputs.map((field) => {
              const rawVal =
                inputValues[field.key] !== undefined
                  ? inputValues[field.key]
                  : nodeConfig[field.key] !== undefined
                    ? nodeConfig[field.key]
                    : (field.defaultValue ?? '');
              const fieldLabel = isZh
                ? field.label || field.key
                : field.labelEn || localizeWorkflowText(field.label || field.key, locale);

              if (field.type === 'boolean') {
                return (
                  <div
                    key={field.key}
                    className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5"
                  >
                    <span className="text-[11.5px] text-[var(--rh-text-secondary)]">{fieldLabel}</span>
                    <Switch
                      checked={Boolean(rawVal)}
                      disabled={readOnly}
                      aria-label={fieldLabel}
                      data-testid={`step-modal-input-${field.key}`}
                      onCheckedChange={(checked) => setCustomInputValue(field.key, checked)}
                    />
                  </div>
                );
              }

              if (field.type === 'select' && field.options && field.options.length > 0) {
                const strVal = rawVal === undefined || rawVal === null ? '' : String(rawVal);
                const chosen = field.options.find((o) => o.value === strVal);
                return (
                  <label
                    key={field.key}
                    className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]"
                  >
                    <span>{fieldLabel}</span>
                    <Select
                      value={strVal || field.options[0].value}
                      disabled={readOnly}
                      onValueChange={(v) => v && setCustomInputValue(field.key, v)}
                    >
                      <SelectTrigger aria-label={fieldLabel} data-testid={`step-modal-input-${field.key}`}>
                        <SelectValue>
                          {chosen ? localizeWorkflowText(chosen.label, locale) : strVal || '-'}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {field.options.map((opt) => (
                          <SelectItem key={opt.value} value={opt.value}>
                            {localizeWorkflowText(opt.label, locale)}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                  </label>
                );
              }

              return (
                <div
                  key={field.key}
                  className={field.type === 'textarea' ? 'sm:col-span-2' : undefined}
                >
                  <ModalVarField
                    locale={locale}
                    workflow={workflow}
                    nodeId={node.id}
                    customNodes={customNodes}
                    stepTestResults={stepTestResults}
                    latestRun={latestRun}
                    label={fieldLabel}
                    value={rawVal === undefined || rawVal === null ? '' : String(rawVal)}
                    multiline={field.type === 'textarea'}
                    disabled={readOnly}
                    placeholder={
                      field.placeholder
                        ? localizeWorkflowText(field.placeholder, locale)
                        : undefined
                    }
                    testId={`step-modal-input-${field.key}`}
                    onChange={(next) => setCustomInputValue(field.key, next)}
                  />
                </div>
              );
            })}
          </div>
        )}

        {/* Optional lightweight actions for official/custom presets */}
        {!readOnly && (
          <div className="flex flex-wrap items-center justify-between gap-2 text-[11px]">
            <button
              type="button"
              onClick={() => setShowOfficialSourceEditor((v) => !v)}
              className="cursor-pointer text-[var(--rh-text-muted)] hover:text-[var(--rh-brand-text)]"
            >
              {showOfficialSourceEditor
                ? tFallback(locale, 'workflow.stepModal.hideCustomSource', '收起脚本来源替换', 'Hide custom script source')
                : tFallback(locale, 'workflow.stepModal.swapCustomSource', '替换为自定义脚本 / 本地目录包 ›', 'Swap to custom script / local bundle ›')}
            </button>
            <div className="flex items-center gap-1.5">
              {isOfficialPreset && onResetOfficialDefault && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => void onResetOfficialDefault(node)}
                >
                  <RotateCcwIcon className="h-3 w-3" />
                  <span>{t('workflow.step.resetOfficialDefault')}</span>
                </Button>
              )}
              {onSaveAsFavorite && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => void onSaveAsFavorite(def)}
                >
                  <StarIcon className="h-3 w-3" />
                  <span>{t('workflow.step.saveAsFavorite')}</span>
                </Button>
              )}
            </div>
          </div>
        )}
        {showOfficialSourceEditor && renderCustomHostTabs()}
      </div>
    );
  };

  const renderStepBody = (): React.ReactNode => {
    if (isCustomHostAction) {
      return renderCustomHostTabs();
    }
    if (isCustomNode(node)) {
      return renderOfficialOrCustomInputs();
    }

    switch (node.type) {
      case 'ai.step': {
        const promptTemplate = String(nodeConfig.promptTemplate ?? '');
        const stopOnFalse = nodeConfig.stopOnFalse === true;
        const providerId = String(nodeConfig.providerId ?? node.policy?.providerId ?? '');
        const modelId = String(nodeConfig.modelId ?? node.policy?.modelId ?? '');
        const activeProvider = providers.find((p) => p.id === providerId);
        const providerModels = activeProvider?.models ?? [];

        return (
          <div className="flex flex-col gap-3 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
            <ModalVarField
              locale={locale}
              workflow={workflow}
              nodeId={node.id}
              customNodes={customNodes}
              stepTestResults={stepTestResults}
              latestRun={latestRun}
              label={tFallback(
                locale,
                'workflow.stepModal.aiPromptLabel',
                '用大白话告诉 AI 这一步要判断或汇总什么',
                'Describe in plain language what AI should evaluate or summarize',
              )}
              value={isTemplateDerived ? localizeWorkflowText(promptTemplate, locale) : promptTemplate}
              multiline
              rows={3}
              disabled={readOnly}
              testId="step-modal-ai-judge-prompt"
              onChange={(next) => updateConfig({ promptTemplate: next })}
            />
            <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2">
              <span className="text-[11.5px] text-[var(--rh-text-primary)]">
                {tFallback(
                  locale,
                  'workflow.stepModal.aiStopOnFalse',
                  '判定「无需继续」时，提前安全结束后续步骤并输出结论',
                  'Stop safely early and output summary when condition is not met',
                )}
              </span>
              <Switch
                checked={stopOnFalse}
                disabled={readOnly}
                aria-label={tFallback(
                  locale,
                  'workflow.stepModal.aiStopOnFalse',
                  '判定不满足提前结束',
                  'Stop early when false',
                )}
                data-testid="step-modal-ai-stop-toggle"
                onCheckedChange={(checked) => updateConfig({ stopOnFalse: checked })}
              />
            </div>
            {providers.length > 0 && (
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.inspector.aiProvider')}</span>
                  <Select
                    value={providerId || NONE_SENTINEL}
                    disabled={readOnly}
                    onValueChange={(v) =>
                      v !== null &&
                      updateConfig({ providerId: v === NONE_SENTINEL ? '' : v, modelId: '' })
                    }
                  >
                    <SelectTrigger className="h-7 text-[11.5px]">
                      <SelectValue>{providerId || t('workflow.inspector.aiDefaultRoute')}</SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      <SelectItem value={NONE_SENTINEL}>{t('workflow.inspector.aiDefaultRoute')}</SelectItem>
                      {providers.map((p) => (
                        <SelectItem key={p.id} value={p.id}>
                          {p.id}
                        </SelectItem>
                      ))}
                    </SelectPopup>
                  </Select>
                </label>
                <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.inspector.aiModel')}</span>
                  {providerModels.length > 0 ? (
                    <Select
                      value={modelId || NONE_SENTINEL}
                      disabled={readOnly}
                      onValueChange={(v) =>
                        v !== null && updateConfig({ modelId: v === NONE_SENTINEL ? '' : v })
                      }
                    >
                      <SelectTrigger className="h-7 text-[11.5px]">
                        <SelectValue>{modelId || t('workflow.inspector.aiDefaultRoute')}</SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        <SelectItem value={NONE_SENTINEL}>{t('workflow.inspector.aiDefaultRoute')}</SelectItem>
                        {providerModels.map((m) => (
                          <SelectItem key={m} value={m}>
                            {m}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                  ) : (
                    <Input
                      disabled={readOnly}
                      className="mono h-7 text-[11.5px]"
                      placeholder="auto"
                      value={modelId}
                      onChange={(e) => updateConfig({ modelId: e.target.value })}
                    />
                  )}
                </label>
              </div>
            )}
          </div>
        );
      }

      case 'sftp.render': {
        const remotePath = String(nodeConfig.remotePath ?? '/etc/caddy/conf.d/app.caddy');
        const template = String(nodeConfig.template ?? nodeConfig.content ?? '');
        const fileMode = String(nodeConfig.mode ?? '0644');
        return (
          <div className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
              <div className="sm:col-span-2">
                <ModalVarField
                  locale={locale}
                  workflow={workflow}
                  nodeId={node.id}
                  customNodes={customNodes}
                  stepTestResults={stepTestResults}
                  latestRun={latestRun}
                  label={t('workflow.inspector.remotePath')}
                  value={remotePath}
                  disabled={readOnly}
                  testId="step-modal-sftp-path"
                  onChange={(next) => updateConfig({ remotePath: next })}
                />
              </div>
              <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.fileMode')}</span>
                <Input
                  disabled={readOnly}
                  className="mono"
                  value={fileMode}
                  onChange={(e) => updateConfig({ mode: e.target.value })}
                />
              </label>
            </div>
            <ModalVarField
              locale={locale}
              workflow={workflow}
              nodeId={node.id}
              customNodes={customNodes}
              stepTestResults={stepTestResults}
              latestRun={latestRun}
              label={t('workflow.inspector.renderTemplate')}
              value={template}
              multiline
              rows={4}
              disabled={readOnly}
              testId="step-modal-sftp-template"
              onChange={(next) => updateConfig({ template: next })}
            />
          </div>
        );
      }

      case 'connector.http': {
        const connectorId = String(nodeConfig.connectorId ?? '');
        const method = String(nodeConfig.method ?? 'POST').toUpperCase();
        const path = String(nodeConfig.path ?? '/');
        const body =
          typeof nodeConfig.body === 'string'
            ? nodeConfig.body
            : JSON.stringify(nodeConfig.body ?? '', null, 2);
        const activeConnector = connectors.find((c) => c.id === connectorId) ?? null;
        return (
          <div className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
              <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.connectorSelect')}</span>
                <Select
                  value={connectorId || NONE_SENTINEL}
                  disabled={readOnly}
                  onValueChange={(v) =>
                    v !== null && updateConfig({ connectorId: v === NONE_SENTINEL ? '' : v })
                  }
                >
                  <SelectTrigger>
                    <SelectValue>{activeConnector ? activeConnector.name : connectorId || '-'}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value={NONE_SENTINEL}>{t('workflow.inspector.connectorNone')}</SelectItem>
                    {connectors.map((c) => (
                      <SelectItem key={c.id} value={c.id}>
                        {c.name}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </label>
              <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.httpMethod')}</span>
                <Select
                  value={HTTP_METHODS.includes(method as (typeof HTTP_METHODS)[number]) ? method : 'POST'}
                  disabled={readOnly}
                  onValueChange={(v) => v && updateConfig({ method: v })}
                >
                  <SelectTrigger>
                    <SelectValue>{method}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    {HTTP_METHODS.map((m) => (
                      <SelectItem key={m} value={m}>
                        {m}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </label>
              <ModalVarField
                locale={locale}
                workflow={workflow}
                nodeId={node.id}
                customNodes={customNodes}
                stepTestResults={stepTestResults}
                latestRun={latestRun}
                label={t('workflow.inspector.httpPath')}
                value={path}
                disabled={readOnly}
                onChange={(next) => updateConfig({ path: next })}
              />
            </div>
            {method !== 'GET' && (
              <ModalVarField
                locale={locale}
                workflow={workflow}
                nodeId={node.id}
                customNodes={customNodes}
                stepTestResults={stepTestResults}
                latestRun={latestRun}
                label={t('workflow.inspector.httpBody')}
                value={body === '""' ? '' : body}
                multiline
                rows={3}
                disabled={readOnly}
                onChange={(next) => updateConfig({ body: next })}
              />
            )}
          </div>
        );
      }

      case 'local.exec': {
        const command = String(nodeConfig.command ?? '');
        const workingDir = String(nodeConfig.workingDir ?? '');
        return (
          <div className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
            <Alert variant="warning" className="text-[11px]">
              <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0" />
              <span>{t('workflow.inspector.localExecGuard')}</span>
            </Alert>
            <ModalVarField
              locale={locale}
              workflow={workflow}
              nodeId={node.id}
              customNodes={customNodes}
              stepTestResults={stepTestResults}
              latestRun={latestRun}
              label={t('workflow.inspector.localCommand')}
              value={command}
              multiline
              rows={3}
              disabled={readOnly}
              testId="step-modal-local-cmd"
              onChange={(next) => updateConfig({ command: next })}
            />
            <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.workingDir')}</span>
              <Input
                disabled={readOnly}
                value={workingDir}
                onChange={(e) => updateConfig({ workingDir: e.target.value })}
              />
            </label>
          </div>
        );
      }

      case 'hitl.approve': {
        const summaryText = String(nodeConfig.summary ?? '');
        const tweakFields = Array.isArray(nodeConfig.tweakFields)
          ? (nodeConfig.tweakFields as WorkflowInputField[])
          : [];
        return (
          <div className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
            <ModalVarField
              locale={locale}
              workflow={workflow}
              nodeId={node.id}
              customNodes={customNodes}
              stepTestResults={stepTestResults}
              latestRun={latestRun}
              label={t('workflow.inspector.approvalSummary')}
              value={isTemplateDerived ? localizeWorkflowText(summaryText, locale) : summaryText}
              multiline
              rows={2}
              disabled={readOnly}
              onChange={(next) => updateConfig({ summary: next })}
            />
            <div className="flex items-center justify-between text-[11px] text-[var(--rh-text-secondary)]">
              <span>
                {t('workflow.inspector.tweakFieldsTitle')} ({tweakFields.length})
              </span>
              {!readOnly && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={() =>
                    updateConfig({
                      tweakFields: [
                        ...tweakFields,
                        {
                          key: `param_${tweakFields.length + 1}`,
                          label: isZh ? `参数 ${tweakFields.length + 1}` : `Param ${tweakFields.length + 1}`,
                          type: 'text',
                        },
                      ],
                    })
                  }
                >
                  <PlusIcon className="h-3 w-3" />
                  <span>{t('workflow.inspector.addField')}</span>
                </Button>
              )}
            </div>
            {tweakFields.map((f, idx) => (
              <div key={idx} className="flex items-center gap-1.5">
                <Input
                  disabled={readOnly}
                  className="mono h-7 flex-1 text-[11px]"
                  value={f.key}
                  onChange={(e) =>
                    updateConfig({
                      tweakFields: tweakFields.map((it, i) =>
                        i === idx ? { ...it, key: e.target.value.replace(/\s+/g, '') } : it,
                      ),
                    })
                  }
                />
                <Input
                  disabled={readOnly}
                  className="h-7 flex-1 text-[11px]"
                  value={f.label}
                  onChange={(e) =>
                    updateConfig({
                      tweakFields: tweakFields.map((it, i) =>
                        i === idx ? { ...it, label: e.target.value } : it,
                      ),
                    })
                  }
                />
                <Select
                  value={f.type}
                  disabled={readOnly}
                  onValueChange={(v) =>
                    v &&
                    updateConfig({
                      tweakFields: tweakFields.map((it, i) =>
                        i === idx ? { ...it, type: v as WorkflowInputFieldType } : it,
                      ),
                    })
                  }
                >
                  <SelectTrigger className="h-7 w-[92px] text-[11px]">
                    <SelectValue>{f.type}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    {INPUT_FIELD_TYPES.map((ft) => (
                      <SelectItem key={ft} value={ft}>
                        {ft}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
                {!readOnly && (
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    aria-label={t('core.vault.delete')}
                    onClick={() =>
                      updateConfig({ tweakFields: tweakFields.filter((_, i) => i !== idx) })
                    }
                  >
                    <Trash2Icon className="h-3 w-3" />
                  </Button>
                )}
              </div>
            ))}
          </div>
        );
      }

      case 'output.artifact': {
        const specs: ArtifactSpec[] = Array.isArray(nodeConfig.artifacts)
          ? (nodeConfig.artifacts as ArtifactSpec[])
          : [];
        return (
          <div className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
            <div className="flex items-center justify-between">
              <span className="text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
                {t('workflow.inspector.artifactList')} ({specs.length})
              </span>
              {!readOnly && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={() =>
                    updateConfig({
                      artifacts: [
                        ...specs,
                        {
                          kind: 'url_copy',
                          title: isZh ? `产物 ${specs.length + 1}` : `Artifact ${specs.length + 1}`,
                          valueTemplate: '',
                        },
                      ],
                    })
                  }
                >
                  <PlusIcon className="h-3 w-3" />
                  <span>{t('workflow.inspector.addArtifact')}</span>
                </Button>
              )}
            </div>
            {specs.map((spec, idx) => (
              <div
                key={idx}
                className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2"
              >
                <div className="flex items-center gap-1.5">
                  <Select
                    value={spec.kind}
                    disabled={readOnly}
                    onValueChange={(v) =>
                      v &&
                      updateConfig({
                        artifacts: specs.map((s, i) =>
                          i === idx ? { ...s, kind: v as ArtifactKind } : s,
                        ),
                      })
                    }
                  >
                    <SelectTrigger className="h-7 w-[124px] text-[11px]">
                      <SelectValue>{spec.kind}</SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      {ARTIFACT_KINDS.map((ak) => (
                        <SelectItem key={ak} value={ak}>
                          {ak}
                        </SelectItem>
                      ))}
                    </SelectPopup>
                  </Select>
                  <Input
                    disabled={readOnly}
                    className="h-7 flex-1 text-[11.5px]"
                    value={isTemplateDerived ? localizeWorkflowText(spec.title, locale) : spec.title}
                    onChange={(e) =>
                      updateConfig({
                        artifacts: specs.map((s, i) =>
                          i === idx ? { ...s, title: e.target.value } : s,
                        ),
                      })
                    }
                  />
                  {!readOnly && (
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      aria-label={t('core.vault.delete')}
                      onClick={() => updateConfig({ artifacts: specs.filter((_, i) => i !== idx) })}
                    >
                      <Trash2Icon className="h-3 w-3" />
                    </Button>
                  )}
                </div>
                <Input
                  disabled={readOnly}
                  className="h-7 text-[11px]"
                  placeholder="{{steps.prev.output.url}}"
                  value={spec.valueTemplate ?? ''}
                  onChange={(e) =>
                    updateConfig({
                      artifacts: specs.map((s, i) =>
                        i === idx ? { ...s, valueTemplate: e.target.value } : s,
                      ),
                    })
                  }
                />
              </div>
            ))}
          </div>
        );
      }

      case 'logic.branch': {
        const cases: BranchCase[] = Array.isArray(nodeConfig.cases)
          ? (nodeConfig.cases as BranchCase[])
          : [{ port: 'pass', label: isZh ? '达标' : 'Pass', expr: 'true' }];
        return (
          <div className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
            <div className="flex items-center justify-between">
              <span className="text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
                {t('workflow.inspector.branchCases')}
              </span>
              {!readOnly && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={() =>
                    updateConfig({
                      cases: [
                        ...cases,
                        {
                          port: `case_${cases.length + 1}`,
                          label: isZh ? `分支 ${cases.length + 1}` : `Branch ${cases.length + 1}`,
                          expr: '',
                        },
                      ],
                    })
                  }
                >
                  <PlusIcon className="h-3 w-3" />
                  <span>{t('workflow.runbook.addBranchCase')}</span>
                </Button>
              )}
            </div>
            {cases.map((c, idx) => (
              <div key={idx} className="flex flex-col gap-1.5 rounded bg-[var(--rh-bg-surface)] p-2">
                <div className="flex items-center gap-1.5">
                  <Input
                    disabled={readOnly}
                    className="mono h-7 w-[92px] text-[11px]"
                    value={c.port}
                    onChange={(e) =>
                      updateConfig({
                        cases: cases.map((item, i) =>
                          i === idx ? { ...item, port: e.target.value.replace(/\s+/g, '') } : item,
                        ),
                      })
                    }
                  />
                  <Input
                    disabled={readOnly}
                    className="h-7 flex-1 text-[11.5px]"
                    value={isTemplateDerived ? localizeWorkflowText(c.label, locale) : c.label}
                    onChange={(e) =>
                      updateConfig({
                        cases: cases.map((item, i) =>
                          i === idx ? { ...item, label: e.target.value } : item,
                        ),
                      })
                    }
                  />
                </div>
                <Input
                  disabled={readOnly}
                  className="mono h-7 text-[11px]"
                  value={c.expr}
                  onChange={(e) =>
                    updateConfig({
                      cases: cases.map((item, i) => (i === idx ? { ...item, expr: e.target.value } : item)),
                    })
                  }
                />
              </div>
            ))}
          </div>
        );
      }

      case 'logic.batch': {
        const strategy = (String(nodeConfig.strategy ?? 'canary') as BatchStrategy) || 'canary';
        const maxConcurrency =
          typeof nodeConfig.maxConcurrency === 'number' ? nodeConfig.maxConcurrency : 3;
        return (
          <div className="grid grid-cols-1 gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
              <span>{t('workflow.runbook.batchStrategyLabel')}</span>
              <Select
                value={strategy}
                disabled={readOnly}
                onValueChange={(v) => v && updateConfig({ strategy: v })}
              >
                <SelectTrigger>
                  <SelectValue>{strategy}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="canary">{t('workflow.option.mode.canary')}</SelectItem>
                  <SelectItem value="serial">{t('workflow.option.mode.serial')}</SelectItem>
                  <SelectItem value="parallel">{t('workflow.option.mode.parallel')}</SelectItem>
                </SelectPopup>
              </Select>
            </label>
            <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
              <span>{t('workflow.runbook.batchConcurrencyLabel')}</span>
              <Input
                type="number"
                min={1}
                max={32}
                disabled={readOnly}
                className="mono"
                value={String(maxConcurrency)}
                onChange={(e) => {
                  const n = Number(e.target.value);
                  if (Number.isFinite(n) && n >= 1) {
                    updateConfig({ maxConcurrency: Math.min(32, Math.max(1, Math.round(n))) });
                  }
                }}
              />
            </label>
          </div>
        );
      }

      case 'data.transform': {
        return (
          <div className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
            <ModalVarField
              locale={locale}
              workflow={workflow}
              nodeId={node.id}
              customNodes={customNodes}
              stepTestResults={stepTestResults}
              latestRun={latestRun}
              label={t('workflow.inspector.renderTemplate')}
              value={String(nodeConfig.template ?? nodeConfig.rowsExpr ?? '')}
              multiline
              rows={3}
              disabled={readOnly}
              onChange={(next) => updateConfig({ template: next })}
            />
          </div>
        );
      }

      default:
        return blockMeta ? (
          <div className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3 text-[12px] text-[var(--rh-text-secondary)]">
            {isZh ? blockMeta.summaryZh : blockMeta.summaryEn}
          </div>
        ) : null;
    }
  };

  const onFailValue = node.policy?.onFail === 'continue' ? 'continue' : 'stop';
  const retriesValue = String(Math.min(3, Math.max(0, Number(node.policy?.retries ?? 0))));

  const currentHostLabel = (() => {
    if (node.hostId) {
      const h = hosts.find((x) => x.id === node.hostId);
      const overridePrefix = tFallback(
        locale,
        'workflow.stepModal.overrideHost',
        '单独指定主机',
        'Override host',
      );
      const sep = isZh ? '：' : ': ';
      return h
        ? `${overridePrefix}${sep}${h.name} (${h.host})`
        : `${overridePrefix}${sep}${node.hostId}`;
    }
    if (workflow.hostSelector?.mode === 'dynamic') {
      const rule = [
        ...(workflow.hostSelector.regions ?? []),
        ...(workflow.hostSelector.tags ?? []),
      ].join(' / ');
      return isZh
        ? `跟随流程 · 动态匹配${rule ? `「${rule}」` : ''}（${resolvedHosts.length} 台）`
        : `Follow playbook · Dynamic ${rule || 'All'} (${resolvedHosts.length})`;
    }
    if (resolvedHosts.length > 1) {
      return isZh
        ? `跟随流程（${resolvedHosts.length} 台主机）`
        : `Follow playbook (${resolvedHosts.length} hosts)`;
    }
    if (resolvedHosts.length === 1) {
      return isZh
        ? `跟随流程（${resolvedHosts[0].name}）`
        : `Follow playbook (${resolvedHosts[0].name})`;
    }
    return tFallback(
      locale,
      'workflow.stepModal.followPlaybookEmpty',
      '跟随流程（尚未选择主机）',
      'Follow playbook (no host selected)',
    );
  })();

  const handleSampleHostChange = (nextHostId: string) => {
    if (onChangeSampleHostId) {
      onChangeSampleHostId(nextHostId);
    } else {
      setInternalSampleHostId(nextHostId);
    }
  };

  // Wave 26: Step 5 Pre-Flight Checks & 3-way Probe Hub remediation derivations
  const nodeInputValues =
    nodeConfig.inputValues &&
    typeof nodeConfig.inputValues === 'object' &&
    !Array.isArray(nodeConfig.inputValues)
      ? (nodeConfig.inputValues as Record<string, unknown>)
      : {};
  const skipProbeEnabled =
    isTruthyConfigFlag(nodeConfig.skipProbeIfUnready) ||
    isTruthyConfigFlag(nodeInputValues.skipProbeIfUnready);
  const preFlightChecks: PreFlightCheckItem[] = Array.isArray(activePlan?.preFlightChecks)
    ? activePlan.preFlightChecks
    : [];
  const serverPreFlightChecks = preFlightChecks.filter((c) => c.scope === 'server');
  const targetPreFlightChecks = preFlightChecks.filter((c) => c.scope === 'target');
  const isProbeStep =
    effectiveCustomId === 'official.probe.cfsm' ||
    node.id === 'step5_cfsm' ||
    preFlightChecks.length > 0 ||
    Boolean(activePlan?.probeHubUnready);
  const hasBlockedServerCheck = serverPreFlightChecks.some((c) => c.status === 'blocked');
  const probeHubUnready = Boolean(activePlan?.probeHubUnready || hasBlockedServerCheck);
  const showPreFlightCard =
    preFlightChecks.length > 0 ||
    probeHubUnready ||
    (isProbeStep && skipProbeEnabled) ||
    fallbackReadyNotice;

  const overallPreFlightStatus: 'ready' | 'warn' | 'blocked' = preFlightChecks.some(
    (c) => c.status === 'blocked',
  ) || (probeHubUnready && !skipProbeEnabled)
    ? 'blocked'
    : preFlightChecks.some((c) => c.status === 'warn') || skipProbeEnabled
      ? 'warn'
      : 'ready';

  const candidateFallbackHostId =
    activePlan?.probeFallbackHostId ||
    node.hostId ||
    activeSampleHost?.id ||
    workflow.targetHostIds?.[0] ||
    '';
  const fallbackHostRec = candidateFallbackHostId
    ? hosts.find((h) => h.id === candidateFallbackHostId)
    : undefined;
  const fallbackResolvedRec = candidateFallbackHostId
    ? resolvedHosts.find((h) => h.id === candidateFallbackHostId)
    : undefined;
  const fallbackEligible =
    activePlan?.probeFallbackEligible !== undefined
      ? Boolean(activePlan.probeFallbackEligible && candidateFallbackHostId)
      : Boolean(
          fallbackHostRec &&
            fallbackHostRec.networkMode !== 'nat' &&
            fallbackHostRec.status !== 'offline',
        );
  const fallbackHostName =
    fallbackHostRec?.name || fallbackResolvedRec?.name || candidateFallbackHostId;

  const handleToggleSkipProbe = (nextSkip: boolean) => {
    if (readOnly) return;
    updateConfig({
      skipProbeIfUnready: nextSkip,
      inputValues: {
        ...nodeInputValues,
        skipProbeIfUnready: nextSkip,
      },
    });
    if (nextSkip) {
      onSkipProbeIfUnready?.(node.id);
    }
  };

  const handleConfirmInitFallbackHub = async () => {
    if (!onInitFallbackProbeHub || !candidateFallbackHostId) return;
    setLocalFallbackBusy(true);
    setFallbackError('');
    try {
      await onInitFallbackProbeHub(candidateFallbackHostId);
      setFallbackConfirmOpen(false);
      setFallbackReadyNotice(true);
      setPlanRefreshNonce((n) => n + 1);
    } catch (e) {
      setFallbackError(e instanceof Error ? e.message : String(e));
    } finally {
      setLocalFallbackBusy(false);
    }
  };

  const renderPreFlightCheckRow = (item: PreFlightCheckItem) => {
    const isReady = item.status === 'ready';
    const isBlocked = item.status === 'blocked';
    const displayTitle =
      !isZh && hasCjk(item.title || '')
        ? item.scope === 'server'
          ? 'Probe Hub Check'
          : 'Target Host Check'
        : item.title;
    const displayDetail =
      !isZh && hasCjk(item.detail || '')
        ? isReady
          ? 'Ready'
          : isBlocked
            ? 'Blocked — configure Probe Hub or select a fallback action below.'
            : 'Warning — review target host readiness before running.'
        : item.detail;
    const displayRemediation =
      !isZh && item.remediation && hasCjk(item.remediation)
        ? item.scope === 'server'
          ? 'Configure Probe Hub in Settings or initialize a fallback hub on an eligible public host.'
          : 'Check target host architecture, downloader tools, DNS, and outbound connectivity.'
        : item.remediation;
    return (
      <div
        key={`${item.scope}-${item.key}`}
        data-testid={`step-modal-preflight-item-${item.key}`}
        className="flex items-start gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-2 text-[11.5px]"
      >
        <span className="mt-0.5 shrink-0">
          {isReady ? (
            <CheckCircle2Icon className="h-3.5 w-3.5 text-[var(--rh-success)]" />
          ) : isBlocked ? (
            <XCircleIcon className="h-3.5 w-3.5 text-[var(--rh-danger)]" />
          ) : (
            <AlertTriangleIcon className="h-3.5 w-3.5 text-[var(--rh-warning)]" />
          )}
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <div className="flex flex-wrap items-center justify-between gap-1.5">
            <span className="font-medium text-[var(--rh-text-primary)]">{displayTitle}</span>
            <Badge
              variant={isReady ? 'success' : isBlocked ? 'danger' : 'warning'}
              className="shrink-0 text-[10px]"
            >
              {isReady
                ? t('workflow.preflight.ready')
                : isBlocked
                  ? t('workflow.preflight.blocked')
                  : t('workflow.preflight.warn')}
            </Badge>
          </div>
          {displayDetail && (
            <p className="m-0 break-words leading-relaxed text-[11px] text-[var(--rh-text-secondary)]">
              {displayDetail}
            </p>
          )}
          {displayRemediation && !isReady && (
            <p className="m-0 break-words text-[10.5px] text-[var(--rh-text-muted)]">
              {displayRemediation}
            </p>
          )}
        </div>
      </div>
    );
  };

  return (
    <>
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup
        className="max-w-[660px]"
        data-testid="step-detail-modal"
        closeLabel={t('core.agent.drawer.close')}
      >
        {/* Header: Step Index + Editable Title + Move Up / Down / Delete */}
        <div className="flex items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-4 py-3 pr-11">
          <div className="flex min-w-0 flex-1 items-center gap-2.5">
            <span className="mono inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] text-[11px] font-semibold text-[var(--rh-text-secondary)]">
              {stepIndex + 1}
            </span>
            <Input
              aria-label={t('workflow.inspector.nodeTitle')}
              data-testid="step-modal-title-input"
              disabled={readOnly}
              value={isTemplateDerived ? localizeWorkflowText(node.label, locale) : node.label}
              onChange={(e) => onUpdateNode({ label: e.target.value })}
              className="h-8 min-w-0 flex-1 border-transparent bg-transparent px-1.5 text-[14px] font-semibold shadow-none hover:border-[var(--rh-border-subtle)] focus-visible:border-[var(--rh-primary)] focus-visible:bg-[var(--rh-bg-surface)]"
            />
          </div>
          {!readOnly && (
            <div className="flex shrink-0 items-center gap-1">
              {onMoveUp && (
                <Button
                  type="button"
                  size="icon"
                  variant="ghost"
                  disabled={!canMoveUp || stepIndex <= 0}
                  aria-label={t('workflow.runbook.moveUp')}
                  data-testid="step-modal-move-up"
                  onClick={onMoveUp}
                  className="h-7 w-7"
                >
                  <ArrowUpIcon className="h-3.5 w-3.5" />
                </Button>
              )}
              {onMoveDown && (
                <Button
                  type="button"
                  size="icon"
                  variant="ghost"
                  disabled={!canMoveDown || stepIndex >= totalCount - 1}
                  aria-label={t('workflow.runbook.moveDown')}
                  data-testid="step-modal-move-down"
                  onClick={onMoveDown}
                  className="h-7 w-7"
                >
                  <ArrowDownIcon className="h-3.5 w-3.5" />
                </Button>
              )}
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('core.vault.delete')}
                data-testid="step-modal-delete"
                onClick={() => {
                  onDeleteNode();
                  onOpenChange(false);
                }}
                className="h-7 w-7 text-[var(--rh-danger)] hover:bg-[var(--rh-danger-soft)]"
              >
                <Trash2Icon className="h-3.5 w-3.5" />
              </Button>
            </div>
          )}
        </div>

        {/* Scrollable Focused Body */}
        <div className="flex max-h-[calc(100vh-196px)] flex-col gap-3 overflow-y-auto px-4 py-3.5">
          {/* Validation Warnings */}
          {validationIssues.length > 0 && (
            <Alert variant="warning" className="text-[11.5px]">
              <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0" />
              <div className="flex flex-col gap-0.5">
                {validationIssues.map((iss, i) => (
                  <span key={i}>{iss.message}</span>
                ))}
              </div>
            </Alert>
          )}

          {/* 1. Target Execution Row */}
          <div
            className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-3 py-2 text-[12px]"
            data-testid="step-modal-target-row"
          >
            {targetKind === 'host' ? (
              <>
                <div className="flex min-w-0 flex-1 items-center gap-2">
                  <ServerIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                  <span className="shrink-0 text-[var(--rh-text-muted)]">
                    {tFallback(locale, 'workflow.stepModal.targetLocation', '执行主机', 'Target host')}
                  </span>
                  <span className="min-w-0 truncate font-medium text-[var(--rh-text-primary)]">
                    {currentHostLabel}
                  </span>
                </div>
                {!readOnly && (
                  <div className="flex shrink-0 items-center gap-1.5">
                    {node.hostId && (
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        data-testid="step-modal-reset-host-btn"
                        onClick={() => onUpdateNode({ hostId: '' })}
                      >
                        {tFallback(locale, 'workflow.stepModal.resetFollow', '恢复跟随', 'Reset')}
                      </Button>
                    )}
                    {onOpenHostOverride ? (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="step-modal-change-host-btn"
                        onClick={() => onOpenHostOverride(node.id)}
                      >
                        {tFallback(locale, 'workflow.stepModal.changeHost', '更换此步主机', 'Override Host')}
                      </Button>
                    ) : (
                      <Popover open={hostPopoverOpen} onOpenChange={setHostPopoverOpen}>
                        <PopoverTrigger
                          data-testid="step-modal-change-host-btn"
                          render={
                            <Button type="button" size="xs" variant="outline">
                              {tFallback(
                                locale,
                                'workflow.stepModal.changeHost',
                                '更换此步主机',
                                'Override Host',
                              )}
                            </Button>
                          }
                        />
                        <PopoverPopup side="bottom" align="end" className="w-[268px] p-2">
                          <div className="flex flex-col gap-1.5">
                            <Input
                              value={hostSearch}
                              onChange={(e) => setHostSearch(e.target.value)}
                              placeholder={t('workflow.picker.searchPlaceholder')}
                              className="h-7 text-[11.5px]"
                            />
                            <div className="flex max-h-[200px] flex-col gap-0.5 overflow-y-auto">
                              <button
                                type="button"
                                onClick={() => {
                                  onUpdateNode({ hostId: '' });
                                  setHostPopoverOpen(false);
                                }}
                                className="flex w-full cursor-pointer items-center justify-between rounded px-2 py-1.5 text-left text-[11.5px] hover:bg-[var(--rh-bg-subtle)]"
                              >
                                <span>
                                  {tFallback(
                                    locale,
                                    'workflow.stepModal.followPlaybook',
                                    '跟随流程默认主机',
                                    'Follow playbook hosts',
                                  )}
                                </span>
                                {!node.hostId && <CheckIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />}
                              </button>
                              {filteredPopoverHosts.map((h) => (
                                <button
                                  key={h.id}
                                  type="button"
                                  data-testid={`step-modal-inline-host-${h.id}`}
                                  onClick={() => {
                                    onUpdateNode({ hostId: h.id });
                                    setHostPopoverOpen(false);
                                  }}
                                  className="flex w-full cursor-pointer items-center justify-between gap-2 rounded px-2 py-1.5 text-left text-[11.5px] hover:bg-[var(--rh-bg-subtle)]"
                                >
                                  <span className="min-w-0 flex-1 truncate font-medium">{h.name}</span>
                                  <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                                    {stripCjkInMono(h.host)}
                                  </span>
                                  {node.hostId === h.id && (
                                    <CheckIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                                  )}
                                </button>
                              ))}
                            </div>
                          </div>
                        </PopoverPopup>
                      </Popover>
                    )}
                  </div>
                )}
              </>
            ) : (
              <div className="flex w-full items-center justify-between gap-2">
                <span className="flex items-center gap-1.5 text-[var(--rh-text-muted)]">
                  {targetKind === 'local' ? (
                    <LaptopIcon className="h-3.5 w-3.5 text-[var(--rh-warning)]" />
                  ) : targetKind === 'connector' ? (
                    <GlobeIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                  ) : targetKind === 'ai' ? (
                    <BotIcon className="h-3.5 w-3.5 text-[var(--rh-agent-text)]" />
                  ) : (
                    <WorkflowIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
                  )}
                  <span>
                    {tFallback(locale, 'workflow.stepModal.execLocation', '执行位置', 'Execution location')}
                  </span>
                </span>
                <span className="font-medium text-[var(--rh-text-primary)]">
                  {targetKind === 'local'
                    ? isZh
                      ? '本机网卡沙箱（不走远端 SSH）'
                      : 'Local NIC sandbox (no remote SSH)'
                    : targetKind === 'connector'
                      ? isZh
                        ? '本机直连外部 HTTP 接口'
                        : 'Direct local HTTP API request'
                      : targetKind === 'ai'
                        ? isZh
                          ? 'RouteHelm AI 推理引擎（读取上游脱敏上下文）'
                          : 'RouteHelm AI reasoning (reads scrubbed upstream outputs)'
                        : isZh
                          ? '流程控制器'
                          : 'Playbook controller'}
                </span>
              </div>
            )}
          </div>

          {/* 2. Step Body (Plain-language form / AI Judge / 4-Tab Custom Action) */}
          {renderStepBody()}

          {/* 2A. Wave 26: Step 5 Pre-Flight Checks & Explicit 3-Choice Probe Hub Remediation */}
          {showPreFlightCard && (
            <div
              data-testid="step-modal-preflight-card"
              className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3 text-[12px]"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 font-semibold text-[var(--rh-text-primary)]">
                  <ActivityIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                  <span>{t('workflow.preflight.title')}</span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  {skipProbeEnabled ? (
                    <>
                      <Badge
                        variant="primary"
                        className="text-[10px]"
                        data-testid="step-modal-probe-skip-badge"
                      >
                        {t('workflow.preflight.skipEnabledBadge')}
                      </Badge>
                      {!readOnly && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          data-testid="step-modal-probe-clear-skip-btn"
                          onClick={() => handleToggleSkipProbe(false)}
                        >
                          {t('workflow.preflight.clearSkipBtn')}
                        </Button>
                      )}
                    </>
                  ) : (
                    <Badge
                      variant={
                        overallPreFlightStatus === 'ready'
                          ? 'success'
                          : overallPreFlightStatus === 'blocked'
                            ? 'danger'
                            : 'warning'
                      }
                      className="text-[10px]"
                      data-testid="step-modal-preflight-status-badge"
                    >
                      {overallPreFlightStatus === 'ready'
                        ? t('workflow.preflight.ready')
                        : overallPreFlightStatus === 'blocked'
                          ? t('workflow.preflight.blocked')
                          : t('workflow.preflight.warn')}
                    </Badge>
                  )}
                </div>
              </div>

              {fallbackReadyNotice && (
                <Alert
                  variant="success"
                  className="py-1.5 text-[11.5px]"
                  data-testid="step-modal-fallback-ready-notice"
                >
                  <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0" />
                  <span>{t('workflow.preflight.fallbackReadyNotice')}</span>
                </Alert>
              )}

              {serverPreFlightChecks.length > 0 && (
                <div className="flex flex-col gap-1.5" data-testid="step-modal-preflight-server-group">
                  <div className="text-[11px] font-medium text-[var(--rh-text-muted)]">
                    {t('workflow.preflight.serverGroup')}
                  </div>
                  <div className="flex flex-col gap-1.5">
                    {serverPreFlightChecks.map(renderPreFlightCheckRow)}
                  </div>
                </div>
              )}

              {targetPreFlightChecks.length > 0 && (
                <div className="flex flex-col gap-1.5" data-testid="step-modal-preflight-target-group">
                  <div className="text-[11px] font-medium text-[var(--rh-text-muted)]">
                    {t('workflow.preflight.targetGroup')}
                  </div>
                  <div className="flex flex-col gap-1.5">
                    {targetPreFlightChecks.map(renderPreFlightCheckRow)}
                  </div>
                </div>
              )}

              {probeHubUnready && !skipProbeEnabled && (
                <div
                  data-testid="step-modal-probe-unready-actions"
                  className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/35 p-2.5 text-[11.5px]"
                >
                  <div className="flex items-start gap-1.5 font-semibold text-[var(--rh-text-primary)]">
                    <AlertTriangleIcon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
                    <span>{t('workflow.preflight.unreadyBannerTitle')}</span>
                  </div>
                  <p className="m-0 leading-relaxed text-[11px] text-[var(--rh-text-secondary)]">
                    {t('workflow.preflight.unreadyBannerDesc')}
                  </p>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {onOpenProbeHubSettings && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="step-modal-probe-goto-settings-btn"
                        onClick={() => {
                          onOpenChange(false);
                          onOpenProbeHubSettings();
                        }}
                      >
                        <SettingsIcon className="h-3 w-3" />
                        <span>{t('workflow.preflight.gotoHubSettingsBtn')}</span>
                      </Button>
                    )}
                    {fallbackEligible && candidateFallbackHostId && onInitFallbackProbeHub && !readOnly && (
                      <Button
                        type="button"
                        size="xs"
                        variant="primary"
                        disabled={Boolean(initFallbackHubBusy || localFallbackBusy)}
                        data-testid="step-modal-probe-init-fallback-btn"
                        onClick={() => {
                          setFallbackError('');
                          setFallbackConfirmOpen(true);
                        }}
                      >
                        {initFallbackHubBusy || localFallbackBusy ? (
                          <Loader2Icon className="h-3 w-3 animate-spin motion-reduce:animate-none" />
                        ) : (
                          <ServerIcon className="h-3 w-3" />
                        )}
                        <span>{t('workflow.preflight.initFallbackHubBtn')}</span>
                      </Button>
                    )}
                    {!readOnly && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="step-modal-probe-skip-btn"
                        onClick={() => handleToggleSkipProbe(true)}
                      >
                        <SkipForwardIcon className="h-3 w-3" />
                        <span>{t('workflow.preflight.skipAndTagBtn')}</span>
                      </Button>
                    )}
                  </div>
                </div>
              )}
            </div>
          )}

          {/* 2B. Wave 26: Optional Stop-Loss Gate Bar (ONLY on Step 2 IP Quality or Step 4 NIC Speedtest) */}
          {isStopLossEligibleStep &&
            (hasFollowingStopLossGate || (!readOnly && Boolean(onAttachStopLossGate))) && (
              <div
                data-testid="step-modal-stoploss-bar"
                className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-2 text-[11.5px]"
              >
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <div className="flex items-center gap-1.5 font-medium text-[var(--rh-text-primary)]">
                    <ShieldCheckIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                    <span>{t('workflow.stoploss.title')}</span>
                  </div>
                  <p className="m-0 text-[11px] leading-snug text-[var(--rh-text-muted)]">
                    {t('workflow.stoploss.desc')}
                  </p>
                </div>
                <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                  {hasFollowingStopLossGate ? (
                    <Badge
                      variant="success"
                      className="text-[10px]"
                      data-testid="step-modal-stoploss-attached-badge"
                    >
                      {t('workflow.stoploss.attachedBadge')}
                    </Badge>
                  ) : (
                    onAttachStopLossGate &&
                    !readOnly && (
                      <>
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          data-testid="step-modal-attach-ai-stoploss-btn"
                          onClick={() => onAttachStopLossGate(node.id, 'ai_stop_early')}
                        >
                          <BotIcon className="h-3 w-3" />
                          <span className="whitespace-nowrap">{t('workflow.stoploss.attachAiBtn')}</span>
                        </Button>
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          data-testid="step-modal-attach-manual-stoploss-btn"
                          onClick={() => onAttachStopLossGate(node.id, 'manual_pause')}
                        >
                          <ShieldAlertIcon className="h-3 w-3" />
                          <span className="whitespace-nowrap">
                            {t('workflow.stoploss.attachManualBtn')}
                          </span>
                        </Button>
                      </>
                    )
                  )}
                </div>
              </div>
            )}

          {/* 3. One-Row Failure Policy */}
          <div
            className="flex flex-wrap items-center justify-between gap-3 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 px-3 py-2 text-[12px]"
            data-testid="step-modal-failure-policy"
          >
            <div className="flex items-center gap-2">
              <span className="shrink-0 whitespace-nowrap text-[var(--rh-text-secondary)]">
                {tFallback(locale, 'workflow.stepModal.onFailLabel', '出错时处理', 'On failure')}
              </span>
              <Select
                value={onFailValue}
                disabled={readOnly}
                onValueChange={(v) => {
                  if (v === 'stop' || v === 'continue') {
                    updatePolicy({ onFail: v });
                  }
                }}
              >
                <SelectTrigger
                  aria-label={tFallback(locale, 'workflow.stepModal.onFailLabel', '出错时处理', 'On failure')}
                  data-testid="step-modal-onfail-select"
                  className="h-7 w-auto min-w-[144px] text-[11.5px]"
                >
                  <SelectValue>
                    {onFailValue === 'continue'
                      ? tFallback(locale, 'workflow.stepModal.onFailContinue', '记录错误并跳过继续', 'Log & continue')
                      : tFallback(locale, 'workflow.stepModal.onFailStop', '出错即停止（默认）', 'Stop immediately (default)')}
                  </SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="stop">
                    {tFallback(locale, 'workflow.stepModal.onFailStop', '出错即停止（默认）', 'Stop immediately (default)')}
                  </SelectItem>
                  <SelectItem value="continue">
                    {tFallback(locale, 'workflow.stepModal.onFailContinue', '记录错误并跳过继续', 'Log & continue')}
                  </SelectItem>
                </SelectPopup>
              </Select>
            </div>
            <div className="flex items-center gap-2">
              <span className="shrink-0 whitespace-nowrap text-[var(--rh-text-secondary)]">
                {tFallback(locale, 'workflow.stepModal.retriesLabel', '自动重试', 'Auto-retry')}
              </span>
              <Select
                value={retriesValue}
                disabled={readOnly}
                onValueChange={(v) => {
                  if (v !== null) {
                    updatePolicy({ retries: Number(v) });
                  }
                }}
              >
                <SelectTrigger
                  aria-label={tFallback(locale, 'workflow.stepModal.retriesLabel', '自动重试', 'Auto-retry')}
                  data-testid="step-modal-retries-select"
                  className="h-7 w-auto min-w-[92px] text-[11.5px]"
                >
                  <SelectValue>
                    {isZh ? `${retriesValue} 次` : `${retriesValue}x`}
                  </SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  {['0', '1', '2', '3'].map((n) => (
                    <SelectItem key={n} value={n}>
                      {isZh ? `${n} 次` : `${n}x`}
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </div>
          </div>

          {/* 4. Transparent "What This Step Will Do" Preview (Raw Command COLLAPSED by Default!) */}
          <div
            className="overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40"
            data-testid="step-modal-preview-card"
          >
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[11.5px]">
              <span className="flex items-center gap-1.5 font-medium text-[var(--rh-text-primary)]">
                <Code2Icon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                <span>
                  {tFallback(
                    locale,
                    'workflow.stepModal.previewTitle',
                    '实际将会做什么（透明核对）',
                    'What This Step Will Do',
                  )}
                </span>
                {isPlanLoading && (
                  <Loader2Icon className="h-3 w-3 animate-spin text-[var(--rh-text-muted)] motion-reduce:animate-none" />
                )}
              </span>

              <div className="flex flex-wrap items-center gap-2">
                {resolvedHosts.length > 1 && activeSampleHost && (
                  <Select value={activeSampleHost.id} onValueChange={(v) => v && handleSampleHostChange(v)}>
                    <SelectTrigger
                      aria-label={tFallback(locale, 'workflow.stepModal.samplePreview', '预览示例主机', 'Preview sample host')}
                      data-testid="step-modal-sample-host-select"
                      className="h-6 w-auto min-w-[140px] max-w-[210px] text-[11px]"
                    >
                      <SelectValue>
                        {isZh
                          ? `示例：${activeSampleHost.name}`
                          : `Sample: ${activeSampleHost.name}`}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      {resolvedHosts.map((h) => (
                        <SelectItem key={h.id} value={h.id}>
                          {h.name} ({h.address})
                        </SelectItem>
                      ))}
                    </SelectPopup>
                  </Select>
                )}

                <button
                  type="button"
                  data-testid="step-modal-toggle-raw-cmd"
                  aria-expanded={showRawCmd}
                  onClick={() => setShowRawCmd((v) => !v)}
                  className="inline-flex cursor-pointer items-center gap-1 text-[11.5px] font-medium text-[var(--rh-brand-text)] hover:underline"
                >
                  {showRawCmd ? (
                    <>
                      <EyeOffIcon className="h-3.5 w-3.5" />
                      <span>
                        {tFallback(locale, 'workflow.stepModal.hideRawCmd', '收起底层命令', 'Hide raw command')}
                      </span>
                    </>
                  ) : (
                    <>
                      <EyeIcon className="h-3.5 w-3.5" />
                      <span>
                        {tFallback(locale, 'workflow.stepModal.viewRawCmd', '查看底层真实命令', 'View raw command')}
                      </span>
                    </>
                  )}
                </button>
              </div>
            </div>

            <div className="flex flex-col gap-2.5 p-3 text-[12px]">
              <p className="m-0 leading-relaxed text-[var(--rh-text-primary)]" data-testid="step-modal-plain-summary">
                {plainSummary}
              </p>

              {showRawCmd && (
                <div className="flex flex-col gap-1.5" data-testid="step-modal-raw-cmd-panel">
                  {activePlan?.targetPath && (
                    <div className="flex items-center gap-1.5 text-[11px] text-[var(--rh-text-secondary)]">
                      <span>{isZh ? '目标路径:' : 'Target path:'}</span>
                      <span
                        className={cn(
                          'break-all',
                          isPureAscii(activePlan.targetPath) && 'mono',
                        )}
                      >
                        {activePlan.targetPath}
                      </span>
                    </div>
                  )}
                  {activePlan?.httpMethod && activePlan?.httpUrl && (
                    <div className="flex items-center gap-1.5 text-[11px]">
                      <Badge variant="primary" className="mono text-[10px]">
                        {stripCjkInMono(activePlan.httpMethod)}
                      </Badge>
                      <span
                        className={cn(
                          'truncate text-[var(--rh-text-secondary)]',
                          isPureAscii(activePlan.httpUrl) && 'mono',
                        )}
                      >
                        {activePlan.httpUrl}
                      </span>
                    </div>
                  )}
                  {exactContent ? (
                    isPureAscii(exactContent) ? (
                      <CodeBlock
                        code={exactContent}
                        className="max-h-[200px] overflow-auto text-[11px]"
                        data-testid="step-modal-raw-cmd-code"
                      />
                    ) : (
                      <div
                        data-testid="step-modal-raw-cmd-code"
                        className="max-h-[200px] overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] px-3 py-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words text-[var(--rh-term-fg)]"
                        style={{ fontFamily: 'var(--rh-font-sans)' }}
                      >
                        {exactContent}
                      </div>
                    )
                  ) : (
                    <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-3 py-2 text-[11px] text-[var(--rh-text-muted)]">
                      {isZh ? '（暂无底层命令预览，请先填写上方参数或生成命令）' : '(No raw command preview yet — fill fields or generate a command above)'}
                    </div>
                  )}
                </div>
              )}
            </div>
          </div>
        </div>

        {/* Footer: Risk Note on Left | Test Step + Done on Right */}
        <DialogFooter className="justify-between">
          <div className="flex min-w-0 items-center gap-1.5 text-[11px] text-[var(--rh-text-muted)]">
            <TerminalIcon className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">{riskNote}</span>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {onTestStep && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                data-testid="step-modal-test-btn"
                onClick={() => {
                  const targetHost = node.hostId || activeSampleHost?.id || undefined;
                  onOpenChange(false);
                  void onTestStep(node, { targetHostId: targetHost });
                }}
              >
                <PlayIcon className="h-3.5 w-3.5" />
                <span>
                  {tFallback(locale, 'workflow.stepModal.testStepBtn', '试跑这一步', 'Test This Step')}
                </span>
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              variant="primary"
              data-testid="step-modal-done-btn"
              onClick={() => onOpenChange(false)}
            >
              {tFallback(locale, 'workflow.stepModal.doneBtn', '完成', 'Done')}
            </Button>
          </div>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
    <ConfirmDialog
      open={fallbackConfirmOpen}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) setFallbackError('');
        setFallbackConfirmOpen(nextOpen);
      }}
      title={t('workflow.preflight.initFallbackConfirmTitle')}
      description={translate(locale, 'workflow.preflight.initFallbackConfirmDesc', {
        host: fallbackHostName,
      })}
      confirmLabel={t('workflow.preflight.initFallbackConfirmBtn')}
      cancelLabel={t('core.confirm.cancel')}
      confirmVariant="primary"
      busy={Boolean(initFallbackHubBusy || localFallbackBusy)}
      error={fallbackError || null}
      testId="step-modal-fallback-hub-confirm"
      onConfirm={handleConfirmInitFallbackHub}
    />
    </>
  );
}
