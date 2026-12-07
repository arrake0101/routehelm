import {
  ActivityIcon,
  AlertCircleIcon,
  ArrowUpRightIcon,
  BookOpenIcon,
  CheckCircle2Icon,
  ChevronDownIcon,
  ChevronRightIcon,
  CompassIcon,
  FileTextIcon,
  GlobeIcon,
  LayersIcon,
  Loader2Icon,
  LockIcon,
  NetworkIcon,
  PencilIcon,
  PlayIcon,
  PlugIcon,
  RadioIcon,
  SendIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  SparklesIcon,
  TerminalIcon,
  WorkflowIcon,
} from 'lucide-react';
import type * as React from 'react';
import { createContext, memo, useContext, useEffect, useRef, useState } from 'react';
import {
  Badge,
  Button,
  CodeBlock,
  StepsTimeline,
  StepsTimelineContent,
  StepsTimelineHeader,
  StepsTimelineItem,
  type StepStatus,
  TextShimmer,
  Tool,
  ToolContent,
  ToolHeader,
  type ToolContainerStatus,
  cn,
} from '@/components/ui';
import type { UIMessagePart } from '@/lib/agent-types';
import { resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';

export interface AgentWorkflowCardActions {
  onReviewWorkflowDraft?: (workflowId: string) => void;
  onOpenWorkflowRun?: (workflowId: string, runId: string) => void;
}

export const AgentWorkflowCardContext = createContext<AgentWorkflowCardActions>({});

export interface ToolTraceCollapsibleProps {
  toolCalls: UIMessagePart[];
  toolResults: UIMessagePart[];
  locale: string;
  isOlderTurn: boolean;
  isStreaming?: boolean;
  onReviewWorkflowDraft?: (workflowId: string) => void;
  onOpenWorkflowRun?: (workflowId: string, runId: string) => void;
}

const FRIENDLY_TOOL_KEYS: Record<string, string> = {
  sub_overview_read: 'core.agent.trace.tool.sub_overview_read',
  sub_preview_compile: 'core.agent.trace.tool.sub_preview_compile',
  sub_source_manage: 'core.agent.trace.tool.sub_source_manage',
  sub_node_manage: 'core.agent.trace.tool.sub_node_manage',
  sub_routing_save: 'core.agent.trace.tool.sub_routing_save',
  sub_profile_publish: 'core.agent.trace.tool.sub_profile_publish',
  sub_route_test: 'core.agent.trace.tool.sub_route_test',
  probe_telemetry_read: 'core.agent.trace.tool.probe_telemetry_read',
  probe_hub_manage: 'core.agent.trace.tool.probe_hub_manage',
  vps_direct_nic_probe: 'core.agent.trace.tool.vps_direct_nic_probe',
  workflow_save: 'core.agent.trace.tool.workflow_save',
  workflow_update: 'core.agent.trace.tool.workflow_update',
  workflow_distill_from_chat: 'core.agent.trace.tool.workflow_distill_from_chat',
  workflow_run: 'core.agent.trace.tool.workflow_run',
  workflow_test_step: 'core.agent.trace.tool.workflow_test_step',
  workflow_preview_plan: 'core.agent.trace.tool.workflow_preview_plan',
  custom_node_manage: 'core.agent.trace.tool.custom_node_manage',
  terminal_snippet_manage: 'core.agent.trace.tool.terminal_snippet_manage',
  sftp_chmod: 'core.agent.trace.tool.sftp_chmod',
  flow_list: 'core.agent.trace.tool.flow_list',
  flow_inspect: 'core.agent.trace.tool.flow_inspect',
  flow_upsert: 'core.agent.trace.tool.flow_upsert',
  flow_run: 'core.agent.trace.tool.flow_run',
  flow_runs_read: 'core.agent.trace.tool.flow_runs_read',
  speedtest_run: 'core.agent.trace.tool.speedtest_run',
  speedtest_logs_read: 'core.agent.trace.tool.speedtest_logs_read',
  route_trace_run: 'core.agent.trace.tool.route_trace_run',
};

const FRIENDLY_TOOL_FALLBACKS: Record<string, { zh: string; en: string }> = {
  workflow_update: { zh: '更新流程定义', en: 'Update Playbook' },
  workflow_distill_from_chat: { zh: '从对话固化流程', en: 'Distill Chat to Playbook' },
  workflow_run: { zh: '运行自动化流程', en: 'Run Playbook' },
  flow_list: { zh: '列出自动化流程', en: 'List Flows' },
  flow_inspect: { zh: '查看流程目录与脚本', en: 'Inspect Flow Folder' },
  flow_upsert: { zh: '编辑本地流程草案', en: 'Upsert Flow Draft' },
  flow_run: { zh: '运行自动化流程', en: 'Run Flow' },
  flow_runs_read: { zh: '查询流程运行记录', en: 'Read Flow Runs' },
  speedtest_run: { zh: '节点单飞基准测速', en: 'Run Node Speedtest' },
  speedtest_logs_read: { zh: '读取测速历史与晚高峰衰减日志', en: 'Read Speedtest Logs & Evening Drop' },
  route_trace_run: { zh: '去回程真实路由轨迹探测', en: 'Run Real Route Trajectory Trace' },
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
      out = out.replaceAll(`{${k}}`, String(v));
    }
  }
  return out;
}

function resolveFriendlyToolLabel(toolName: string | undefined, locale: string): string {
  const name = (toolName || '').trim();
  const key = FRIENDLY_TOOL_KEYS[name];
  if (!key) return '';
  const resolved = translate(locale, key);
  if (resolved !== key) return resolved;
  const fb = FRIENDLY_TOOL_FALLBACKS[name];
  if (!fb) return '';
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh') ? fb.zh : fb.en;
}

function asRecord(val: unknown): Record<string, unknown> | null {
  return val && typeof val === 'object' && !Array.isArray(val) ? (val as Record<string, unknown>) : null;
}

function findToolResult(
  toolResults: UIMessagePart[],
  toolCallId?: string,
): UIMessagePart | undefined {
  if (!toolCallId) return undefined;
  return toolResults.find((r) => r.toolCallId === toolCallId);
}

function resolveToolCallStatus(call: UIMessagePart, res?: UIMessagePart): 'running' | 'ok' | 'error' {
  if (call.status === 'error' || res?.status === 'error') return 'error';
  if (call.status === 'ok' || res) return 'ok';
  return 'running';
}

function toStepStatus(status: 'running' | 'ok' | 'error'): StepStatus {
  if (status === 'ok') return 'completed';
  if (status === 'error') return 'error';
  return 'running';
}

function strField(rec: Record<string, unknown> | null, ...keys: string[]): string {
  if (!rec) return '';
  for (const key of keys) {
    const val = rec[key];
    if (typeof val === 'string' && val.trim()) return val.trim();
  }
  return '';
}

function numField(rec: Record<string, unknown> | null, ...keys: string[]): number | null {
  if (!rec) return null;
  for (const key of keys) {
    const val = rec[key];
    if (typeof val === 'number' && Number.isFinite(val)) return val;
  }
  return null;
}

function extractArgPreview(call: UIMessagePart): string {
  const args = asRecord(call.args);
  if (!args) return '';
  const name = (call.toolName || '').trim();

  if (name === 'ui_nav') {
    const route = strField(args, 'route');
    const tab = strField(args, 'tab');
    const hostId = strField(args, 'hostId');
    return [route, tab, hostId].filter(Boolean).join(' / ');
  }
  if (name === 'doc_fetch') {
    return strField(args, 'url');
  }
  if (name === 'connector_http_call') {
    const method = strField(args, 'method').toUpperCase();
    const target = strField(args, 'url', 'path');
    return [method, target].filter(Boolean).join(' ');
  }
  if (name === 'connector_register' || name === 'connector_update_endpoints') {
    return strField(args, 'connectorId', 'name', 'baseUrl');
  }
  if (name === 'read_skill' || name === 'connector_save_skill') {
    return strField(args, 'slug');
  }
  if (name === 'sftp_read' || name === 'sftp_write') {
    return strField(args, 'remotePath', 'path');
  }
  if (name === 'logs_search') {
    return strField(args, 'query', 'source');
  }
  if (name === 'ssh_exec') {
    return strField(args, 'command');
  }
  if (name === 'probe_hub_manage') {
    const action = strField(args, 'action');
    const target = strField(args, 'mode', 'cfWorkerName', 'fallbackHostId', 'hostId');
    return [action, target].filter(Boolean).join(' · ');
  }
  if (name === 'probe_telemetry_read') {
    return strField(args, 'hostId');
  }
  if (name === 'vps_direct_nic_probe') {
    const hostId = strField(args, 'hostId');
    const nic = strField(args, 'preferredNic', 'nicName', 'interface');
    return [hostId, nic].filter(Boolean).join(' · ');
  }
  if (
    name === 'sub_source_manage' ||
    name === 'sub_node_manage' ||
    name === 'sub_routing_save' ||
    name === 'sub_profile_publish'
  ) {
    const action = strField(args, 'action');
    const target = strField(args, 'profileId', 'sourceId', 'nodeId', 'id', 'tier', 'hostId');
    return [action, target].filter(Boolean).join(' · ');
  }
  if (name === 'sub_preview_compile') {
    const profileId = strField(args, 'profileId');
    const fmt = strField(args, 'targetFormat');
    return [profileId, fmt].filter(Boolean).join(' · ');
  }
  if (name === 'sub_route_test') {
    const qType = strField(args, 'queryType');
    const target = strField(args, 'target');
    return [qType, target].filter(Boolean).join(' · ');
  }
  if (name === 'terminal_snippet_manage') {
    const action = strField(args, 'action');
    const target = strField(args, 'label', 'id', 'command');
    return [action, target].filter(Boolean).join(' · ');
  }
  if (name === 'sftp_chmod') {
    const modeOctal = strField(args, 'modeOctal', 'mode');
    const remotePath = strField(args, 'remotePath', 'path');
    const hostId = strField(args, 'hostId');
    return [modeOctal, remotePath, hostId].filter(Boolean).join(' · ');
  }
  if (name === 'workflow_test_step') {
    const nodeRec = asRecord(args.node);
    const nodeLabel = strField(nodeRec, 'label', 'id') || strField(args, 'nodeId');
    const hostId = strField(args, 'targetHostId', 'hostId');
    return [nodeLabel, hostId].filter(Boolean).join(' · ');
  }
  if (name === 'workflow_preview_plan') {
    const wfRec = asRecord(args.workflow);
    const wfTarget = strField(args, 'workflowId') || strField(wfRec, 'name', 'id');
    const nodeId = strField(args, 'nodeId');
    return [wfTarget, nodeId].filter(Boolean).join(' · ');
  }
  if (name === 'workflow_save' || name === 'custom_node_manage') {
    const action = strField(args, 'action');
    const target = strField(args, 'name', 'workflowId', 'templateId', 'id');
    return [action, target].filter(Boolean).join(' · ');
  }
  if (name === 'workflow_update') {
    const target = strField(args, 'name', 'workflowId', 'id');
    const summary = strField(args, 'summary', 'changeSummary');
    return [target, summary].filter(Boolean).join(' · ');
  }
  if (name === 'workflow_distill_from_chat') {
    const target = strField(args, 'name', 'sessionId');
    return target;
  }
  if (name === 'workflow_run') {
    const target = strField(args, 'workflowId', 'name');
    const mode = strField(args, 'mode');
    return [target, mode].filter(Boolean).join(' · ');
  }
  if (name === 'flow_inspect') {
    return strField(args, 'slug', 'id');
  }
  if (name === 'flow_upsert') {
    const slug = strField(args, 'slug', 'id');
    const detail = args.undo === true ? 'undo' : strField(args, 'name');
    return [slug, detail].filter(Boolean).join(' · ');
  }
  if (name === 'flow_run') {
    const slug = strField(args, 'slug', 'id');
    const step = strField(args, 'onlyStepId', 'startFromStepId');
    return [slug, step].filter(Boolean).join(' · ');
  }
  if (name === 'flow_runs_read') {
    const runId = strField(args, 'runId');
    const slug = strField(args, 'slug');
    return [runId, slug].filter(Boolean).join(' · ');
  }
  for (const key of ['hostId', 'name', 'host', 'target', 'url', 'title']) {
    const v = args[key];
    if (typeof v === 'string' && v.trim()) return v.trim();
  }
  return '';
}

