import { ArrowUpRightIcon, Loader2Icon } from 'lucide-react';
import type * as React from 'react';
import { memo, useContext, useEffect, useMemo, useRef, useState } from 'react';
import {
  RunbookStepStatusIcon,
  type RunbookStepVisualState,
} from '@/components/runbook/RunbookStepStatusIcon';
import { RunbookThroughputBars } from '@/components/runbook/RunbookThroughputBars';
import type { UIMessage, UIMessagePart } from '@/lib/agent-types';
import {
  FlowApi,
  LogsApi,
  type FlowRunResult,
  type FlowRunStepRecord,
  type FlowStepLogEvent,
  type HostRunResult,
} from '@/lib/bridge';
import { translate, translateWithFallback } from '@/lib/i18n';
import {
  extractChoiceOptions,
  extractChoiceProtocolRows,
  extractFailureDiagnosis,
  extractPriorStepsInfo,
  extractSpeedtestRows,
  extractStructuredKvRows,
  formatDurationCompact,
  isFlowStatusFailed,
  isFlowStatusPassed,
  isFlowStatusWaitingChoice,
  normalizeFlowStatus,
  sanitizeCommercialFlowText,
  toStrictAsciiMono,
} from '@/lib/runbook-utils';
import { AgentWorkflowCardContext } from './ToolTraceCollapsible';

export { toStrictAsciiMono } from '@/lib/runbook-utils';

const MAX_LIVE_LOG_CHARS = 12_000;

function asRecord(val: unknown): Record<string, unknown> | null {
  return val && typeof val === 'object' && !Array.isArray(val)
    ? (val as Record<string, unknown>)
    : null;
}

function strVal(rec: Record<string, unknown> | null, ...keys: string[]): string {
  if (!rec) return '';
  for (const k of keys) {
    const v = rec[k];
    if (typeof v === 'string' && v.trim()) return v.trim();
  }
  return '';
}

function numVal(rec: Record<string, unknown> | null, ...keys: string[]): number | null {
  if (!rec) return null;
  for (const k of keys) {
    const v = rec[k];
    if (typeof v === 'number' && Number.isFinite(v)) return v;
  }
  return null;
}

export function isHostCreatedInlinePart(call: UIMessagePart, res?: UIMessagePart): boolean {
  if (call.toolName !== 'vps_create_host') return false;
  if (!res || res.status === 'error' || call.status === 'error') return false;
  const r = asRecord(res.result);
  if (!r) return false;
  const status = strVal(r, 'status');
  const hostId = strVal(r, 'hostId', 'id');
  return status === 'created' && Boolean(hostId);
}

export function isRunbookSheetPart(call: UIMessagePart, res?: UIMessagePart): boolean {
  if (call.toolName !== 'flow_run') return false;
  const args = asRecord(call.args);
  const argSlug = strVal(args, 'slug', 'id');
  const rawRes = asRecord(res?.result);
  const unwrapped = asRecord(rawRes?.result) ?? rawRes;
  if (rawRes?.needsTrust === true || rawRes?.trustRequired === true) {
    return false;
  }
  const runRec = asRecord(unwrapped?.run);
  const slug = strVal(runRec, 'slug') || strVal(rawRes, 'slug') || argSlug;
  if (slug === 'vps-onboarding') {
    return true;
  }
  const hostsRec = asRecord(unwrapped?.hosts);
  if (hostsRec) {
    for (const hv of Object.values(hostsRec)) {
      const hr = asRecord(hv);
      if (hr && Array.isArray(hr.steps) && hr.steps.length > 0) {
        return true;
      }
    }
  }
  return false;
}

export function isRepairDiffCardPart(
  call: UIMessagePart,
  res?: UIMessagePart,
  hasRunbookInTurn = false,
): boolean {
  const callId = call.toolCallId || res?.toolCallId || '';
  if (callId.startsWith('flow_distill_')) return false;

  const args = asRecord(call.args);
  const resObj = asRecord(res?.result);
  if (args?.undo === true || resObj?.undo === true) return false;

  const name = (call.toolName || res?.toolName || '').trim();
  if (name === 'flow_repair' || name === 'runbook_repair' || name === 'auto_repair') {
    return true;
  }
  if (name !== 'flow_upsert') return false;

  const hasExplicitRepairFlag = Boolean(
    resObj?.repair === true ||
      args?.repair === true ||
      strVal(resObj, 'repairTitle') ||
      strVal(args, 'repairTitle'),
  );
  return hasRunbookInTurn || hasExplicitRepairFlag;
}

export interface PendingRunbookChoiceTarget {
  messageId: string;
  toolCallId: string;
  slug: string;
  runId: string;
  hostId: string;
  stepId: string;
}

export function findPendingRunbookChoice(
  messages: UIMessage[],
): PendingRunbookChoiceTarget | null {
  const latestAssistant = [...messages].reverse().find((m) => m.role === 'assistant');
  if (!latestAssistant) return null;

  const parts = Array.isArray(latestAssistant.parts) ? latestAssistant.parts : [];
  const resultsByCallId = new Map<string, UIMessagePart>();
  for (const p of parts) {
    if (p.type === 'tool-result' && p.toolCallId) {
      resultsByCallId.set(p.toolCallId, p);
    }
  }

  const candidates: Array<{ call: UIMessagePart; res?: UIMessagePart }> = [];
  const seen = new Set<string>();
  for (const p of parts) {
    if (p.type === 'tool-call') {
      const res = p.toolCallId ? resultsByCallId.get(p.toolCallId) : undefined;
      if (p.toolCallId) seen.add(p.toolCallId);
      candidates.push({ call: p, res });
    } else if (p.type === 'tool-result') {
      if (p.toolCallId && seen.has(p.toolCallId)) continue;
      candidates.push({
        call: {
          type: 'tool-call',
          toolCallId: p.toolCallId,
          toolName: p.toolName,
          status: p.status === 'error' ? 'error' : 'ok',
        },
        res: p,
      });
    }
  }

  for (let j = candidates.length - 1; j >= 0; j -= 1) {
    const { call, res } = candidates[j];
    if (!isRunbookSheetPart(call, res)) continue;
    const flowRes = unwrapFlowRunResult(res?.result);
    if (!flowRes?.hosts) continue;
    for (const hostRes of Object.values(flowRes.hosts)) {
      const waitingStep = (hostRes.steps ?? []).find((st) =>
        isFlowStatusWaitingChoice(st.status),
      );
      if (waitingStep) {
        const args = asRecord(call.args);
        return {
          messageId: latestAssistant.id,
          toolCallId: call.toolCallId || res?.toolCallId || '',
          slug: flowRes.run?.slug || strVal(args, 'slug', 'id') || 'vps-onboarding',
          runId: flowRes.run?.id || '',
          hostId: hostRes.hostId || '',
          stepId: waitingStep.stepId,
        };
      }
    }
  }
  return null;
}

