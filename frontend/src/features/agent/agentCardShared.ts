import { createContext } from 'react';
import type { AgentRiskTier, UIMessage, UIMessagePart } from '@/lib/agent-types';
import type { FlowRunResult } from '@/lib/bridge';
import { translate } from '@/lib/i18n';
import { isFlowStatusWaitingChoice } from '@/lib/runbook-utils';

// --- Shared Card Contexts (decoupled from heavy card UI bundles) ---

export interface AgentWorkflowCardActions {
  onReviewWorkflowDraft?: (workflowId: string) => void;
  onOpenWorkflowRun?: (workflowId: string, runId: string) => void;
}

export const AgentWorkflowCardContext = createContext<AgentWorkflowCardActions>({});

export type HitlRiskTier = AgentRiskTier;

export interface AgentHitlActionContextValue {
  onApproveWithScope?: (
    approvalId: string,
    editedCommand?: string,
    grantSessionHost?: boolean,
  ) => Promise<void>;
}

export const AgentHitlActionContext = createContext<AgentHitlActionContextValue>({});

// --- Shared HITL Formatting Helpers (used by AgentBatchHitlCard + HitlApprovalCard) ---

const RUN_SSH_COUNT_SUMMARY_RE =
  /^Run SSH command on\s+(\d+)\s+hosts?(?:\(s\))?(?:\s*\([^)]*\))?(?:\s*:[\s\S]*)?$/i;
const RUN_SSH_HOST_SUMMARY_RE =
  /^(?:Run\s+)?SSH command(?:\s+on\s+(?!\d+\s+hosts?(?:\(s\))?\b)([^:\n]+?))?(?:\s*:[\s\S]*)?$/i;