function samePartsArray(a: UIMessagePart[], b: UIMessagePart[]): boolean {
  if (a === b) return true;
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i += 1) {
    const pa = a[i];
    const pb = b[i];
    if (
      pa !== pb &&
      (pa.toolCallId !== pb.toolCallId ||
        pa.toolName !== pb.toolName ||
        pa.status !== pb.status ||
        pa.durationMs !== pb.durationMs ||
        pa.result !== pb.result ||
        pa.args !== pb.args)
    ) {
      return false;
    }
  }
  return true;
}

function areToolTracePropsEqual(
  prev: ToolTraceCollapsibleProps,
  next: ToolTraceCollapsibleProps,
): boolean {
  return (
    prev.locale === next.locale &&
    prev.isOlderTurn === next.isOlderTurn &&
    prev.isStreaming === next.isStreaming &&
    prev.onReviewWorkflowDraft === next.onReviewWorkflowDraft &&
    prev.onOpenWorkflowRun === next.onOpenWorkflowRun &&
    samePartsArray(prev.toolCalls, next.toolCalls) &&
    samePartsArray(prev.toolResults, next.toolResults)
  );
}

interface DistilledDraftCardData {
  key: string;
  workflowId: string;
  workflowName: string;
  retainedStepCount: number;
  filteredNoiseCount: number;
  boundHosts: string[];
  steps: string[];
}

interface WorkflowDiffCardData {
  key: string;
  workflowId: string;
  name: string;
  trustInvalidated: boolean;
  diffs: string[];
  diffSummary: string;
  modifiedFiles?: string[];
  hasUndo?: boolean;
  isUndo?: boolean;
}

interface WorkflowRunCardData {
  key: string;
  workflowId: string;
  workflowName: string;
  runId: string;
  status: string;
  trustRequired: boolean;
  summary: string;
  hostCount: number | null;
  passedHosts: number | null;
  failedHosts: number | null;
}

/**
 * Compact default-collapsed tool execution bar + expandable vertical StepsTimeline,
 * built on authentic Route A `prompt-kit` `Tool` / `ToolHeader` / `ToolContent`.
 *
 * Wave 12/13/21/25 UX & perf contract (#227 / #252 / #398 / #506):
 * - ALWAYS starts collapsed (`open = false`) both while running and after finishing (zero drawer layout jump).
 * - While running: renders a single-line live status row (`agent-tool-live-row`) showing the exact active
 *   tool (bilingual friendly label + strict-ASCII `.mono` tool ID), step ratio `(i/N)`,
 *   spinner + `TextShimmer`, and live elapsed time.
 * - When settled: switches cleanly to a static green check (or red alert) + `已调用 N 个工具 · <tools> · <sec>s`.
 * - Wave 25: surfaces compact Draft Review (`workflow_distill_from_chat`), Live Sync Diff (`workflow_update`),
 *   and Run Result (`workflow_run`) cards directly below the collapsed trace so the two-way loop is 1-click!
 */