const CHOICE_QUESTION_OR_HEDGE_RE =
  /[?？]|(?:吗|呢|么|是否|会不会|会覆盖|怎么样|如何|还是|或者|如果|假如|要是|请问|能否|可以吗)|\b(?:what|why|how|when|where|which|whether|will|would|should|could|can i|is it|does it|if|or)\b/i;

const REINSTALL_NEGATION_RE =
  /(?:不(?:要|用|想|必|需要)?|别|无需|免得|拒绝|先别)\s*(?:备份并重新部署|备份重装|重装|重新部署|覆盖部署|重新安装|覆盖)|\b(?:don'?t|dont|do\s+not|never|avoid|skip|no|not)\s+(?:re-?install|re-?provision|overwrite|clean\s+install|backup\s*(?:&|and)\s*re-?provision)\b/i;

const REUSE_NEGATION_RE =
  /(?:不(?:要|用|想|必|需要)?|别|无需|先别)\s*(?:直接测速|沿用|复用|保留现有)|\b(?:don'?t|dont|do\s+not|never|avoid|skip|no|not)\s+(?:reuse|keep\s+existing|benchmark\s+existing)\b/i;

const REUSE_INTENT_RE =
  /(?:直接测速|沿用|复用|保留现有|不改动|测速现有|\breuse\b|\bbenchmark\s+existing\b|\bkeep\s+existing\b)/i;

const REINSTALL_INTENT_RE =
  /(?:备份并重新部署|备份重装|重新部署|覆盖部署|重新安装|重装|\bre-?install\b|\bre-?provision\b|\bclean\s+install\b|\bbackup\s*(?:&|and)\s*re-?provision\b)/i;

export function parseRunbookChoiceReply(text: string): 'reuse' | 'reinstall' | null {
  const trimmed = text.trim();
  if (!trimmed || trimmed.length > 48 || /[\r\n]/.test(trimmed)) return null;
  if (CHOICE_QUESTION_OR_HEDGE_RE.test(trimmed)) return null;

  const negatesReinstall = REINSTALL_NEGATION_RE.test(trimmed);
  const negatesReuse = REUSE_NEGATION_RE.test(trimmed);
  const wantsReuse = !negatesReuse && REUSE_INTENT_RE.test(trimmed);
  const wantsReinstall = !negatesReinstall && REINSTALL_INTENT_RE.test(trimmed);

  // Ambiguous (both positive without negation) -> pass through to normal conversation
  if (wantsReuse && wantsReinstall) return null;
  if (wantsReuse) return 'reuse';
  if (wantsReinstall) return 'reinstall';
  return null;
}

export interface HostCreatedInlinePillProps {
  callPart: UIMessagePart;
  resultPart?: UIMessagePart;
  locale: string;
  onJumpToHost?: (hostId: string) => boolean | void;
}

export const HostCreatedInlinePill = memo(function HostCreatedInlinePill({
  callPart,
  resultPart,
  locale,
  onJumpToHost,
}: HostCreatedInlinePillProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const res = asRecord(resultPart?.result);
  const args = asRecord(callPart.args);
  const hostId = strVal(res, 'hostId', 'id');
  const rawName = strVal(res, 'name') || strVal(args, 'name') || hostId || 'Host';
  const name = sanitizeCommercialFlowText(rawName, locale) || rawName;
  const hostAddr = strVal(res, 'host') || strVal(args, 'host');
  const port = numVal(res, 'port') ?? numVal(args, 'port') ?? 22;
  const credRef = strVal(res, 'credRef');

  const endpointMono = hostAddr ? toStrictAsciiMono(`${hostAddr}:${port}`) : '';
  const credMono = credRef ? toStrictAsciiMono(credRef) : '';

  return (
    <div
      className="rh-host-onboarded-pill flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3.5 py-2.5 text-[13px]"
      data-testid={`agent-host-created-pill-${hostId || callPart.toolCallId || 'host'}`}
    >
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <RunbookStepStatusIcon state="passed" size={15} />
        <span className="font-normal text-[var(--rh-text-primary)]">
          {t('agent.hostCreated.badge')}
        </span>
        <span className="truncate text-[var(--rh-text-secondary)]">{name}</span>
        {endpointMono && (
          <span className="mono tnum text-[12px] text-[var(--rh-text-muted)]">{endpointMono}</span>
        )}
      </div>

      <div className="flex shrink-0 items-center gap-2.5">
        {credMono && (
          <span
            className="mono text-[12px] text-[var(--rh-text-muted)]"
            title={t('agent.hostCreated.vaultSealed')}
          >
            {credMono}
          </span>
        )}
        {hostId && onJumpToHost && (
          <button
            type="button"
            aria-label={`${t('agent.hostCreated.viewHostBtn')} ${name}`}
            data-testid={`agent-host-created-jump-${hostId}`}
            onClick={() => onJumpToHost(hostId)}
            className="inline-flex cursor-pointer items-center gap-1 rounded-md px-1.5 py-0.5 text-[12px] font-normal text-[var(--rh-text-secondary)] transition-colors hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
          >
            <span>{t('agent.hostCreated.viewHostBtn')}</span>
            <ArrowUpRightIcon className="h-3 w-3" aria-hidden="true" />
          </button>
        )}
      </div>
    </div>
  );
});

const CANONICAL_ONBOARDING_STEPS = [
  { id: '01-inspect', titleKey: 'agent.runbook.step.inspect', isLocal: false },
  { id: '02-ip-quality', titleKey: 'agent.runbook.step.ipQuality', isLocal: false },
  { id: '03-reconcile-singbox', titleKey: 'agent.runbook.step.reconcileSingbox', isLocal: false },
  { id: '04-speedtest', titleKey: 'agent.runbook.step.speedtest', isLocal: true },
] as const;

interface DerivedStepView {
  stepId: string;
  index: number;
  title: string;
  scope: string;
  status: 'pending' | 'running' | 'passed' | 'failed' | 'waiting_choice' | 'checkpoint' | 'skipped';
  warn: boolean;
  summary: string;
  durationMs: number;
  output: Record<string, unknown> | null;
  stepRec: FlowRunStepRecord | null;
  scriptText: string;
  logText: string;
}

function unwrapFlowRunResult(raw: unknown): FlowRunResult | null {
  const top = asRecord(raw);
  if (!top) return null;
  const inner = asRecord(top.result) ?? top;
  const run = asRecord(inner.run);
  const hosts = asRecord(inner.hosts);
  if (!run && !hosts) return null;
  return inner as unknown as FlowRunResult;
}

function extractRepairDiffText(
  args: Record<string, unknown> | null,
  resObj: Record<string, unknown> | null,
): string {
  const direct =
    strVal(resObj, 'diff', 'unifiedDiff', 'patch') ||
    strVal(args, 'diff', 'unifiedDiff', 'patch');
  if (direct) return direct;

  const changedFiles = Array.isArray(resObj?.changedFiles)
    ? resObj.changedFiles
    : Array.isArray(asRecord(resObj?.trustDiff)?.changedFiles)
      ? (asRecord(resObj?.trustDiff)?.changedFiles as unknown[])
      : [];
  if (changedFiles.length > 0) {
    const out: string[] = [];
    for (const entry of changedFiles) {
      const f = asRecord(entry);
      if (!f) continue;
      const p = strVal(f, 'path') || 'flow.yaml';
      out.push(`--- a/${p}`);
      out.push(`+++ b/${p}`);
      const lines = Array.isArray(f.lines) ? f.lines : [];
      for (const ln of lines) {
        const lRec = asRecord(ln);
        if (!lRec) continue;
        const kind = strVal(lRec, 'kind');
        const txt = typeof lRec.text === 'string' ? lRec.text : '';
        const prefix = kind === 'add' ? '+ ' : kind === 'remove' ? '- ' : '  ';
        out.push(`${prefix}${txt}`);
      }
    }
    if (out.length > 0) return out.join('\n');
  }

  const argFiles = asRecord(args?.files);
  if (argFiles && Object.keys(argFiles).length > 0) {
    const out: string[] = [];
    for (const [path, content] of Object.entries(argFiles)) {
      out.push(`+++ ${path}`);
      if (typeof content === 'string') {
        const lines = content.split(/\r?\n/).slice(0, 40);
        for (const line of lines) {
          out.push(`+ ${line}`);
        }
      }
    }
    return out.join('\n');
  }

  const argPatch = asRecord(args?.patch);
  if (argPatch) {
    return JSON.stringify(argPatch, null, 2);
  }
  if (resObj) {
    return JSON.stringify(resObj, null, 2);
  }
  return '';
}

export interface RepairDiffCardProps {
  callPart: UIMessagePart;
  resultPart?: UIMessagePart;
  locale: string;
}

export const RepairDiffCard = memo(function RepairDiffCard({
  callPart,
  resultPart,
  locale,
}: RepairDiffCardProps): React.ReactElement {
  const [open, setOpen] = useState(false);

  const args = asRecord(callPart.args);
  const resObj = asRecord(resultPart?.result);
  const summaryRec = asRecord(resObj?.summary);
  const id = callPart.toolCallId || resultPart?.toolCallId || 'repair';

  const status: 'running' | 'done' | 'failed' =
    callPart.status === 'error' || resultPart?.status === 'error'
      ? 'failed'
      : callPart.status === 'ok' || Boolean(resultPart)
        ? 'done'
        : 'running';

  const title = useMemo(() => {
    const explicit =
      strVal(resObj, 'repairTitle', 'title', 'summary') ||
      strVal(args, 'repairTitle', 'title', 'summary', 'description');
    if (explicit) return sanitizeCommercialFlowText(explicit, locale) || explicit;
    const filesObj = asRecord(args?.files);
    const fileKeys = filesObj ? Object.keys(filesObj) : [];
    const slug = strVal(args, 'slug') || strVal(summaryRec, 'slug');
    if (fileKeys.length > 0) {
      const target = fileKeys.slice(0, 2).join(', ');
      return translateWithFallback(
        locale,
        'agent.runbook.repairScriptTitle',
        '自动修复脚本：{{target}}',
        'Auto-repair script: {{target}}',
        { target },
      );
    }
    if (slug) {
      return translateWithFallback(
        locale,
        'agent.runbook.repairFlowTitle',
        '自动更新流程配置：{{slug}}',
        'Updated flow patch: {{slug}}',
        { slug },
      );
    }
    return translateWithFallback(
      locale,
      'agent.runbook.repairGenericTitle',
      '自动修复流程配置',
      'Auto-repair flow patch',
    );
  }, [args, resObj, summaryRec, locale]);

  const diffText = useMemo(() => extractRepairDiffText(args, resObj), [args, resObj]);
  const toggleLabel = open
    ? translateWithFallback(locale, 'flow.runbook.rescueHideDiff', '收起改动', 'Hide diff')
    : translateWithFallback(locale, 'flow.runbook.rescueShowDiff', '查看改动', 'View diff');

  const iconState: RunbookStepVisualState =
    status === 'running' ? 'running' : status === 'failed' ? 'failed' : 'passed';

  return (
    <div
      className="overflow-hidden rounded-xl border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]"
      data-testid={`agent-repair-card-${id}`}
      data-repair-status={status}
    >
      <button
        type="button"
        aria-expanded={open}
        aria-label={`${title} ${toggleLabel}`}
        data-testid={`agent-repair-toggle-${id}`}
        onClick={() => setOpen((v) => !v)}
        className="flex w-full cursor-pointer items-center justify-between gap-3 px-3.5 py-2.5 text-left text-[13px] transition-colors hover:bg-[var(--rh-bg-subtle)]"
      >
        <div className="flex min-w-0 items-center gap-2.5">
          <RunbookStepStatusIcon state={iconState} size={15} />
          <span className="truncate font-normal text-[var(--rh-text-primary)]">{title}</span>
        </div>
        <span className="shrink-0 text-[12px] text-[var(--rh-text-muted)]">{toggleLabel}</span>
      </button>

      {open && (
        <div
          className="border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-3"
          data-testid={`agent-repair-diff-${id}`}
        >
          <pre className="mono m-0 max-h-[220px] overflow-auto rounded-lg border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5 text-[12px] leading-[1.55] whitespace-pre-wrap break-all text-[var(--rh-text-muted)]">
            {toStrictAsciiMono(diffText || 'No diff details available')}
          </pre>
        </div>
      )}
    </div>
  );
});

export interface RunbookSheetCardProps {
  callPart: UIMessagePart;
  resultPart?: UIMessagePart;
  sessionId?: string;
  messageId?: string;
  locale: string;
  isStreaming?: boolean;
  onJumpToHost?: (hostId: string) => boolean | void;
  onOpenSubscriptions?: () => void;
  onOpenFlowRun?: (slug: string, runId: string) => void;
  onChoiceResolved?: (result: FlowRunResult) => void;
}

export const RunbookSheetCard = memo(function RunbookSheetCard({
  callPart,
  resultPart,
  sessionId,
  messageId,
  locale,
  isStreaming = false,
  onJumpToHost,
  onOpenSubscriptions,
  onOpenFlowRun: propOpenFlowRun,
  onChoiceResolved,
}: RunbookSheetCardProps): React.ReactElement {
  const ctxActions = useContext(AgentWorkflowCardContext);
  const onOpenFlowRun = propOpenFlowRun ?? ctxActions.onOpenWorkflowRun;
  const t = (k: string) => translate(locale, k);

  const [localResult, setLocalResult] = useState<FlowRunResult | null>(null);
  const [liveSteps, setLiveSteps] = useState<Record<string, Partial<FlowRunStepRecord>>>({});
  const [liveLogs, setLiveLogs] = useState<Record<string, string>>({});
  const [liveRunId, setLiveRunId] = useState<string>('');
  const [expandedSteps, setExpandedSteps] = useState<Record<string, boolean>>({});
  const [activeTabs, setActiveTabs] = useState<Record<string, 'result' | 'script' | 'terminal'>>(
    {},
  );
  const [expandedDiagDiff, setExpandedDiagDiff] = useState<Record<string, boolean>>({});
  const [resolvingChoice, setResolvingChoice] = useState<'' | 'reuse' | 'reinstall'>('');
  const resolvingRef = useRef(false);
  const [choiceError, setChoiceError] = useState<string>('');
  const [postCtaDone, setPostCtaDone] = useState(false);

  const args = asRecord(callPart.args);
  const initialFlowResult = useMemo(
    () => unwrapFlowRunResult(resultPart?.result),
    [resultPart?.result],
  );
  useEffect(() => {
    setLocalResult(null);
  }, [resultPart?.result]);
  const effectiveResult = localResult ?? initialFlowResult;

  const resolvedSlug =
    effectiveResult?.run?.slug || strVal(args, 'slug', 'id') || 'vps-onboarding';
  const resolvedRunId = effectiveResult?.run?.id || liveRunId;

  const primaryHostResult: HostRunResult | null = useMemo(() => {
    if (!effectiveResult?.hosts) return null;
    const entries = Object.values(effectiveResult.hosts);
    return entries.length > 0 ? entries[0] : null;
  }, [effectiveResult]);

  const targetHostId = useMemo(() => {
    if (primaryHostResult?.hostId) return primaryHostResult.hostId;
    const override = args?.hostIdsOverride ?? args?.hostIds;
    if (Array.isArray(override) && typeof override[0] === 'string') {
      return override[0];
    }
    return strVal(args, 'hostId');
  }, [primaryHostResult, args]);

  const isCallRunning =
    (callPart.status === 'running' || (!resultPart && isStreaming)) && !effectiveResult;
  const shouldSubscribeLive = isCallRunning || Boolean(resolvingChoice);

  useEffect(() => {
    if (!shouldSubscribeLive) return;
    const unsub = LogsApi.subscribe(
      (ev, data) => {
        const rec = asRecord(data);
        if (!rec) return;
        const evSlug = strVal(rec, 'slug');
        const evRunId = strVal(rec, 'runId');
        if (resolvedRunId && evRunId && evRunId !== resolvedRunId && !resolvingChoice) {
          return;
        }
        if (evSlug && evSlug !== resolvedSlug) {
          return;
        }
        if (ev === 'flow:run') {
          if (evRunId) setLiveRunId(evRunId);
        } else if (ev === 'flow:step') {
          const stepObj = asRecord(rec.step) ?? rec;
          const stepId = strVal(stepObj, 'stepId');
          if (!stepId) return;
          if (evRunId) setLiveRunId(evRunId);
          setLiveSteps((prev) => ({
            ...prev,
            [stepId]: {
              ...prev[stepId],
              stepId,
              status: strVal(stepObj, 'status') || prev[stepId]?.status || 'running',
              summary: strVal(stepObj, 'summary') || prev[stepId]?.summary || '',
              durationMs: numVal(stepObj, 'durationMs') ?? prev[stepId]?.durationMs ?? 0,
              output: asRecord(stepObj.output) ?? prev[stepId]?.output ?? null,
            },
          }));
        } else if (ev === 'flow:step_log') {
          const logEv = data as FlowStepLogEvent;
          if (!logEv.stepId) return;
          const chunk = logEv.chunk ?? (logEv.line ? `${logEv.line}\n` : '');
          if (!chunk) return;
          setLiveLogs((prev) => {
            const combined = `${prev[logEv.stepId] ?? ''}${chunk}`;
            return {
              ...prev,
              [logEv.stepId]:
                combined.length > MAX_LIVE_LOG_CHARS
                  ? combined.slice(-MAX_LIVE_LOG_CHARS)
                  : combined,
            };
          });
        }
      },
      { events: ['flow:run', 'flow:step', 'flow:step_log'] },
    );
    return unsub;
  }, [shouldSubscribeLive, resolvedRunId, resolvedSlug, resolvingChoice]);

  const steps: DerivedStepView[] = useMemo(() => {
    const { priorStepIds, priorStepRecords } = extractPriorStepsInfo(primaryHostResult);
    const priorSet = new Set(priorStepIds);
    const recordedMap = new Map<string, FlowRunStepRecord>();
    for (const st of priorStepRecords) {
      recordedMap.set(st.stepId, st);
    }
    for (const st of primaryHostResult?.steps ?? []) {
      recordedMap.set(st.stepId, st);
    }

    const localLabel = translateWithFallback(locale, 'flow.runbook.scopeLocal', '本机', 'Local');
    const allRecorded = [...priorStepRecords, ...(primaryHostResult?.steps ?? [])];
    const baseDefs: Array<{ id: string; title: string; scope: string }> =
      resolvedSlug === 'vps-onboarding'
        ? CANONICAL_ONBOARDING_STEPS.map((s) => ({
            id: s.id,
            title: translate(locale, s.titleKey),
            scope: s.isLocal ? localLabel : 'SSH',
          }))
        : [];

    for (const st of allRecorded) {
      if (!baseDefs.some((d) => d.id === st.stepId)) {
        baseDefs.push({
          id: st.stepId,
          title: sanitizeCommercialFlowText(st.stepId, locale) || st.stepId,
          scope: st.kind === 'app' || st.kind === 'local_script' ? localLabel : 'SSH',
        });
      }
    }

    return baseDefs.map((def, idx) => {
      const rec = recordedMap.get(def.id) ?? null;
      const live = liveSteps[def.id];
      const normStatus = normalizeFlowStatus(rec?.status || live?.status);
      let status: DerivedStepView['status'] = 'pending';
      if (normStatus === 'waiting_choice') {
        status = 'waiting_choice';
      } else if (normStatus === 'failed') {
        status = 'failed';
      } else if (normStatus === 'skipped') {
        status = 'skipped';
      } else if (normStatus === 'passed') {
        status = priorSet.has(def.id) ? 'checkpoint' : 'passed';
      } else if (normStatus === 'running') {
        status = 'running';
      } else if (priorSet.has(def.id)) {
        status = 'checkpoint';
      } else if (isCallRunning && idx === 0 && Object.keys(liveSteps).length === 0) {
        status = 'running';
      }

      const output = asRecord(rec?.output) ?? asRecord(live?.output) ?? null;
      const logText = rec?.logText || liveLogs[def.id] || strVal(output, 'log', 'logText');
      const scriptText = strVal(output, 'script', 'command');
      const rawSummary = rec?.summary || live?.summary || '';
      const summary = sanitizeCommercialFlowText(rawSummary, locale);
      const durationMs = rec?.durationMs ?? live?.durationMs ?? 0;
      const warn = Boolean(output?.rolledBack || output?.warn);

      return {
        stepId: def.id,
        index: idx + 1,
        title: def.title,
        scope: def.scope,
        status,
        warn,
        summary,
        durationMs,
        output,
        stepRec: rec,
        scriptText,
        logText,
      };
    });
  }, [primaryHostResult, liveSteps, liveLogs, resolvedSlug, isCallRunning, locale]);

  const overallStatus = useMemo(() => {
    if (resolvingChoice || isCallRunning || steps.some((s) => s.status === 'running')) {
      return 'running';
    }
    if (
      steps.some((s) => s.status === 'waiting_choice') ||
      isFlowStatusWaitingChoice(effectiveResult?.run?.status) ||
      isFlowStatusWaitingChoice(primaryHostResult?.status)
    ) {
      return 'waiting_choice';
    }
    if (
      isFlowStatusFailed(effectiveResult?.run?.status) ||
      isFlowStatusFailed(primaryHostResult?.status) ||
      steps.some((s) => s.status === 'failed')
    ) {
      return 'failed';
    }
    if (
      isFlowStatusPassed(effectiveResult?.run?.status) ||
      isFlowStatusPassed(primaryHostResult?.status) ||
      effectiveResult ||
      steps.some((s) => s.status === 'passed' || s.status === 'checkpoint')
    ) {
      return 'passed';
    }
    return 'pending';
  }, [resolvingChoice, isCallRunning, steps, effectiveResult, primaryHostResult]);

  const handleResolveChoice = async (choice: 'reuse' | 'reinstall', stepId?: string) => {
    if (resolvingRef.current || resolvingChoice) return;
    resolvingRef.current = true;
    setChoiceError('');
    setResolvingChoice(choice);
    try {
      const resp = await FlowApi.resolveFlowChoice({
        slug: resolvedSlug,
        runId: resolvedRunId,
        hostId: targetHostId || undefined,
        stepId: stepId || undefined,
        choice,
        sessionId: sessionId || undefined,
        messageId: messageId || undefined,
        toolCallId: callPart.toolCallId || undefined,
      });
      if (resp.result) {
        setLocalResult(resp.result);
        onChoiceResolved?.(resp.result);
        const resolvedKey = stepId || '03-reconcile-singbox';
        setExpandedSteps((prev) => {
          if (!(resolvedKey in prev)) return prev;
          const copy = { ...prev };
          delete copy[resolvedKey];
          return copy;
        });
      } else if (resp.error) {
        setChoiceError(resp.error);
      }
    } catch (e) {
      setChoiceError(e instanceof Error ? e.message : String(e));
    } finally {
      resolvingRef.current = false;
      setResolvingChoice('');
    }
  };

  const isStepExpanded = (step: DerivedStepView): boolean => {
    if (step.stepId in expandedSteps) {
      return expandedSteps[step.stepId];
    }
    if (step.status === 'waiting_choice' || step.status === 'failed' || step.warn) {
      return true;
    }
    if (
      step.stepId === '04-speedtest' &&
      (step.status === 'passed' || step.status === 'checkpoint') &&
      extractSpeedtestRows(step.output).length > 0
    ) {
      return true;
    }
    return false;
  };

  const showOpenFlowFooter = Boolean(resolvedRunId && onOpenFlowRun);
  const completedSpeedtestStep = steps.find(
    (s) =>
      s.stepId === '04-speedtest' &&
      (s.status === 'passed' || s.status === 'checkpoint') &&
      extractSpeedtestRows(s.output).some(
        (r) => r.reachable && (r.multiMbps > 0 || r.singleMbps > 0 || r.recommended),
      ),
  );
  const showPostSpeedtestCta = Boolean(
    completedSpeedtestStep &&
      overallStatus === 'passed' &&
      ((targetHostId && onJumpToHost) || onOpenSubscriptions),
  );
  const postCtaLabel = translateWithFallback(
    locale,
    'agent.runbook.postCtaViewHost',
    '查看主机详情',
    'Inspect Host',
  );
  const postSubsCtaLabel = translateWithFallback(
    locale,
    'agent.runbook.postCtaViewNodes',
    '查看节点池',
    'View Node Pool',
  );
  const footerFlowName =
    sanitizeCommercialFlowText(effectiveResult?.run?.flowName, locale) ||
    t('agent.runbook.sheetTitle');
  const footerHostName = sanitizeCommercialFlowText(primaryHostResult?.hostName, locale);

  return (
    <div
      className="flex w-full flex-col gap-2.5"
      data-testid={`agent-runbook-sheet-${callPart.toolCallId || resolvedSlug}`}
      data-runbook-status={overallStatus}
    >
      <div className="rh-runbook-sheet divide-y divide-[var(--rh-border-subtle)] overflow-hidden rounded-xl border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]">
        {steps.map((step) => {
          const expanded = isStepExpanded(step);
          const tab = activeTabs[step.stepId] ?? 'result';
          const speedRows = step.stepId === '04-speedtest' ? extractSpeedtestRows(step.output) : [];
          const choiceProtocolRows =
            step.status === 'waiting_choice' ? extractChoiceProtocolRows(step.output, locale) : [];
          const choiceOptions =
            step.status === 'waiting_choice' ? extractChoiceOptions(step.output, locale) : [];
          const failureDiag =
            step.status === 'failed' ? extractFailureDiagnosis(step.stepRec, locale) : null;
          const structuredKvRows =
            step.status !== 'waiting_choice' && speedRows.length === 0
              ? extractStructuredKvRows(step.output, locale)
              : [];
          const durationSec = formatDurationCompact(step.durationMs);

          const titleWeight =
            step.status === 'running' || step.status === 'waiting_choice' || expanded
              ? 'font-medium'
              : 'font-normal';

          let summaryTone = 'text-[var(--rh-text-muted)]';
          if (step.status === 'waiting_choice' || step.warn) {
            summaryTone = 'text-[var(--rh-warning)]';
          } else if (step.status === 'failed') {
            summaryTone = 'text-[var(--rh-danger)]';
          }

          const displaySummary =
            step.summary ||
            (step.status === 'checkpoint' ? t('agent.runbook.status.checkpoint') : '');

          const hasDetailTabs = Boolean(
            step.logText || step.scriptText || step.output || failureDiag,
          );
          const diagDiffVisible = Boolean(expandedDiagDiff[step.stepId]);

          return (
            <div
              key={step.stepId}
              data-testid={`agent-runbook-step-${step.stepId}`}
              data-step-status={step.status}
            >
              <button
                type="button"
                aria-expanded={expanded}
                aria-label={`${step.index}. ${step.title}`}
                data-testid={`agent-runbook-step-toggle-${step.stepId}`}
                onClick={() =>
                  setExpandedSteps((prev) => ({ ...prev, [step.stepId]: !expanded }))
                }
                className="rh-runbook-row-summary flex min-h-[44px] w-full cursor-pointer select-none items-center justify-between gap-3 px-3.5 py-2 text-left transition-colors hover:bg-[var(--rh-bg-subtle)]"
              >
                <div className="flex min-w-0 flex-1 items-center gap-2.5">
                  <RunbookStepStatusIcon state={step.status} warn={step.warn} size={15} />
                  <span
                    className={`shrink-0 text-[13px] text-[var(--rh-text-primary)] ${titleWeight}`}
                  >
                    {step.title}
                  </span>
                  {displaySummary && (
                    <span className={`min-w-0 truncate text-[13px] ${summaryTone}`}>
                      {displaySummary}
                    </span>
                  )}
                </div>

                <div className="flex shrink-0 items-center gap-2">
                  {step.status === 'pending' ? (
                    <span className="text-[12px] text-[var(--rh-text-muted)]">{step.scope}</span>
                  ) : durationSec ? (
                    <span className="mono tnum text-[12px] text-[var(--rh-text-muted)]">
                      {toStrictAsciiMono(durationSec)}
                    </span>
                  ) : null}
                  <svg
                    className={`h-3.5 w-3.5 text-[var(--rh-text-muted)] transition-transform ${
                      expanded ? 'rotate-90' : ''
                    }`}
                    viewBox="0 0 16 16"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="1.5"
                    aria-hidden="true"
                  >
                    <path d="M6 4.5L9.5 8 6 11.5" strokeLinecap="round" strokeLinejoin="round" />
                  </svg>
                </div>
              </button>

              {expanded && (
                <div
                  className="rh-runbook-detail border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] pt-1.5 pr-4 pb-3.5 pl-10"
                  data-testid={`agent-runbook-step-detail-${step.stepId}`}
                >
                  {hasDetailTabs && (
                    <div className="mb-2 flex items-center gap-3.5 border-b border-[var(--rh-border-subtle)] pb-2 text-[12px]">
                      <button
                        type="button"
                        data-testid={`agent-runbook-tab-result-${step.stepId}`}
                        onClick={() =>
                          setActiveTabs((prev) => ({ ...prev, [step.stepId]: 'result' }))
                        }
                        className={`cursor-pointer transition-colors ${
                          tab === 'result'
                            ? 'font-medium text-[var(--rh-text-primary)]'
                            : 'font-normal text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
                        }`}
                      >
                        {translateWithFallback(
                          locale,
                          'agent.runbook.tabResultShort',
                          '结果',
                          'Result',
                        )}
                      </button>
                      {step.scriptText && (
                        <button
                          type="button"
                          data-testid={`agent-runbook-tab-script-${step.stepId}`}
                          onClick={() =>
                            setActiveTabs((prev) => ({ ...prev, [step.stepId]: 'script' }))
                          }
                          className={`cursor-pointer transition-colors ${
                            tab === 'script'
                              ? 'font-medium text-[var(--rh-text-primary)]'
                              : 'font-normal text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
                          }`}
                        >
                          {translateWithFallback(
                            locale,
                            'agent.runbook.tabScript',
                            '执行脚本',
                            'Script',
                          )}
                        </button>
                      )}
                      <button
                        type="button"
                        data-testid={`agent-runbook-tab-terminal-${step.stepId}`}
                        onClick={() =>
                          setActiveTabs((prev) => ({ ...prev, [step.stepId]: 'terminal' }))
                        }
                        className={`cursor-pointer transition-colors ${
                          tab === 'terminal'
                            ? 'font-medium text-[var(--rh-text-primary)]'
                            : 'font-normal text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
                        }`}
                      >
                        {t('agent.runbook.tabTerminal')}
                      </button>
                    </div>
                  )}

                  {tab === 'script' && step.scriptText ? (
                    <pre
                      className="mono m-0 max-h-[180px] overflow-auto rounded-lg border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5 text-[12px] leading-[1.55] whitespace-pre-wrap break-all text-[var(--rh-text-muted)]"
                      data-testid={`agent-runbook-script-${step.stepId}`}
                    >
                      {toStrictAsciiMono(step.scriptText)}
                    </pre>
                  ) : tab === 'terminal' ? (
                    step.logText ? (
                      <pre
                        className="mono m-0 max-h-[180px] overflow-auto rounded-lg border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5 text-[12px] leading-[1.55] whitespace-pre-wrap break-all text-[var(--rh-text-muted)]"
                        data-testid={`agent-runbook-terminal-${step.stepId}`}
                      >
                        {toStrictAsciiMono(step.logText)}
                      </pre>
                    ) : (
                      <div className="text-[12px] text-[var(--rh-text-muted)]">
                        {t('agent.runbook.noLogs')}
                      </div>
                    )
                  ) : step.status === 'waiting_choice' ? (
                    <div data-testid="agent-runbook-choice-box">
                      {choiceProtocolRows.length > 0 ? (
                        <div>
                          {choiceProtocolRows.map((row, idx) => (
                            <div
                              key={idx}
                              className="flex items-center justify-between gap-4 border-b border-[var(--rh-border-subtle)] py-1.5 text-[13px] last:border-b-0"
                            >
                              <span className="mono text-[var(--rh-text-primary)]">
                                {row.leftMono}
                              </span>
                              <span className="text-right text-[var(--rh-text-muted)]">
                                {row.note}
                              </span>
                            </div>
                          ))}
                        </div>
                      ) : (
                        <div className="py-1 text-[13px] text-[var(--rh-text-secondary)]">
                          {t('agent.runbook.choicePrompt')}
                        </div>
                      )}

                      {resolvingChoice ? (
                        <div className="flex items-center gap-1.5 pt-3 text-[12px] text-[var(--rh-text-secondary)]">
                          <Loader2Icon
                            className="h-3.5 w-3.5 animate-spin text-[var(--rh-text-muted)]"
                            aria-hidden="true"
                          />
                          <span>{t('agent.runbook.choiceResolving')}</span>
                        </div>
                      ) : (
                        <div className="flex flex-wrap items-center gap-2 pt-3">
                          {choiceOptions.map((opt) => {
                            const isPrimary = opt.id === 'reuse' || choiceOptions.length === 1;
                            return (
                              <button
                                key={opt.id}
                                type="button"
                                data-testid={`runbook-choice-${opt.id}-btn`}
                                title={opt.description || undefined}
                                onClick={() => void handleResolveChoice(opt.id, step.stepId)}
                                className={`h-8 cursor-pointer rounded-lg px-3.5 text-[13px] transition-colors ${
                                  isPrimary
                                    ? 'bg-[var(--rh-text-primary)] font-medium text-[var(--rh-bg-canvas)] hover:opacity-90'
                                    : 'border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] font-normal text-[var(--rh-text-primary)] hover:border-[var(--rh-border-strong)] hover:bg-[var(--rh-bg-subtle)]'
                                }`}
                              >
                                {opt.label}
                              </button>
                            );
                          })}
                        </div>
                      )}

                      {choiceError && (
                        <div
                          role="alert"
                          className="pt-2 text-[12px] text-[var(--rh-danger)]"
                          data-testid="runbook-choice-error"
                        >
                          {choiceError}
                        </div>
                      )}
                    </div>
                  ) : speedRows.length > 0 ? (
                    <RunbookThroughputBars
                      rows={speedRows}
                      locale={locale}
                      testId="agent-runbook-speedtest-bars"
                      barHeightClass="h-1"
                    />
                  ) : failureDiag ? (
                    <div
                      className="flex flex-col gap-2"
                      data-testid={`agent-runbook-diagnosis-${step.stepId}`}
                    >
                      <div className="text-[13px] leading-relaxed text-[var(--rh-text-primary)]">
                        {failureDiag.fixNote}
                      </div>
                      {failureDiag.diffText && (
                        <div className="flex flex-col gap-1.5">
                          <button
                            type="button"
                            aria-expanded={diagDiffVisible}
                            data-testid={`agent-runbook-diag-toggle-${step.stepId}`}
                            onClick={() =>
                              setExpandedDiagDiff((prev) => ({
                                ...prev,
                                [step.stepId]: !diagDiffVisible,
                              }))
                            }
                            className="w-fit cursor-pointer text-[12px] font-normal text-[var(--rh-text-muted)] transition-colors hover:text-[var(--rh-text-primary)]"
                          >
                            {diagDiffVisible
                              ? translateWithFallback(
                                  locale,
                                  'flow.runbook.rescueHideDiff',
                                  '收起改动',
                                  'Hide diff',
                                )
                              : translateWithFallback(
                                  locale,
                                  'flow.runbook.rescueShowDiff',
                                  '查看改动',
                                  'View diff',
                                )}
                          </button>
                          {diagDiffVisible && (
                            <pre className="mono m-0 max-h-[160px] overflow-auto rounded-lg border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5 text-[12px] leading-[1.55] whitespace-pre-wrap break-all text-[var(--rh-text-muted)]">
                              {toStrictAsciiMono(failureDiag.diffText)}
                            </pre>
                          )}
                        </div>
                      )}
                      {structuredKvRows.length > 0 && (
                        <div className="border-t border-[var(--rh-border-subtle)] pt-1.5">
                          {structuredKvRows.map((kv, idx) => (
                            <div
                              key={idx}
                              className="flex items-center justify-between gap-4 border-b border-[var(--rh-border-subtle)] py-1.5 text-[13px] last:border-b-0"
                            >
                              <span className="shrink-0 text-[var(--rh-text-muted)]">
                                {kv.label}
                              </span>
                              <span
                                className={`text-right text-[var(--rh-text-primary)] ${
                                  kv.monoValue ? 'mono tnum text-[12px]' : ''
                                }`}
                              >
                                {kv.monoValue ? toStrictAsciiMono(kv.value) : kv.value}
                              </span>
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  ) : structuredKvRows.length > 0 ? (
                    <div>
                      {structuredKvRows.map((kv, idx) => (
                        <div
                          key={idx}
                          className="flex items-center justify-between gap-4 border-b border-[var(--rh-border-subtle)] py-1.5 text-[13px] last:border-b-0"
                        >
                          <span className="shrink-0 text-[var(--rh-text-muted)]">{kv.label}</span>
                          <span
                            className={`text-right text-[var(--rh-text-primary)] ${
                              kv.monoValue ? 'mono tnum text-[12px]' : ''
                            }`}
                          >
                            {kv.monoValue ? toStrictAsciiMono(kv.value) : kv.value}
                          </span>
                        </div>
                      ))}
                    </div>
                  ) : (
                    <div className="flex flex-col gap-1.5">
                      {displaySummary && (
                        <div className="text-[13px] leading-relaxed text-[var(--rh-text-primary)]">
                          {displaySummary}
                        </div>
                      )}
                      {step.output && Object.keys(step.output).length > 0 && (
                        <pre className="mono m-0 max-h-[148px] overflow-auto rounded-lg border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5 text-[12px] leading-[1.55] whitespace-pre-wrap break-all text-[var(--rh-text-muted)]">
                          {toStrictAsciiMono(JSON.stringify(step.output, null, 2))}
                        </pre>
                      )}
                    </div>
                  )}
                </div>
              )}
            </div>
          );
        })}

        {showOpenFlowFooter && (
          <div className="flex items-center justify-between gap-2 bg-[var(--rh-bg-subtle)]/50 px-3.5 py-1.5 text-[12px] text-[var(--rh-text-muted)]">
            <span className="truncate">
              {footerFlowName}
              {footerHostName ? ` · ${footerHostName}` : ''}
            </span>
            <button
              type="button"
              aria-label={t('agent.runbook.openInFlowsBtn')}
              data-testid="agent-runbook-open-flow-btn"
              onClick={() => onOpenFlowRun?.(resolvedSlug, resolvedRunId)}
              className="inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md px-1.5 py-0.5 text-[12px] text-[var(--rh-text-secondary)] transition-colors hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]"
            >
              <span>{t('agent.runbook.openInFlowsBtn')}</span>
              <ArrowUpRightIcon className="h-3 w-3" aria-hidden="true" />
            </button>
          </div>
        )}
      </div>

      {showPostSpeedtestCta && (
        <div className="flex flex-wrap items-center gap-2.5 pt-0.5">
          {targetHostId && onJumpToHost && (
            <button
              type="button"
              data-testid="runbook-post-cta-btn"
              onClick={() => {
                const ok = onJumpToHost(targetHostId);
                if (ok !== false) {
                  setPostCtaDone(true);
                }
              }}
              className="h-8 cursor-pointer rounded-lg border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-3 text-[13px] font-normal text-[var(--rh-text-primary)] transition-colors hover:border-[var(--rh-border-strong)] hover:bg-[var(--rh-bg-subtle)]"
            >
              {postCtaLabel}
            </button>
          )}
          {onOpenSubscriptions && (
            <button
              type="button"
              data-testid="runbook-post-cta-subs-btn"
              onClick={() => onOpenSubscriptions()}
              className="h-8 cursor-pointer rounded-lg border border-[var(--rh-border-subtle)] bg-transparent px-3 text-[13px] font-normal text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-border-default)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
            >
              {postSubsCtaLabel}
            </button>
          )}
          {postCtaDone && (
            <span
              data-testid="runbook-post-cta-done"
              className="inline-flex items-center gap-1 text-[12px] font-normal text-[var(--rh-success)]"
            >
              {translateWithFallback(
                locale,
                'agent.runbook.postCtaOpened',
                '已打开：{{label}}',
                'Opened: {{label}}',
                { label: postCtaLabel },
              )}
            </span>
          )}
        </div>
      )}
    </div>
  );
});