const MULTIHOST_CMD_SUMMARY_RE = /^Multi-host(?:\s+SSH)?\s+command\b[\s\S]*$/i;
const SFTP_WRITE_SUMMARY_RE = /^(?:Write remote file|SFTP write)\b/i;
const SFTP_WRITE_ON_LABEL_RE = /^Write remote file on\s+([^(\n]+?)(?:\s*\(|$)/i;
const SFTP_WRITE_COLON_HOST_RE = /^Write remote file\s+(?!on\s+)([^:\n]+?):(?=\s*\/|\S)/i;
const SFTP_WRITE_ON_HOST_RE = /^SFTP write\s+\S+\s+on\s+([^\s(]+)/i;

export function formatCommandPreview(cmd: string): string {
  const trimmed = cmd.trim();
  if (!trimmed || trimmed.length <= 120 || trimmed.includes('\n')) {
    return trimmed;
  }

  const lines: string[] = [];
  let current = '';
  let inSingle = false;
  let inDouble = false;
  let escaped = false;
  let parenDepth = 0;
  let braceDepth = 0;

  for (let i = 0; i < trimmed.length; i += 1) {
    const ch = trimmed[i];

    if (escaped) {
      current += ch;
      escaped = false;
      continue;
    }

    if (inSingle) {
      current += ch;
      if (ch === "'") inSingle = false;
      continue;
    }

    if (ch === '\\') {
      current += ch;
      escaped = true;
      continue;
    }

    if (inDouble) {
      current += ch;
      if (ch === '"') inDouble = false;
      continue;
    }

    if (ch === "'") {
      inSingle = true;
      current += ch;
      continue;
    }

    if (ch === '"') {
      inDouble = true;
      current += ch;
      continue;
    }

    if (ch === '(') {
      parenDepth += 1;
      current += ch;
      continue;
    }

    if (ch === ')') {
      parenDepth = Math.max(0, parenDepth - 1);
      current += ch;
      continue;
    }

    if (ch === '{') {
      braceDepth += 1;
      current += ch;
      continue;
    }

    if (ch === '}') {
      braceDepth = Math.max(0, braceDepth - 1);
      current += ch;
      continue;
    }

    if (parenDepth === 0 && braceDepth === 0) {
      const next = trimmed[i + 1];
      const prev = i > 0 ? trimmed[i - 1] : '';
      if (ch === ';' && next !== ';' && prev !== ';' && next !== '&') {
        const seg = current.trimEnd();
        if (seg) lines.push(`${seg};`);
        current = '';
        while (i + 1 < trimmed.length && (trimmed[i + 1] === ' ' || trimmed[i + 1] === '\t')) {
          i += 1;
        }
        continue;
      }

      if ((ch === '&' && next === '&') || (ch === '|' && next === '|')) {
        const op = ch + next;
        const seg = current.trimEnd();
        if (seg) lines.push(seg);
        current = `  ${op} `;
        i += 1;
        while (i + 1 < trimmed.length && (trimmed[i + 1] === ' ' || trimmed[i + 1] === '\t')) {
          i += 1;
        }
        continue;
      }
    }

    current += ch;
  }

  const tail = current.trimEnd();
  if (tail) lines.push(tail);
  return lines.length > 1 ? lines.join('\n') : trimmed;
}

export function resolveHitlHostLabels(part: UIMessagePart): string[] {
  if (part.matrix && part.matrix.length > 0) {
    return part.matrix.map((r) => (r.hostName || r.hostId || '').trim()).filter(Boolean);
  }
  if (part.hostIds && part.hostIds.length > 0) {
    return part.hostIds.map((h) => h.trim()).filter(Boolean);
  }
  const rawSummary = (part.summary ?? '').trim();
  if (!rawSummary) return [];
  const sshHostMatch = RUN_SSH_HOST_SUMMARY_RE.exec(rawSummary);
  if (sshHostMatch?.[1]) {
    const label = sshHostMatch[1].trim();
    if (label) return [label];
  }
  const sftpOnLabelMatch = SFTP_WRITE_ON_LABEL_RE.exec(rawSummary);
  if (sftpOnLabelMatch?.[1]) return [sftpOnLabelMatch[1].trim()];
  const sftpColonMatch = SFTP_WRITE_COLON_HOST_RE.exec(rawSummary);
  if (sftpColonMatch?.[1]) return [sftpColonMatch[1].trim()];
  const sftpOnMatch = SFTP_WRITE_ON_HOST_RE.exec(rawSummary);
  if (sftpOnMatch?.[1]) return [sftpOnMatch[1].trim()];
  return [];
}

export function normalizeHitlTitle(part: UIMessagePart, locale: string): string {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const kindStr = String(part.approvalKind ?? '');
  const approvalId = part.approvalId ?? '';
  const rawSummary = (part.summary ?? '').trim();
  const rawCmd = (part.editedCommand || part.command || '').trim();
  const baseCmd = (part.command || '').trim();
  const hostCount = Math.max(part.matrix?.length ?? 0, part.hostIds?.length ?? 0);

  const isSsh =
    kindStr === 'ssh_exec' ||
    kindStr === 'workflow_multihost' ||
    kindStr === 'workflow_rescue';

  if (isSsh) {
    const sshTitle = (count: number) =>
      count > 1 || (kindStr === 'workflow_multihost' && count !== 1)
        ? t('core.agent.hitl.multiHostSshTitle', { count: Math.max(count, 2) })
        : t('core.agent.hitl.sshTitle');

    if (!rawSummary) {
      return sshTitle(hostCount || 1);
    }

    const runCountMatch = RUN_SSH_COUNT_SUMMARY_RE.exec(rawSummary);
    if (runCountMatch) {
      const count = Math.max(hostCount, Number(runCountMatch[1]) || 1);
      return sshTitle(count);
    }

    if (MULTIHOST_CMD_SUMMARY_RE.test(rawSummary)) {
      const cntMatch = /\bon\s+(\d+)\s+host/i.exec(rawSummary);
      const count = Math.max(hostCount, cntMatch ? Number(cntMatch[1]) : 0);
      return sshTitle(count || 2);
    }

    if (RUN_SSH_HOST_SUMMARY_RE.test(rawSummary)) {
      return sshTitle(hostCount || 1);
    }

    for (const candidateCmd of [rawCmd, baseCmd]) {
      if (!candidateCmd) continue;
      if (rawSummary === candidateCmd || rawSummary === `$ ${candidateCmd}`) {
        return sshTitle(hostCount || 1);
      }
      const idx = rawSummary.indexOf(candidateCmd);
      if (idx >= 0 && candidateCmd.length >= 16) {
        const prefix = rawSummary
          .slice(0, idx)
          .replace(/[:：\-\s]+$/, '')
          .trim();
        if (
          !prefix ||
          RUN_SSH_COUNT_SUMMARY_RE.test(prefix) ||
          RUN_SSH_HOST_SUMMARY_RE.test(prefix) ||
          MULTIHOST_CMD_SUMMARY_RE.test(prefix)
        ) {
          return sshTitle(hostCount || 1);
        }
        return prefix;
      }
    }

    return rawSummary;
  }

  if (kindStr === 'sftp_transfer') {
    if (
      !rawSummary ||
      SFTP_WRITE_SUMMARY_RE.test(rawSummary) ||
      (part.remotePath && rawSummary.includes(part.remotePath))
    ) {
      return t('core.agent.hitl.sftpWriteTitle');
    }
    return rawSummary;
  }

  if (rawSummary) return rawSummary;

  if (kindStr === 'flow_run') return t('agent.flow.hitlTitle');
  if (kindStr === 'connector_register') return t('core.agent.hitl.connectorRegisterTitle');
  if (kindStr === 'connector_http_call') return t('core.agent.hitl.connectorHttpTitle');
  if (kindStr === 'connector_save_skill') return t('core.agent.hitl.connectorSaveSkillTitle');

  const toolFallbackKey = `core.agent.trace.tool.${kindStr}`;
  const toolFallbackTitle = kindStr ? t(toolFallbackKey) : '';
  if (toolFallbackTitle && toolFallbackTitle !== toolFallbackKey) {
    return toolFallbackTitle;
  }
  return approvalId;
}

// --- Shared Card Classification & Runbook Choice Helpers ---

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

function unwrapFlowRunResult(raw: unknown): FlowRunResult | null {
  const top = asRecord(raw);
  if (!top) return null;
  const inner = asRecord(top.result) ?? top;
  const run = asRecord(inner.run);
  const hosts = asRecord(inner.hosts);
  if (!run && !hosts) return null;
  return inner as unknown as FlowRunResult;
}

export function isSetupWizardCardPart(call: UIMessagePart, res?: UIMessagePart): boolean {
  const name = res?.toolName || call.toolName;
  if (name !== 'setup_wizard_card') return false;
  return Boolean(res && res.result && typeof res.result === 'object');
}

export function isChatSpeedtestPart(call: UIMessagePart): boolean {
  return call.toolName === 'speedtest_run';
}

export function isChatRouteTracePart(call: UIMessagePart): boolean {
  return call.toolName === 'route_trace_run';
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