export const ToolTraceCollapsible = memo(function ToolTraceCollapsible({
  toolCalls,
  toolResults,
  locale,
  isOlderTurn,
  isStreaming = true,
  onReviewWorkflowDraft: propReviewDraft,
  onOpenWorkflowRun: propOpenRun,
}: ToolTraceCollapsibleProps): React.ReactElement {
  const ctxActions = useContext(AgentWorkflowCardContext);
  const onReviewWorkflowDraft = propReviewDraft ?? ctxActions.onReviewWorkflowDraft;
  const onOpenWorkflowRun = propOpenRun ?? ctxActions.onOpenWorkflowRun;
  let activeRunningIndex = -1;
  let errorCount = 0;
  for (let i = 0; i < toolCalls.length; i += 1) {
    const call = toolCalls[i];
    const res = findToolResult(toolResults, call.toolCallId);
    const st = resolveToolCallStatus(call, res);
    if (st === 'running') {
      activeRunningIndex = i;
    } else if (st === 'error') {
      errorCount += 1;
    }
  }

  const isActivelyRunning = !isOlderTurn && isStreaming && activeRunningIndex >= 0;

  const [open, setOpen] = useState<boolean>(false);
  const [expandedToolIds, setExpandedToolIds] = useState<Record<string, boolean>>({});
  const [liveElapsedMs, setLiveElapsedMs] = useState<number>(0);
  const runStartedAtRef = useRef<number | null>(null);

  useEffect(() => {
    if (!isActivelyRunning) {
      return;
    }
    if (runStartedAtRef.current === null) {
      runStartedAtRef.current = Date.now();
    }
    const timer = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return;
      if (runStartedAtRef.current === null) return;
      const elapsed = Date.now() - runStartedAtRef.current;
      if (elapsed >= 100) {
        setLiveElapsedMs(elapsed);
      }
    }, 500);
    return () => {
      window.clearInterval(timer);
    };
  }, [isActivelyRunning]);

  if (toolCalls.length === 0) return <></>;

  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const totalMs = toolCalls.reduce((acc, p) => {
    const res = findToolResult(toolResults, p.toolCallId);
    return acc + (p.durationMs ?? res?.durationMs ?? 0);
  }, 0);

  const activeCall = activeRunningIndex >= 0 ? toolCalls[activeRunningIndex] : toolCalls[toolCalls.length - 1];
  const activeToolName = stripCjkInMono(activeCall?.toolName || 'tool');
  const activeFriendlyName = resolveFriendlyToolLabel(activeCall?.toolName, locale);
  const activeStepNumber = activeRunningIndex >= 0 ? activeRunningIndex + 1 : toolCalls.length;
  const callingLabel = t('core.agent.trace.callingTool');

  const uniqueToolNames = Array.from(
    new Set(toolCalls.map((call) => stripCjkInMono(call.toolName || 'tool'))),
  );
  const allToolNamesAscii = uniqueToolNames.join(', ');

  let hasAnyFriendlyTool = false;
  const uniqueDisplayNames = Array.from(
    new Set(
      toolCalls.map((call) => {
        const friendly = resolveFriendlyToolLabel(call.toolName, locale);
        if (friendly) {
          hasAnyFriendlyTool = true;
          return friendly;
        }
        return stripCjkInMono(call.toolName || 'tool');
      }),
    ),
  );
  const calledToolsCompact =
    uniqueDisplayNames.length <= 2
      ? uniqueDisplayNames.join(', ')
      : `${uniqueDisplayNames.slice(0, 2).join(', ')} +${uniqueDisplayNames.length - 2}`;

  const settledSummaryLabel =
    errorCount > 0
      ? t('core.agent.trace.calledFailedSummary', { count: toolCalls.length, failed: errorCount })
      : t('core.agent.trace.calledSummary', { count: toolCalls.length });
  const effectiveRunningMs = Math.max(totalMs, liveElapsedMs);
  const runningElapsedLabel =
    effectiveRunningMs >= 100 ? `${(effectiveRunningMs / 1000).toFixed(1)}s` : '';
  const effectiveSettledMs = totalMs > 0 ? totalMs : liveElapsedMs;
  const settledDurationSec = (effectiveSettledMs / 1000).toFixed(1);

  const activeAriaTarget = activeFriendlyName
    ? `${activeFriendlyName} (${activeToolName})`
    : activeToolName;
  const triggerAriaLabel = isActivelyRunning
    ? toolCalls.length > 1
      ? `${callingLabel} ${activeAriaTarget} (${activeStepNumber}/${toolCalls.length})`
      : `${callingLabel} ${activeAriaTarget}`
    : `${settledSummaryLabel}: ${uniqueDisplayNames.join(', ')}`;

  const containerStatus: ToolContainerStatus = isActivelyRunning
    ? 'running'
    : errorCount > 0
      ? 'error'
      : 'completed';

  // Wave 25 inline visible workflow action cards (rendered directly below collapsed trace)
  const draftCards: DistilledDraftCardData[] = [];
  const diffCards: WorkflowDiffCardData[] = [];
  const runCards: WorkflowRunCardData[] = [];
  for (let i = 0; i < toolCalls.length; i += 1) {
    const call = toolCalls[i];
    const res = findToolResult(toolResults, call.toolCallId);
    if (!res || res.status === 'error') continue;
    const resRec = asRecord(res.result);
    if (!resRec) continue;
    const tName = (call.toolName || res.toolName || '').trim();
    const rowKey = call.toolCallId || `w25-${i}`;

    if (tName === 'workflow_distill_from_chat') {
      const wfId = strField(resRec, 'workflowId') || strField(asRecord(resRec.workflow), 'id');
      const wfName =
        strField(resRec, 'workflowName', 'name') || strField(asRecord(resRec.workflow), 'name');
      if (wfId || wfName) {
        const rawSteps = Array.isArray(resRec.steps) ? resRec.steps : [];
        const stepLabels = rawSteps
          .map((item) => {
            if (typeof item === 'string') return item.trim();
            const obj = asRecord(item);
            return strField(obj, 'label', 'title', 'name', 'type');
          })
          .filter(Boolean);
        const rawHosts = Array.isArray(resRec.boundHosts) ? resRec.boundHosts : [];
        const boundHosts = rawHosts
          .map((h) => {
            if (typeof h === 'string') return h.trim();
            const obj = asRecord(h);
            return strField(obj, 'name', 'id', 'address');
          })
          .filter(Boolean);
        draftCards.push({
          key: rowKey,
          workflowId: wfId,
          workflowName: wfName || wfId,
          retainedStepCount: numField(resRec, 'retainedStepCount') ?? stepLabels.length,
          filteredNoiseCount: numField(resRec, 'filteredNoiseCount') ?? 0,
          boundHosts,
          steps: stepLabels,
        });
      }
    } else if (tName === 'workflow_update' && strField(resRec, 'status') === 'updated') {
      const wfId = strField(resRec, 'workflowId');
      const wfName = strField(resRec, 'name', 'workflowName') || wfId;
      const diffs = Array.isArray(resRec.diffs)
        ? resRec.diffs.filter((d): d is string => typeof d === 'string' && d.trim().length > 0)
        : [];
      const diffSummary = strField(resRec, 'diffSummary');
      if (wfId || diffs.length > 0 || diffSummary) {
        diffCards.push({
          key: rowKey,
          workflowId: wfId,
          name: wfName,
          trustInvalidated: Boolean(resRec.trustInvalidated || resRec.isTrusted === false),
          diffs,
          diffSummary,
        });
      }
    } else if (tName === 'workflow_run') {
      const wfId = strField(resRec, 'workflowId') || strField(asRecord(call.args), 'workflowId');
      const wfName = strField(resRec, 'workflowName', 'name') || wfId;
      const runRec = asRecord(resRec.run);
      const runId = strField(resRec, 'runId') || strField(runRec, 'id');
      const statusStr = strField(resRec, 'status') || strField(runRec, 'status') || 'completed';
      const trustRequired = Boolean(resRec.trustRequired || statusStr === 'waiting_trust');
      const summary = strField(resRec, 'summary') || strField(runRec, 'summary');
      const hostCount = numField(resRec, 'hostCount');
      const passedHosts = numField(resRec, 'passedHosts');
      const failedHosts = numField(resRec, 'failedHosts');
      if (runId || trustRequired) {
        runCards.push({
          key: rowKey,
          workflowId: wfId,
          workflowName: wfName,
          runId,
          status: statusStr,
          trustRequired,
          summary,
          hostCount,
          passedHosts,
          failedHosts,
        });
      }
    } else if (tName === 'flow_upsert') {
      const argsRec = asRecord(call.args);
      const summaryRec = asRecord(resRec.summary) || asRecord(asRecord(resRec.detail)?.summary);
      const slug =
        strField(resRec, 'slug') ||
        strField(summaryRec, 'slug') ||
        strField(argsRec, 'slug', 'id');
      const name = strField(resRec, 'name') || strField(summaryRec, 'name') || slug;
      const isDistilled = Boolean(call.toolCallId?.startsWith('flow_distill_'));
      const rawFiles = Array.isArray(resRec.files)
        ? resRec.files
        : Array.isArray(asRecord(resRec.detail)?.files)
          ? (asRecord(resRec.detail)?.files as unknown[])
          : [];
      const filePaths = rawFiles
        .map((f) => {
          if (typeof f === 'string') return f.trim();
          return strField(asRecord(f), 'path');
        })
        .filter(Boolean);

      if (isDistilled && slug) {
        const stepCount = numField(resRec, 'stepCount') ?? numField(summaryRec, 'stepCount') ?? 0;
        draftCards.push({
          key: rowKey,
          workflowId: slug,
          workflowName: name,
          retainedStepCount: stepCount,
          filteredNoiseCount: 0,
          boundHosts: [],
          steps: filePaths,
        });
      } else if (slug) {
        const isUndo = Boolean(argsRec?.undo);
        const argFilesObj = asRecord(argsRec?.files);
        const touchedFiles: string[] = [];
        if (strField(argsRec, 'flowYaml')) touchedFiles.push('flow.yaml');
        if (argFilesObj) {
          for (const k of Object.keys(argFilesObj)) {
            if (k.trim() && !touchedFiles.includes(k.trim())) touchedFiles.push(k.trim());
          }
        }
        if (Array.isArray(argsRec?.deleteFiles)) {
          for (const d of argsRec.deleteFiles) {
            if (typeof d === 'string' && d.trim()) touchedFiles.push(`-${d.trim()}`);
          }
        }
        const finalFiles = touchedFiles.length > 0 ? touchedFiles : filePaths.slice(0, 6);
        const hasUndo = Boolean(summaryRec?.hasUndo ?? !isUndo);
        diffCards.push({
          key: rowKey,
          workflowId: slug,
          name,
          trustInvalidated: !isUndo && Boolean(summaryRec?.readOnly === false),
          diffs: [],
          diffSummary: strField(resRec, 'summary') || '',
          modifiedFiles: finalFiles,
          hasUndo,
          isUndo,
        });
      }
    } else if (tName === 'flow_run') {
      const statusStr = strField(resRec, 'status') || strField(asRecord(resRec.run), 'status') || '';
      const isWaitingHitl = statusStr === 'waiting_hitl' || Boolean(resRec.trustRequired);
      // When untrusted write-flow hits L2 HITL, HitlApprovalCard renders the full Line-Level Diff card directly;
      // only render the inline run result card when the flow actually executed!
      if (!isWaitingHitl) {
        const runRec = asRecord(resRec.run);
        const slug =
          strField(runRec, 'slug') ||
          strField(resRec, 'slug') ||
          strField(asRecord(call.args), 'slug', 'id');
        const flowName = strField(runRec, 'flowName') || strField(resRec, 'name') || slug;
        const runId = strField(runRec, 'id') || strField(resRec, 'runId');
        const summary = strField(runRec, 'summary') || strField(resRec, 'summary');
        const hostsMap = asRecord(resRec.hosts);
        let hostCount: number | null = numField(resRec, 'hostCount');
        let passedHosts: number | null = numField(resRec, 'passedHosts');
        let failedHosts: number | null = numField(resRec, 'failedHosts');
        if (hostsMap && hostCount === null) {
          const vals = Object.values(hostsMap);
          hostCount = vals.length;
          passedHosts = vals.filter((v) => {
            const st = strField(asRecord(v), 'status').toLowerCase();
            return st === 'ok' || st === 'passed' || st === 'succeeded' || st === 'completed';
          }).length;
          failedHosts = vals.filter((v) => {
            const st = strField(asRecord(v), 'status').toLowerCase();
            return st === 'failed' || st === 'error';
          }).length;
        }
        if (runId || slug) {
          runCards.push({
            key: rowKey,
            workflowId: slug,
            workflowName: flowName,
            runId,
            status: statusStr || 'completed',
            trustRequired: false,
            summary,
            hostCount,
            passedHosts,
            failedHosts,
          });
        }
      }
    }
  }

  return (
    <div className="flex min-w-0 max-w-full flex-col gap-1.5">
      <Tool
        open={open}
        onOpenChange={setOpen}
        status={containerStatus}
        data-testid="agent-tool-trace"
        data-running={isActivelyRunning ? 'true' : 'false'}
      >
      <ToolHeader
        showChevron={true}
        aria-label={triggerAriaLabel}
        data-testid="agent-tool-trace-trigger"
      >
        {isActivelyRunning ? (
          <span
            data-testid="agent-tool-live-row"
            className="flex w-full min-w-0 flex-1 items-center justify-between gap-2 overflow-hidden"
          >
            <span className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden">
              <Loader2Icon
                className="h-3.5 w-3.5 shrink-0 animate-spin motion-reduce:animate-none text-[var(--rh-brand-text)]"
                aria-hidden="true"
              />
              <TextShimmer active={true} className="shrink-0 font-medium">
                {callingLabel}
              </TextShimmer>
              {activeFriendlyName ? (
                <>
                  <TextShimmer
                    active={true}
                    className="min-w-0 truncate text-[11px] font-medium"
                  >
                    {activeFriendlyName}
                  </TextShimmer>
                  <span
                    className="mono max-w-[104px] shrink-0 truncate text-[10px] text-[var(--rh-text-muted)]"
                    title={activeToolName}
                  >
                    {activeToolName}
                  </span>
                </>
              ) : (
                <TextShimmer
                  active={true}
                  className="mono min-w-0 truncate text-[11px] font-semibold"
                >
                  {activeToolName}
                </TextShimmer>
              )}
              {toolCalls.length > 1 && (
                <span className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]">
                  ({activeStepNumber}/{toolCalls.length})
                </span>
              )}
            </span>
            {runningElapsedLabel && (
              <span
                className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]"
                data-testid="agent-tool-live-elapsed"
              >
                {runningElapsedLabel}
              </span>
            )}
          </span>
        ) : (
          <span
            data-testid="agent-tool-settled-row"
            className="flex w-full min-w-0 flex-1 items-center justify-between gap-2 overflow-hidden"
          >
            <span className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden">
              {errorCount > 0 ? (
                <AlertCircleIcon
                  className="h-3.5 w-3.5 shrink-0 text-[var(--rh-danger)]"
                  aria-hidden="true"
                />
              ) : (
                <CheckCircle2Icon
                  className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]"
                  aria-hidden="true"
                />
              )}
              <span className="shrink-0 font-medium text-[var(--rh-text-secondary)]">
                {settledSummaryLabel}
              </span>
              <span aria-hidden="true" className="shrink-0 text-[var(--rh-text-muted)]">
                ·
              </span>
              <span
                className={cn(
                  'min-w-0 flex-1 truncate text-[10.5px] text-[var(--rh-text-muted)]',
                  !hasAnyFriendlyTool && 'mono',
                )}
                title={allToolNamesAscii}
              >
                {calledToolsCompact}
              </span>
            </span>
            <span className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]">
              {settledDurationSec}s
            </span>
          </span>
        )}
      </ToolHeader>

      <ToolContent lazy={true} className="min-w-0 max-w-full px-2.5 py-2">
        <StepsTimeline data-testid="agent-tool-trace-steps">
          {toolCalls.map((call, idx) => {
            const res = findToolResult(toolResults, call.toolCallId);
            const status = resolveToolCallStatus(call, res);
            const stepDurationMs = call.durationMs ?? res?.durationMs ?? 0;
            const sec = (stepDurationMs / 1000).toFixed(1);
            const toolName = (call.toolName || 'tool').trim();
            const safeToolName = stripCjkInMono(toolName);
            const friendlyToolLabel = resolveFriendlyToolLabel(toolName, locale);
            const payloadJson = res?.result
              ? JSON.stringify(res.result, null, 2)
              : JSON.stringify(call.args ?? {}, null, 2);
            const hasPayload = Boolean(payloadJson && payloadJson !== '{}');
            const rowKey = call.toolCallId || `tool-${idx}`;
            const payloadOpen = Boolean(expandedToolIds[rowKey]);
            const resRec = asRecord(res?.result);
            const rawVaultHandle =
              (typeof resRec?.credRef === 'string' && resRec.credRef.trim()) ||
              (typeof resRec?.vaultRef === 'string' && resRec.vaultRef.trim()) ||
              '';
            const promotedFromEphemeral = Boolean(resRec?.promotedFromEphemeral && rawVaultHandle);
            const sourceEphemeralRef =
              typeof resRec?.sourceRef === 'string' && resRec.sourceRef.trim()
                ? resRec.sourceRef.trim()
                : 'vault://ephemeral/...';
            const createdCredRef =
              !promotedFromEphemeral &&
              rawVaultHandle &&
              (resRec?.status === 'created' ||
                resRec?.status === 'updated' ||
                resRec?.status === 'stored' ||
                resRec?.vaultStored === true)
                ? rawVaultHandle
                : '';
            const renamedTitle =
              resRec?.status === 'renamed' && typeof resRec.title === 'string' && resRec.title.trim()
                ? resRec.title.trim()
                : '';
            const docFetchedUrl =
              (toolName === 'doc_fetch' || typeof resRec?.resolvedUrl === 'string') &&
              typeof (resRec?.resolvedUrl || resRec?.url) === 'string'
                ? String(resRec?.resolvedUrl || resRec?.url).trim()
                : '';
            const docMatchCount = typeof resRec?.matchCount === 'number' ? resRec.matchCount : 0;
            const registeredConnName =
              resRec?.status === 'registered' && typeof resRec?.name === 'string'
                ? resRec.name.trim()
                : '';
            const registeredConnRef =
              resRec?.status === 'registered' && typeof resRec?.secretRef === 'string'
                ? resRec.secretRef.trim()
                : '';
            const httpStatusCode = typeof resRec?.statusCode === 'number' ? resRec.statusCode : null;
            const httpMethodStr =
              typeof resRec?.method === 'string' ? resRec.method.toUpperCase() : '';
            const interceptedCount =
              typeof resRec?.interceptedCount === 'number'
                ? resRec.interceptedCount
                : resRec?.interceptedSecrets && typeof resRec.interceptedSecrets === 'object'
                  ? Object.keys(resRec.interceptedSecrets as Record<string, unknown>).length
                  : 0;
            const savedSkillSlug =
              resRec?.status === 'saved' && typeof resRec?.slug === 'string'
                ? resRec.slug.trim()
                : '';
            const readSkillSlug =
              toolName === 'read_skill'
                ? String(resRec?.slug ?? call.args?.slug ?? '').trim()
                : '';

            // Wave 21 structured trace summaries (strict ASCII in .mono, zero plaintext secrets)
            const navRec = toolName === 'ui_nav' ? asRecord(resRec?.nav) ?? asRecord(call.args) : null;
            const uiNavSummary =
              toolName === 'ui_nav' && navRec
                ? [strField(navRec, 'route'), strField(navRec, 'tab'), strField(navRec, 'hostId', 'workflowId')]
                    .filter(Boolean)
                    .join(' / ')
                : '';

            const probeTelemetrySummary = (() => {
              if (toolName !== 'probe_telemetry_read' || !resRec) return '';
              const hubRec = asRecord(resRec.hubStatus) ?? asRecord(resRec.status);
              const frameRec = asRecord(resRec.telemetry) ?? asRecord(resRec.frame);
              const online = numField(hubRec ?? resRec, 'onlineHosts');
              const total = numField(hubRec ?? resRec, 'totalHosts');
              const backend = strField(hubRec ?? resRec, 'activeBackend', 'connectionState');
              const hostId = strField(frameRec ?? resRec, 'hostId');
              const parts: string[] = [];
              if (hostId) parts.push(hostId);
              if (online !== null && total !== null) parts.push(`${online}/${total}`);
              if (backend) parts.push(backend);
              if (parts.length === 0 && Array.isArray(resRec.frames)) {
                parts.push(`${resRec.frames.length} hosts`);
              }
              return parts.join(' | ');
            })();

            const probeHubSummary = (() => {
              if (toolName !== 'probe_hub_manage' || !resRec) return '';
              const actionStr = strField(resRec, 'action') || strField(asRecord(call.args), 'action');
              const stStr = strField(resRec, 'status');
              const inner = asRecord(resRec.result) ?? asRecord(resRec.hub);
              const backend = strField(inner, 'activeBackend', 'mode', 'workerUrl', 'activeEndpoint');
              return [actionStr, stStr, backend].filter(Boolean).join(' | ');
            })();

            const subCompileSummary = (() => {
              if (toolName !== 'sub_preview_compile' || !resRec) return '';
              const passed =
                resRec.ok === true ||
                resRec.strictGatePassed === true ||
                resRec.singBoxValid === true;
              const nodeCount = numField(resRec, 'nodeCount', 'totalNodes');
              const profileId = strField(resRec, 'profileId') || strField(asRecord(call.args), 'profileId');
              const targetFmt = strField(resRec, 'targetFormat') || strField(asRecord(call.args), 'targetFormat');
              return [
                profileId,
                targetFmt,
                passed ? 'PASS' : strField(resRec, 'status').toUpperCase() || 'CHECKED',
                nodeCount !== null ? `${nodeCount} nodes` : '',
              ]
                .filter(Boolean)
                .join(' | ');
            })();

            const subPublishSummary = (() => {
              if (toolName !== 'sub_profile_publish' || !resRec) return '';
              const actionStr = strField(resRec, 'action') || strField(asRecord(call.args), 'action');
              const stStr = strField(resRec, 'status');
              const inner = asRecord(resRec.result) ?? asRecord(resRec.profile);
              const pid = strField(resRec, 'profileId') || strField(inner, 'id', 'profileId') || strField(asRecord(call.args), 'profileId');
              const sha = strField(inner, 'sha256').slice(0, 12);
              return [actionStr, stStr, pid, sha ? `sha256:${sha}` : ''].filter(Boolean).join(' | ');
            })();

            const subGeneralSummary = (() => {
              if (
                (toolName !== 'sub_overview_read' &&
                  toolName !== 'sub_source_manage' &&
                  toolName !== 'sub_node_manage' &&
                  toolName !== 'sub_routing_save') ||
                !resRec
              ) {
                return '';
              }
              if (toolName === 'sub_overview_read') {
                const nodes = Array.isArray(resRec.nodes) ? resRec.nodes.length : numField(resRec, 'nodeCount');
                const sources = Array.isArray(resRec.sources) ? resRec.sources.length : numField(resRec, 'sourceCount');
                const profiles = Array.isArray(resRec.profiles) ? resRec.profiles.length : numField(resRec, 'profileCount');
                const parts: string[] = [];
                if (nodes !== null) parts.push(`${nodes} nodes`);
                if (sources !== null) parts.push(`${sources} sources`);
                if (profiles !== null) parts.push(`${profiles} profiles`);
                return parts.join(' | ');
              }
              const actionStr = strField(resRec, 'action') || strField(asRecord(call.args), 'action');
              const stStr = strField(resRec, 'status');
              const idStr = strField(resRec, 'sourceId', 'nodeId', 'id');
              return [actionStr, stStr, idStr].filter(Boolean).join(' | ');
            })();

            const directNicSummary = (() => {
              if (toolName !== 'vps_direct_nic_probe' || !resRec) return '';
              const hostId = strField(resRec, 'hostId') || strField(asRecord(call.args), 'hostId');
              const nic = strField(resRec, 'nicName', 'interface', 'selectedNic');
              const rtt = numField(resRec, 'rttMs', 'latencyMs');
              const nicsLen = Array.isArray(resRec.nics) ? resRec.nics.length : null;
              const parts: string[] = [];
              if (hostId) parts.push(hostId);
              if (nic) parts.push(nic);
              if (rtt !== null) parts.push(`${Math.round(rtt)}ms`);
              if (nicsLen !== null && parts.length === 0) parts.push(`${nicsLen} NICs`);
              return parts.join(' | ');
            })();

            const workflowSavedInfo = (() => {
              if (toolName !== 'workflow_save' || !resRec) return null;
              const wfRec = asRecord(resRec.workflow);
              const wfName = strField(wfRec, 'name') || strField(asRecord(call.args), 'name');
              const wfId = strField(wfRec, 'id') || strField(resRec, 'workflowId') || strField(asRecord(call.args), 'workflowId');
              const actionStr = strField(resRec, 'action') || strField(resRec, 'status');
              if (!wfName && !wfId && !actionStr) return null;
              return { wfName, meta: [actionStr, wfId].filter(Boolean).join(' | ') };
            })();

            const customNodeSummary = (() => {
              if (toolName !== 'custom_node_manage' || !resRec) return '';
              const actionStr = strField(resRec, 'action') || strField(asRecord(call.args), 'action');
              const stStr = strField(resRec, 'status');
              const nodeRec = asRecord(resRec.customNode);
              const idStr = strField(resRec, 'id') || strField(nodeRec, 'id') || strField(asRecord(call.args), 'id');
              return [actionStr, stStr, idStr].filter(Boolean).join(' | ');
            })();

            // Wave 22 structured trace summaries
            const routeTestSummary = (() => {
              if (toolName !== 'sub_route_test' || !resRec) return '';
              const inner = asRecord(resRec.result) ?? resRec;
              const argsRec = asRecord(call.args);
              const target = strField(inner, 'target') || strField(argsRec, 'target');
              const layer = strField(inner, 'matchedLayer');
              const slot = strField(inner, 'targetSlot');
              const rule = strField(inner, 'matchedRule');
              const hit = layer && slot ? `${layer} -> ${slot}` : layer || slot;
              return [target, hit, rule].filter(Boolean).join(' | ');
            })();

            const snippetManageInfo = (() => {
              if (toolName !== 'terminal_snippet_manage' || !resRec) return null;
              const argsRec = asRecord(call.args);
              const actionStr = strField(resRec, 'action') || strField(argsRec, 'action');
              const stStr = strField(resRec, 'status');
              const labelStr = strField(resRec, 'label') || strField(argsRec, 'label');
              const idStr = strField(resRec, 'id', 'snippetId') || strField(argsRec, 'id');
              const count = Array.isArray(resRec.snippets)
                ? resRec.snippets.length
                : numField(resRec, 'count', 'total');
              const meta = [actionStr, stStr, idStr, count !== null ? `${count} snippets` : '']
                .filter(Boolean)
                .join(' | ');
              if (!labelStr && !meta) return null;
              return { label: labelStr, meta };
            })();

            const sftpChmodSummary = (() => {
              if (toolName !== 'sftp_chmod' || !resRec) return '';
              const argsRec = asRecord(call.args);
              const modeOctal = strField(resRec, 'modeOctal', 'mode') || strField(argsRec, 'modeOctal', 'mode');
              const remotePath = strField(resRec, 'remotePath', 'path') || strField(argsRec, 'remotePath', 'path');
              const hostId = strField(resRec, 'hostId') || strField(argsRec, 'hostId');
              const stStr = strField(resRec, 'status');
              return [modeOctal ? `chmod ${modeOctal}` : '', remotePath, hostId, stStr]
                .filter(Boolean)
                .join(' | ');
            })();

            // Wave 23 structured trace summary for workflow_test_step
            const workflowTestStepInfo = (() => {
              if (toolName !== 'workflow_test_step' || !resRec) return null;
              const argsRec = asRecord(call.args);
              const nodeArgRec = asRecord(argsRec?.node);
              const labelStr = strField(nodeArgRec, 'label');
              const nodeIdStr = strField(resRec, 'nodeId') || strField(nodeArgRec, 'id');
              const stStr = strField(resRec, 'status');
              const dur = numField(resRec, 'durationMs');
              const keysLen = Array.isArray(resRec.outputKeys) ? resRec.outputKeys.length : null;
              const meta = [
                nodeIdStr,
                stStr,
                keysLen !== null && keysLen > 0 ? `${keysLen} keys` : '',
                dur !== null && dur > 0 ? `${Math.round(dur)}ms` : '',
              ]
                .filter(Boolean)
                .join(' | ');
              if (!labelStr && !meta) return null;
              return { label: labelStr, meta, stepStatus: stStr };
            })();

            // Wave 24 structured trace summary for workflow_preview_plan
            const workflowPreviewPlanInfo = (() => {
              if (toolName !== 'workflow_preview_plan' || !resRec) return null;
              const argsRec = asRecord(call.args);
              const singlePlan = asRecord(resRec.plan) ?? (strField(resRec, 'exactContentKind') ? resRec : null);
              const plansMap = asRecord(resRec.plans);
              if (singlePlan) {
                const summaryStr = strField(singlePlan, 'actionSummary');
                const nodeIdStr = strField(singlePlan, 'nodeId') || strField(argsRec, 'nodeId');
                const targetKind = strField(singlePlan, 'targetKind');
                const contentKind = strField(singlePlan, 'exactContentKind');
                const hostsArr = Array.isArray(singlePlan.resolvedHosts) ? singlePlan.resolvedHosts : [];
                const meta = [
                  nodeIdStr,
                  targetKind,
                  contentKind,
                  hostsArr.length > 0 ? `${hostsArr.length} host${hostsArr.length > 1 ? 's' : ''}` : '',
                ]
                  .filter(Boolean)
                  .join(' | ');
                if (!summaryStr && !meta) return null;
                return { summary: summaryStr, meta };
              }
              if (plansMap) {
                const keys = Object.keys(plansMap);
                const wfId = strField(resRec, 'workflowId') || strField(argsRec, 'workflowId');
                const meta = [wfId, `${keys.length} steps`].filter(Boolean).join(' | ');
                return { summary: '', meta };
              }
              const stepCount = numField(resRec, 'stepCount', 'count');
              const wfId = strField(resRec, 'workflowId') || strField(argsRec, 'workflowId');
              const meta = [wfId, stepCount !== null ? `${stepCount} steps` : '']
                .filter(Boolean)
                .join(' | ');
              if (!meta) return null;
              return { summary: '', meta };
            })();

            // Wave 25 structured trace summaries (workflow_update, workflow_distill_from_chat, workflow_run)
            const workflowUpdatedInfo = (() => {
              if (toolName !== 'workflow_update' || !resRec) return null;
              const wfName = strField(resRec, 'name', 'workflowName') || strField(asRecord(call.args), 'name');
              const wfId = strField(resRec, 'workflowId') || strField(asRecord(call.args), 'workflowId');
              const stepCount = numField(resRec, 'stepCount');
              const diffsCount = Array.isArray(resRec.diffs) ? resRec.diffs.length : null;
              const trustReset = Boolean(resRec.trustInvalidated || resRec.isTrusted === false);
              const meta = [
                wfId,
                stepCount !== null ? `${stepCount} steps` : '',
                diffsCount !== null && diffsCount > 0 ? `${diffsCount} diffs` : '',
                trustReset ? 'trust-reset' : '',
              ]
                .filter(Boolean)
                .join(' | ');
              if (!wfName && !meta) return null;
              return { name: wfName, meta };
            })();

            const workflowDistilledInfo = (() => {
              if (toolName !== 'workflow_distill_from_chat' || !resRec) return null;
              const wfName = strField(resRec, 'workflowName', 'name');
              const wfId = strField(resRec, 'workflowId');
              const kept = numField(resRec, 'retainedStepCount');
              const dropped = numField(resRec, 'filteredNoiseCount');
              const meta = [
                wfId,
                kept !== null ? `${kept} steps` : '',
                dropped !== null ? `${dropped} filtered` : '',
              ]
                .filter(Boolean)
                .join(' | ');
              if (!wfName && !meta) return null;
              return { name: wfName, meta };
            })();

            const workflowRunInfo = (() => {
              if (toolName !== 'workflow_run' || !resRec) return null;
              const wfName = strField(resRec, 'workflowName', 'name');
              const runId = strField(resRec, 'runId') || strField(asRecord(resRec.run), 'id');
              const runSt = strField(resRec, 'status') || strField(asRecord(resRec.run), 'status');
              const passed = numField(resRec, 'passedHosts');
              const total = numField(resRec, 'hostCount');
              const meta = [
                runId,
                runSt,
                passed !== null && total !== null && total > 0 ? `${passed}/${total} hosts` : '',
              ]
                .filter(Boolean)
                .join(' | ');
              if (!wfName && !meta) return null;
              return { name: wfName, meta, trustRequired: Boolean(resRec.trustRequired || runSt === 'waiting_trust') };
            })();

            // Wave 29 structured trace summaries for the 5 orthogonal Flow v2 tools
            const flowListInfo = (() => {
              if (toolName !== 'flow_list' || !resRec) return null;
              const flowsArr = Array.isArray(resRec.flows) ? resRec.flows : [];
              const count = numField(resRec, 'count') ?? flowsArr.length;
              const slugs = flowsArr
                .map((f) => strField(asRecord(f), 'slug') || strField(asRecord(asRecord(f)?.summary), 'slug'))
                .filter(Boolean)
                .slice(0, 4);
              const meta = [
                `${count} flows`,
                slugs.length > 0 ? slugs.join(', ') : '',
              ]
                .filter(Boolean)
                .join(' | ');
              return { meta };
            })();

            const flowInspectInfo = (() => {
              if (toolName !== 'flow_inspect' || !resRec) return null;
              const detRec = asRecord(resRec.detail) ?? resRec;
              const sumRec = asRecord(detRec.summary) ?? asRecord(resRec.summary);
              const slug = strField(sumRec, 'slug') || strField(asRecord(call.args), 'slug');
              const name = strField(sumRec, 'name') || strField(asRecord(detRec.spec), 'name');
              const stepCount = numField(sumRec, 'stepCount');
              const fileCount =
                numField(sumRec, 'fileCount') ??
                (Array.isArray(detRec.files) ? detRec.files.length : null);
              const meta = [
                slug,
                stepCount !== null ? `${stepCount} steps` : '',
                fileCount !== null ? `${fileCount} files` : '',
              ]
                .filter(Boolean)
                .join(' | ');
              if (!name && !meta) return null;
              return { name, meta };
            })();

            const flowUpsertInfo = (() => {
              if (toolName !== 'flow_upsert' || !resRec) return null;
              const argsRec = asRecord(call.args);
              const sumRec = asRecord(resRec.summary) ?? asRecord(asRecord(resRec.detail)?.summary);
              const slug = strField(resRec, 'slug') || strField(sumRec, 'slug') || strField(argsRec, 'slug');
              const name = strField(resRec, 'name') || strField(sumRec, 'name');
              const isUndo = Boolean(argsRec?.undo);
              const isDistill = Boolean(call.toolCallId?.startsWith('flow_distill_'));
              const stepCount = numField(resRec, 'stepCount') ?? numField(sumRec, 'stepCount');
              const meta = [
                slug,
                isUndo ? 'undo' : isDistill ? 'distilled' : 'saved',
                stepCount !== null ? `${stepCount} steps` : '',
              ]
                .filter(Boolean)
                .join(' | ');
              if (!name && !meta) return null;
              return { name, meta, isUndo, isDistill };
            })();

            const flowRunInfo = (() => {
              if (toolName !== 'flow_run' || !resRec) return null;
              const runRec = asRecord(resRec.run);
              const slug =
                strField(runRec, 'slug') ||
                strField(resRec, 'slug') ||
                strField(asRecord(call.args), 'slug');
              const name = strField(runRec, 'flowName') || strField(resRec, 'name');
              const runId = strField(runRec, 'id') || strField(resRec, 'runId');
              const st = strField(resRec, 'status') || strField(runRec, 'status');
              const trustRequired = Boolean(resRec.trustRequired || st === 'waiting_hitl');
              const meta = [
                slug,
                runId,
                trustRequired ? 'trust-review' : st,
              ]
                .filter(Boolean)
                .join(' | ');
              if (!name && !meta) return null;
              return { name, meta, trustRequired };
            })();

            const flowRunsReadInfo = (() => {
              if (toolName !== 'flow_runs_read' || !resRec) return null;
              const runRec = asRecord(resRec.run);
              if (runRec) {
                const runId = strField(runRec, 'id');
                const slug = strField(runRec, 'slug');
                const st = strField(runRec, 'status');
                const meta = [slug, runId, st].filter(Boolean).join(' | ');
                return meta ? { meta } : null;
              }
              const slug = strField(resRec, 'slug') || strField(asRecord(call.args), 'slug');
              const runsArr = Array.isArray(resRec.runs) ? resRec.runs : [];
              const count = numField(resRec, 'count') ?? runsArr.length;
              const meta = [slug, `${count} runs`].filter(Boolean).join(' | ');
              return { meta };
            })();

            const errorText =
              status === 'error'
                ? (typeof resRec?.error === 'string' && resRec.error.trim()) ||
                  (typeof resRec?.message === 'string' && resRec.message.trim()) ||
                  (typeof res?.result === 'string' && res.result.trim()) ||
                  ''
                : '';

            const hasStructuredSummary = Boolean(
              promotedFromEphemeral ||
                createdCredRef ||
                docFetchedUrl ||
                registeredConnName ||
                httpStatusCode !== null ||
                savedSkillSlug ||
                readSkillSlug ||
                renamedTitle ||
                uiNavSummary ||
                probeTelemetrySummary ||
                probeHubSummary ||
                subCompileSummary ||
                subPublishSummary ||
                subGeneralSummary ||
                directNicSummary ||
                workflowSavedInfo ||
                workflowUpdatedInfo ||
                workflowDistilledInfo ||
                workflowRunInfo ||
                flowListInfo ||
                flowInspectInfo ||
                flowUpsertInfo ||
                flowRunInfo ||
                flowRunsReadInfo ||
                customNodeSummary ||
                routeTestSummary ||
                snippetManageInfo ||
                sftpChmodSummary ||
                workflowTestStepInfo ||
                workflowPreviewPlanInfo,
            );
            const argPreview =
              status === 'running' || !hasStructuredSummary ? extractArgPreview(call) : '';
            const hasDetails = Boolean(
              argPreview ||
                errorText ||
                hasStructuredSummary ||
                (hasPayload && payloadOpen),
            );
            const showStepShimmer = status === 'running' && isActivelyRunning;

            return (
              <StepsTimelineItem
                key={rowKey}
                status={toStepStatus(status)}
                isLast={idx === toolCalls.length - 1}
              >
                <StepsTimelineHeader>
                  <button
                    type="button"
                    disabled={!hasPayload}
                    aria-expanded={hasPayload ? payloadOpen : undefined}
                    aria-label={`${t('core.agent.trace.inspectPayload')} ${friendlyToolLabel || safeToolName}`}
                    data-testid={`agent-tool-row-${rowKey}`}
                    onClick={() => {
                      if (!hasPayload) return;
                      setExpandedToolIds((prev) => ({ ...prev, [rowKey]: !prev[rowKey] }));
                    }}
                    className={cn(
                      'flex w-full min-w-0 items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] px-1.5 py-0.5 text-left transition-colors',
                      hasPayload
                        ? 'cursor-pointer hover:bg-[var(--rh-bg-surface)]/80'
                        : 'cursor-default',
                    )}
                  >
                    <span className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden">
                      {friendlyToolLabel ? (
                        <>
                          {showStepShimmer ? (
                            <TextShimmer
                              active={true}
                              className="min-w-0 truncate text-[11px] font-medium"
                            >
                              {friendlyToolLabel}
                            </TextShimmer>
                          ) : (
                            <span
                              className={cn(
                                'min-w-0 truncate text-[11px] font-medium',
                                status === 'error'
                                  ? 'text-[var(--rh-danger)]'
                                  : 'text-[var(--rh-text-primary)]',
                              )}
                            >
                              {friendlyToolLabel}
                            </span>
                          )}
                          <span
                            className="mono max-w-[116px] shrink-0 truncate text-[10px] text-[var(--rh-text-muted)]"
                            title={safeToolName}
                          >
                            {safeToolName}
                          </span>
                        </>
                      ) : showStepShimmer ? (
                        <TextShimmer
                          active={true}
                          className="mono truncate text-[11px] font-medium"
                        >
                          {safeToolName}
                        </TextShimmer>
                      ) : (
                        <span
                          className={cn(
                            'mono truncate text-[11px] font-medium',
                            status === 'error'
                              ? 'text-[var(--rh-danger)]'
                              : 'text-[var(--rh-text-primary)]',
                          )}
                        >
                          {safeToolName}
                        </span>
                      )}
                    </span>
                    <span className="flex shrink-0 items-center gap-1">
                      {(stepDurationMs > 0 || status !== 'running') && (
                        <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                          {sec}s
                        </span>
                      )}
                      <Badge
                        variant={
                          status === 'error'
                            ? 'danger'
                            : status === 'ok'
                              ? 'success'
                              : 'primary'
                        }
                        className="mono px-1.5 py-0 text-[9.5px]"
                      >
                        {status.toUpperCase()}
                      </Badge>
                      {hasPayload &&
                        (payloadOpen ? (
                          <ChevronDownIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
                        ) : (
                          <ChevronRightIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
                        ))}
                    </span>
                  </button>
                </StepsTimelineHeader>

                {hasDetails && (
                  <StepsTimelineContent className="px-1.5">
                    {argPreview && (
                      <div
                        className="min-w-0 max-w-full break-all line-clamp-2 text-[10.5px] leading-[1.35] text-[var(--rh-text-muted)]"
                        title={argPreview}
                      >
                        {argPreview}
                      </div>
                    )}

                    {errorText && (
                      <div
                        className="min-w-0 max-w-full rounded-[var(--rh-radius-sm)] border border-[var(--rh-danger-border)]/70 bg-[var(--rh-danger-soft)]/70 px-2 py-1 text-[10.5px] leading-[1.4] whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-[var(--rh-danger)]"
                        data-testid={`agent-trace-error-${rowKey}`}
                      >
                        {errorText}
                      </div>
                    )}

                    {uiNavSummary && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-ui-nav-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <CompassIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.uiNavTarget')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(uiNavSummary)}
                        </span>
                      </div>
                    )}

                    {probeTelemetrySummary && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-probe-telemetry-row"
                      >
                        <Badge
                          variant="success"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <ActivityIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.telemetrySnapshot')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(probeTelemetrySummary)}
                        </span>
                      </div>
                    )}

                    {probeHubSummary && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-probe-hub-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <RadioIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.probeHubUpdated')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(probeHubSummary)}
                        </span>
                      </div>
                    )}

                    {subCompileSummary && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-sub-compile-row"
                      >
                        <Badge
                          variant="success"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.subCompiled')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(subCompileSummary)}
                        </span>
                      </div>
                    )}

                    {subPublishSummary && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-sub-publish-row"
                      >
                        <Badge
                          variant="success"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <SendIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.subPublished')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(subPublishSummary)}
                        </span>
                      </div>
                    )}

                    {subGeneralSummary && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-sub-update-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <LayersIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.subUpdated')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(subGeneralSummary)}
                        </span>
                      </div>
                    )}

                    {directNicSummary && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-direct-nic-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <NetworkIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.directNicProbed')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(directNicSummary)}
                        </span>
                      </div>
                    )}

                    {workflowSavedInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-workflow-saved-row"
                      >
                        <Badge
                          variant="success"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <WorkflowIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.workflowSaved')}</span>
                        </Badge>
                        {workflowSavedInfo.wfName && (
                          <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                            {workflowSavedInfo.wfName}
                          </span>
                        )}
                        {workflowSavedInfo.meta && (
                          <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(workflowSavedInfo.meta)}
                          </span>
                        )}
                      </div>
                    )}

                    {customNodeSummary && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-custom-node-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <SlidersHorizontalIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.customNodeUpdated')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(customNodeSummary)}
                        </span>
                      </div>
                    )}

                    {routeTestSummary && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-sub-route-test-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <CompassIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.routeSimulated')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(routeTestSummary)}
                        </span>
                      </div>
                    )}

                    {snippetManageInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-snippet-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <TerminalIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.snippetUpdated')}</span>
                        </Badge>
                        {snippetManageInfo.label && (
                          <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                            {snippetManageInfo.label}
                          </span>
                        )}
                        {snippetManageInfo.meta && (
                          <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(snippetManageInfo.meta)}
                          </span>
                        )}
                      </div>
                    )}

                    {sftpChmodSummary && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-sftp-chmod-row"
                      >
                        <Badge
                          variant={status === 'ok' ? 'success' : 'warning'}
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <LockIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.sftpChmod')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(sftpChmodSummary)}
                        </span>
                      </div>
                    )}

                    {workflowTestStepInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-workflow-test-step-row"
                      >
                        <Badge
                          variant={
                            workflowTestStepInfo.stepStatus === 'failed'
                              ? 'danger'
                              : workflowTestStepInfo.stepStatus === 'waiting_approval'
                                ? 'warning'
                                : 'success'
                          }
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <WorkflowIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.stepTested')}</span>
                        </Badge>
                        {workflowTestStepInfo.label && (
                          <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                            {workflowTestStepInfo.label}
                          </span>
                        )}
                        {workflowTestStepInfo.meta && (
                          <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(workflowTestStepInfo.meta)}
                          </span>
                        )}
                      </div>
                    )}

                    {workflowPreviewPlanInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-workflow-preview-plan-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <FileTextIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.planPreviewed')}</span>
                        </Badge>
                        {workflowPreviewPlanInfo.summary && (
                          <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                            {workflowPreviewPlanInfo.summary}
                          </span>
                        )}
                        {workflowPreviewPlanInfo.meta && (
                          <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(workflowPreviewPlanInfo.meta)}
                          </span>
                        )}
                      </div>
                    )}

                    {workflowUpdatedInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-workflow-updated-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <WorkflowIcon className="h-3 w-3 shrink-0" />
                          <span>
                            {tFallback(locale, 'core.agent.trace.workflowUpdated', '已同步流程', 'Playbook synced')}
                          </span>
                        </Badge>
                        {workflowUpdatedInfo.name && (
                          <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                            {workflowUpdatedInfo.name}
                          </span>
                        )}
                        {workflowUpdatedInfo.meta && (
                          <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(workflowUpdatedInfo.meta)}
                          </span>
                        )}
                      </div>
                    )}

                    {workflowDistilledInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-workflow-distilled-row"
                      >
                        <Badge
                          variant="agent"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <SparklesIcon className="h-3 w-3 shrink-0" />
                          <span>
                            {tFallback(locale, 'core.agent.trace.workflowDistilled', '已固化草稿', 'Draft distilled')}
                          </span>
                        </Badge>
                        {workflowDistilledInfo.name && (
                          <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                            {workflowDistilledInfo.name}
                          </span>
                        )}
                        {workflowDistilledInfo.meta && (
                          <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(workflowDistilledInfo.meta)}
                          </span>
                        )}
                      </div>
                    )}

                    {workflowRunInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-workflow-run-row"
                      >
                        <Badge
                          variant={workflowRunInfo.trustRequired ? 'warning' : 'success'}
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <PlayIcon className="h-3 w-3 shrink-0" />
                          <span>
                            {tFallback(locale, 'core.agent.trace.workflowRan', '流程执行', 'Playbook run')}
                          </span>
                        </Badge>
                        {workflowRunInfo.name && (
                          <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                            {workflowRunInfo.name}
                          </span>
                        )}
                        {workflowRunInfo.meta && (
                          <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(workflowRunInfo.meta)}
                          </span>
                        )}
                      </div>
                    )}

                    {flowListInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-flow-list-row"
                      >
                        <Badge
                          variant="neutral"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <WorkflowIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.tool.flow_list')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                          {stripCjkInMono(flowListInfo.meta)}
                        </span>
                      </div>
                    )}

                    {flowInspectInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-flow-inspect-row"
                      >
                        <Badge
                          variant="neutral"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <FileTextIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.tool.flow_inspect')}</span>
                        </Badge>
                        {flowInspectInfo.name && (
                          <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                            {flowInspectInfo.name}
                          </span>
                        )}
                        {flowInspectInfo.meta && (
                          <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(flowInspectInfo.meta)}
                          </span>
                        )}
                      </div>
                    )}

                    {flowUpsertInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-flow-upsert-row"
                      >
                        <Badge
                          variant={flowUpsertInfo.isDistill ? 'agent' : 'primary'}
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          {flowUpsertInfo.isDistill ? (
                            <SparklesIcon className="h-3 w-3 shrink-0" />
                          ) : (
                            <WorkflowIcon className="h-3 w-3 shrink-0" />
                          )}
                          <span>
                            {flowUpsertInfo.isUndo
                              ? t('agent.flow.undoAiEditBtn')
                              : flowUpsertInfo.isDistill
                                ? tFallback(locale, 'core.agent.trace.workflowDistilled', '已固化草稿', 'Draft distilled')
                                : t('core.agent.trace.tool.flow_upsert')}
                          </span>
                        </Badge>
                        {flowUpsertInfo.name && (
                          <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                            {flowUpsertInfo.name}
                          </span>
                        )}
                        {flowUpsertInfo.meta && (
                          <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(flowUpsertInfo.meta)}
                          </span>
                        )}
                      </div>
                    )}

                    {flowRunInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-flow-run-row"
                      >
                        <Badge
                          variant={flowRunInfo.trustRequired ? 'warning' : 'success'}
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <PlayIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.tool.flow_run')}</span>
                        </Badge>
                        {flowRunInfo.name && (
                          <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                            {flowRunInfo.name}
                          </span>
                        )}
                        {flowRunInfo.meta && (
                          <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(flowRunInfo.meta)}
                          </span>
                        )}
                      </div>
                    )}

                    {flowRunsReadInfo && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-flow-runs-read-row"
                      >
                        <Badge
                          variant="neutral"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <ActivityIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.tool.flow_runs_read')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                          {stripCjkInMono(flowRunsReadInfo.meta)}
                        </span>
                      </div>
                    )}

                    {promotedFromEphemeral && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-ephemeral-promoted-row"
                      >
                        <Badge
                          variant="success"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.ephemeralPromoted')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(`${sourceEphemeralRef} -> ${rawVaultHandle}`)}
                        </span>
                      </div>
                    )}

                    {createdCredRef && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-vault-created-row"
                      >
                        <Badge
                          variant="success"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.secret.badgeStored')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(createdCredRef)}
                        </span>
                      </div>
                    )}

                    {docFetchedUrl && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-doc-fetch-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <FileTextIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.docFetched')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(
                            docMatchCount > 0 ? `${docFetchedUrl} (${docMatchCount})` : docFetchedUrl,
                          )}
                        </span>
                      </div>
                    )}

                    {registeredConnName && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-connector-reg-row"
                      >
                        <Badge
                          variant="success"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <PlugIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.connectorRegistered')}</span>
                        </Badge>
                        <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                          {registeredConnName}
                        </span>
                        {registeredConnRef && (
                          <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(registeredConnRef)}
                          </span>
                        )}
                      </div>
                    )}

                    {httpStatusCode !== null && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-http-call-row"
                      >
                        <Badge
                          variant={httpStatusCode >= 200 && httpStatusCode < 300 ? 'success' : 'warning'}
                          className="mono max-w-full gap-1 whitespace-normal break-all text-[10px]"
                        >
                          <GlobeIcon className="h-3 w-3 shrink-0" />
                          <span>
                            {stripCjkInMono(
                              httpMethodStr ? `${httpMethodStr} ${httpStatusCode}` : `HTTP ${httpStatusCode}`,
                            )}
                          </span>
                        </Badge>
                        {interceptedCount > 0 && (
                          <Badge
                            variant="agent"
                            className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                            data-testid="agent-trace-ephemeral-badge"
                          >
                            <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                            <span>
                              {translate(locale, 'core.agent.trace.ephemeralIntercepted', {
                                count: interceptedCount,
                              })}
                            </span>
                          </Badge>
                        )}
                      </div>
                    )}

                    {savedSkillSlug && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-skill-saved-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <BookOpenIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.skillSaved')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(`skills/${savedSkillSlug}/SKILL.md`)}
                        </span>
                      </div>
                    )}

                    {readSkillSlug && !savedSkillSlug && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-skill-read-row"
                      >
                        <Badge
                          variant="neutral"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <BookOpenIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.skillRead')}</span>
                        </Badge>
                        <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(`skills/${readSkillSlug}/SKILL.md`)}
                        </span>
                      </div>
                    )}

                    {renamedTitle && (
                      <div
                        className="flex min-w-0 max-w-full flex-wrap items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                        data-testid="agent-trace-session-renamed-row"
                      >
                        <Badge
                          variant="primary"
                          className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                        >
                          <PencilIcon className="h-3 w-3 shrink-0" />
                          <span>{t('core.agent.trace.renamedTitle')}</span>
                        </Badge>
                        <span className="min-w-0 flex-1 break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                          {renamedTitle}
                        </span>
                      </div>
                    )}

                    {hasPayload && payloadOpen && (
                      <div className="min-w-0 max-w-full pt-0.5">
                        <CodeBlock
                          code={payloadJson}
                          className="max-h-[140px] max-w-full overflow-auto p-1.5 text-[10.5px]"
                        />
                      </div>
                    )}
                  </StepsTimelineContent>
                )}
              </StepsTimelineItem>
            );
          })}
        </StepsTimeline>
      </ToolContent>
    </Tool>

    {/* Wave 25 D7: Compact Draft Review Card (workflow_distill_from_chat) */}
    {draftCards.map((dc) => (
      <div
        key={`draft-${dc.key}`}
        data-testid="agent-workflow-draft-card"
        className="min-w-0 max-w-full overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-primary-border)] bg-[var(--rh-bg-surface)] text-[11.5px] shadow-[var(--rh-shadow-card)]"
      >
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-1.5 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-primary-soft)]/50 px-2.5 py-1.5">
          <span className="flex min-w-0 items-center gap-1.5 font-semibold text-[var(--rh-brand-text)]">
            <SparklesIcon className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">
              {tFallback(locale, 'core.agent.card.draftTitle', '流程草稿已生成 · 待审阅', 'Playbook Draft Ready · Pending Review')}
            </span>
          </span>
          <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
            {stripCjkInMono(`${dc.retainedStepCount} steps / -${dc.filteredNoiseCount} noise`)}
          </span>
        </div>
        <div className="flex flex-col gap-2 p-2.5">
          <div className="min-w-0 break-words font-semibold text-[var(--rh-text-primary)]">
            {dc.workflowName}
          </div>
          {dc.boundHosts.length > 0 && (
            <div className="min-w-0 truncate text-[10.5px] text-[var(--rh-text-muted)]">
              {dc.boundHosts.join(', ')}
            </div>
          )}
          {dc.steps.length > 0 && (
            <div className="flex flex-col gap-1">
              {dc.steps.slice(0, 4).map((st, idx) => (
                <div
                  key={`${dc.key}-s-${idx}`}
                  className="flex min-w-0 items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 px-2 py-1 text-[11px]"
                >
                  <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                    {idx + 1}.
                  </span>
                  <span className="min-w-0 flex-1 truncate text-[var(--rh-text-primary)]">
                    {st}
                  </span>
                </div>
              ))}
              {dc.steps.length > 4 && (
                <div className="mono px-1 text-[10px] text-[var(--rh-text-muted)]">
                  +{dc.steps.length - 4} more
                </div>
              )}
            </div>
          )}
          {dc.workflowId && (
            <div className="flex flex-wrap items-center justify-end gap-1.5 pt-0.5">
              <Button
                type="button"
                size="xs"
                variant="primary"
                data-testid="agent-workflow-draft-review-btn"
                onClick={() => onReviewWorkflowDraft?.(dc.workflowId)}
              >
                <span>
                  {tFallback(locale, 'core.agent.card.draftReviewBtn', '去流程页审阅与微调', 'Review in Playbooks')}
                </span>
                <ArrowUpRightIcon className="h-3 w-3 shrink-0" />
              </Button>
            </div>
          )}
        </div>
      </div>
    ))}

    {/* Wave 25/29: Compact Live Sync / Flow Upsert Card (workflow_update & flow_upsert) */}
    {diffCards.map((df) => (
      <div
        key={`diff-${df.key}`}
        data-testid="agent-workflow-diff-card"
        data-flow-slug={df.workflowId}
        className="flex min-w-0 max-w-full flex-col gap-1.5 overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-2.5 text-[11.5px]"
      >
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-1.5">
          <span className="flex min-w-0 items-center gap-1.5 font-medium text-[var(--rh-brand-text)]">
            <WorkflowIcon className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">
              {df.isUndo
                ? t('flow.undo.btn')
                : tFallback(locale, 'core.agent.card.diffTitle', '已实时同步至左侧流程', 'Synced live to Flow')}
            </span>
          </span>
          <div className="flex shrink-0 flex-wrap items-center gap-1">
            {df.hasUndo && !df.isUndo && (
              <Badge variant="neutral" className="shrink-0 text-[9.5px]">
                {t('agent.flow.undoAiEditBtn')}
              </Badge>
            )}
            {df.trustInvalidated && (
              <Badge variant="warning" className="shrink-0 text-[9.5px]">
                {tFallback(locale, 'core.agent.card.diffTrustReset', '信任指纹已重置', 'Trust reset')}
              </Badge>
            )}
          </div>
        </div>
        {df.name && df.workflowId && (
          <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-[11px]">
            <span className="min-w-0 truncate font-semibold text-[var(--rh-text-primary)]">
              {df.name}
            </span>
            <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
              {stripCjkInMono(df.workflowId)}
            </span>
          </div>
        )}
        {df.modifiedFiles && df.modifiedFiles.length > 0 && (
          <div
            className="flex min-w-0 flex-wrap gap-1"
            data-testid="agent-flow-upsert-files"
          >
            {df.modifiedFiles.slice(0, 6).map((fp) => (
              <Badge key={fp} variant="neutral" className="mono max-w-full break-all text-[10px]">
                {stripCjkInMono(fp)}
              </Badge>
            ))}
          </div>
        )}
        {df.diffs.length > 0 ? (
          <ul className="m-0 flex list-none flex-col gap-0.5 p-0 text-[11px] text-[var(--rh-text-secondary)]">
            {df.diffs.slice(0, 4).map((line, i) => (
              <li key={i} className="min-w-0 break-words">
                • {line}
              </li>
            ))}
          </ul>
        ) : (
          df.diffSummary && (
            <div className="min-w-0 break-words text-[11px] text-[var(--rh-text-secondary)]">
              {df.diffSummary}
            </div>
          )
        )}
        {df.workflowId && df.modifiedFiles !== undefined && (
          <div className="flex flex-wrap items-center justify-end gap-1.5 pt-0.5">
            <Button
              type="button"
              size="xs"
              variant="outline"
              data-testid="agent-flow-upsert-open-btn"
              onClick={() => onReviewWorkflowDraft?.(df.workflowId)}
            >
              <span>{t('agent.flow.openFlowBtn')}</span>
              <ArrowUpRightIcon className="h-3 w-3 shrink-0" />
            </Button>
          </div>
        )}
      </div>
    ))}

    {/* Wave 25 D7: Compact Workflow Run Result / Trust Required Card (workflow_run) */}
    {runCards.map((rc) => {
      const isFail =
        rc.status === 'failed' ||
        rc.status === 'aborted' ||
        (rc.failedHosts !== null && rc.failedHosts > 0);
      return (
        <div
          key={`run-${rc.key}`}
          data-testid="agent-workflow-run-card"
          className={cn(
            'flex min-w-0 max-w-full flex-col gap-1.5 overflow-hidden rounded-[var(--rh-radius-md)] border bg-[var(--rh-bg-surface)] p-2.5 text-[11.5px] shadow-[var(--rh-shadow-card)]',
            rc.trustRequired
              ? 'border-[var(--rh-warning-border)]'
              : isFail
                ? 'border-[var(--rh-danger-border)]'
                : 'border-[var(--rh-success-border)]',
          )}
        >
          <div className="flex min-w-0 items-center justify-between gap-2">
            <span className="flex min-w-0 items-center gap-1.5 font-semibold text-[var(--rh-text-primary)]">
              {rc.trustRequired ? (
                <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
              ) : isFail ? (
                <AlertCircleIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-danger)]" />
              ) : (
                <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" />
              )}
              <span className="truncate">{rc.workflowName}</span>
            </span>
            {rc.passedHosts !== null && rc.hostCount !== null && rc.hostCount > 0 && (
              <Badge variant={isFail ? 'warning' : 'success'} className="mono shrink-0 text-[10px]">
                {stripCjkInMono(`${rc.passedHosts}/${rc.hostCount}`)}
              </Badge>
            )}
          </div>
          {rc.trustRequired ? (
            <div className="min-w-0 break-words text-[11px] text-[var(--rh-warning)]">
              {tFallback(
                locale,
                'core.agent.card.runTrustRequired',
                '该流程包含写入操作且尚未信任，请先核对一次变更总览。',
                'This playbook has write steps and requires one-time trust review before auto-running.',
              )}
            </div>
          ) : (
            rc.summary && (
              <div className="min-w-0 break-words text-[11px] text-[var(--rh-text-secondary)]">
                {rc.summary}
              </div>
            )
          )}
          <div className="flex flex-wrap items-center justify-end gap-1.5 pt-0.5">
            {rc.trustRequired ? (
              rc.workflowId && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="agent-workflow-trust-open-btn"
                  onClick={() => onReviewWorkflowDraft?.(rc.workflowId)}
                >
                  <span>
                    {tFallback(locale, 'core.agent.card.runGoTrustBtn', '去流程页核对并信任', 'Review & Trust')}
                  </span>
                  <ArrowUpRightIcon className="h-3 w-3 shrink-0" />
                </Button>
              )
            ) : (
              rc.runId && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="agent-workflow-run-open-btn"
                  onClick={() => onOpenWorkflowRun?.(rc.workflowId, rc.runId)}
                >
                  <span>
                    {tFallback(locale, 'core.agent.card.runOpenExecBtn', '展开执行窗口', 'Open Execution Window')}
                  </span>
                  <ArrowUpRightIcon className="h-3 w-3 shrink-0" />
                </Button>
              )
            )}
          </div>
        </div>
      );
    })}
    </div>
  );
}, areToolTracePropsEqual);
