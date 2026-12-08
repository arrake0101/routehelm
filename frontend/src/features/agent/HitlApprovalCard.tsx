import {
  BookOpenIcon,
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  ChevronUpIcon,
  CopyIcon,
  Edit3Icon,
  FileCode2Icon,
  FileUpIcon,
  GlobeIcon,
  LockIcon,
  PlugIcon,
  RadioIcon,
  RotateCcwIcon,
  ServerIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  TerminalIcon,
  WorkflowIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { createContext, useContext, useEffect, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  CodeBlock,
  DiffBlock,
  HitlCard,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Textarea,
} from '@/components/ui';
import { formatEscalationReasonLabel } from '@/features/flow/flowUtils';
import type {
  AgentRiskTier,
  MultiHostExecMode,
  MultiHostFailPolicy,
  MultiHostHostStatus,
  UIMessagePart,
} from '@/lib/agent-types';
import { isAsciiOnly, resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';

export type HitlRiskTier = AgentRiskTier;

export interface AgentHitlActionContextValue {
  onApproveWithScope?: (
    approvalId: string,
    editedCommand?: string,
    grantSessionHost?: boolean,
  ) => Promise<void>;
}

export const AgentHitlActionContext = createContext<AgentHitlActionContextValue>({});

const RUN_SSH_COUNT_SUMMARY_RE =
  /^Run SSH command on\s+(\d+)\s+hosts?(?:\(s\))?(?:\s*\([^)]*\))?(?:\s*:[\s\S]*)?$/i;
const RUN_SSH_HOST_SUMMARY_RE =
  /^(?:Run\s+)?SSH command(?:\s+on\s+(?!\d+\s+hosts?(?:\(s\))?\b)([^:\n]+?))?(?:\s*:[\s\S]*)?$/i;
const MULTIHOST_CMD_SUMMARY_RE = /^Multi-host(?:\s+SSH)?\s+command\b[\s\S]*$/i;
const SFTP_WRITE_SUMMARY_RE = /^(?:Write remote file|SFTP write)\b/i;
const SFTP_WRITE_ON_LABEL_RE = /^Write remote file on\s+([^(\n]+?)(?:\s*\(|$)/i;
const SFTP_WRITE_COLON_HOST_RE = /^Write remote file\s+(?!on\s+)([^:\n]+?):(?=\s*\/|\S)/i;
const SFTP_WRITE_ON_HOST_RE = /^SFTP write\s+\S+\s+on\s+([^\s(]+)/i;

const L2_RISK_REASON_KEYS: Record<string, string> = {
  sensitive_credential_path: 'core.agent.hitl.l2Reason.sensitiveCredentialPath',
  sensitive_remote_path: 'core.agent.hitl.l2Reason.sensitiveCredentialPath',
  remote_pipe_to_shell: 'core.agent.hitl.l2Reason.remotePipeToShell',
  destructive_rm: 'core.agent.hitl.l2Reason.destructiveRm',
  destructive_disk_op: 'core.agent.hitl.l2Reason.destructiveDiskOp',
  system_power_control: 'core.agent.hitl.l2Reason.systemPowerControl',
  firewall_lockout_or_flush: 'core.agent.hitl.l2Reason.firewallTamper',
  firewall_tamper: 'core.agent.hitl.l2Reason.firewallTamper',
  auth_or_privilege_config: 'core.agent.hitl.l2Reason.authTamper',
  auth_tamper: 'core.agent.hitl.l2Reason.authTamper',
  kernel_log_tamper: 'core.agent.hitl.l2Reason.kernelLogTamper',
  multihost_batch_exec: 'core.agent.hitl.l2Reason.multihostBatchExec',
  high_risk_chmod: 'core.agent.hitl.l2Reason.highRiskChmod',
};

function resolveL2RiskReasonLabel(riskReason: string | undefined, locale: string): string {
  const key = riskReason ? L2_RISK_REASON_KEYS[riskReason.trim()] : undefined;
  if (!key) return '';
  const resolved = translate(locale, key);
  return resolved !== key ? resolved : '';
}

function tFallback(locale: string, key: string, zhFallback: string, enFallback: string): string {
  const resolved = translate(locale, key);
  if (resolved !== key) return resolved;
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh') ? zhFallback : enFallback;
}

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

interface FlowDiffLineView {
  kind: string;
  oldLine?: number;
  newLine?: number;
  text: string;
}

interface FlowFileDiffView {
  path: string;
  status: string;
  lines: FlowDiffLineView[];
}

interface FlowTrustDiffView {
  slug: string;
  firstTrust: boolean;
  oldDigest: string;
  newDigest: string;
  declaredEffects: string[];
  escalationReasons: string[];
  changedFiles: FlowFileDiffView[];
  summary: string;
}

const FLOW_EFFECT_LABELS: Record<string, { zh: string; en: string }> = {
  'host.update_facts': { zh: '更新主机基础画像', en: 'Update Host Profile' },
  'host.update_ip_quality': { zh: '更新 IP 质量与解锁', en: 'Update IP Quality & Unlock' },
  'host.set_tags': { zh: '刷新主机自动标签', en: 'Update Host Auto-Tags' },
  'host.tags': { zh: '更新主机标签', en: 'Update Host Tags' },
  'node.upsert': { zh: '写入订阅节点池', en: 'Register Subscription Nodes' },
  'sub.nodes': { zh: '写入订阅节点', en: 'Register Subscription Nodes' },
  'sub.publish': { zh: '发布订阅配置', en: 'Publish Subscription Profile' },
  'probe.verify_heartbeat': { zh: '核验探针实时心跳', en: 'Verify Probe Heartbeat' },
  'probe.enroll': { zh: '接入探针监控', en: 'Enroll Probe Monitor' },
  'artifact.emit': { zh: '输出连接链接与离线二维码', en: 'Emit URI & Offline QR' },
  'vault.secrets': { zh: '写入凭据库', en: 'Save to Vault' },
  'ssh.write': { zh: '远端主机变更', en: 'Remote Host Changes' },
  'local.exec': { zh: '本机脚本执行', en: 'Local Script Exec' },
  'api.call': { zh: '外部接口调用', en: 'External API Call' },
};

function parseFlowTrustDiff(raw: unknown, fallbackSlug: string): FlowTrustDiffView | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const rec = raw as Record<string, unknown>;
  const slug = typeof rec.slug === 'string' && rec.slug.trim() ? rec.slug.trim() : fallbackSlug;
  const firstTrust = Boolean(rec.firstTrust);
  const oldDigest = typeof rec.oldDigest === 'string' ? rec.oldDigest.trim() : '';
  const newDigest =
    typeof rec.newDigest === 'string' && rec.newDigest.trim()
      ? rec.newDigest.trim()
      : typeof rec.codeDigest === 'string'
        ? rec.codeDigest.trim()
        : '';
  const declaredEffects = Array.isArray(rec.declaredEffects)
    ? rec.declaredEffects.filter((e): e is string => typeof e === 'string' && e.trim().length > 0)
    : [];
  const escalationReasons = Array.isArray(rec.escalationReasons)
    ? rec.escalationReasons.filter((e): e is string => typeof e === 'string' && e.trim().length > 0)
    : [];
  const rawFiles = Array.isArray(rec.changedFiles) ? rec.changedFiles : [];
  const changedFiles: FlowFileDiffView[] = [];
  for (const rf of rawFiles) {
    if (!rf || typeof rf !== 'object' || Array.isArray(rf)) continue;
    const fRec = rf as Record<string, unknown>;
    const fPath = typeof fRec.path === 'string' ? fRec.path.trim() : '';
    if (!fPath) continue;
    const status = typeof fRec.status === 'string' ? fRec.status.trim() : 'modified';
    const rawLines = Array.isArray(fRec.lines) ? fRec.lines : [];
    const lines: FlowDiffLineView[] = [];
    for (const rl of rawLines) {
      if (!rl || typeof rl !== 'object' || Array.isArray(rl)) continue;
      const lRec = rl as Record<string, unknown>;
      lines.push({
        kind: typeof lRec.kind === 'string' ? lRec.kind : 'context',
        oldLine: typeof lRec.oldLine === 'number' ? lRec.oldLine : undefined,
        newLine: typeof lRec.newLine === 'number' ? lRec.newLine : undefined,
        text: typeof lRec.text === 'string' ? lRec.text : '',
      });
    }
    changedFiles.push({ path: fPath, status, lines });
  }
  const summary = typeof rec.summary === 'string' ? rec.summary.trim() : '';
  return {
    slug,
    firstTrust,
    oldDigest,
    newDigest,
    declaredEffects,
    escalationReasons,
    changedFiles,
    summary,
  };
}

function shortDigestLabel(d: string): string {
  const clean = stripCjkInMono(d.trim());
  return clean.length > 12 ? clean.slice(0, 12) : clean;
}

export interface HitlApprovalCardProps {
  part: UIMessagePart;
  locale: string;
  onApprove: (
    approvalId: string,
    editedCommand?: string,
    mode?: MultiHostExecMode,
    failPolicy?: MultiHostFailPolicy,
  ) => Promise<void>;
  onApproveWithScope?: (
    approvalId: string,
    editedCommand?: string,
    grantSessionHost?: boolean,
  ) => Promise<void>;
  onReject: (approvalId: string) => Promise<void>;
  onRetryHost: (approvalId: string, hostId: string) => Promise<void>;
}

export function HitlApprovalCard({
  part,
  locale,
  onApprove,
  onApproveWithScope: propApproveWithScope,
  onReject,
  onRetryHost,
}: HitlApprovalCardProps): React.ReactElement {
  const hitlCtx = useContext(AgentHitlActionContext);
  const onApproveWithScope = propApproveWithScope ?? hitlCtx.onApproveWithScope;
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const approvalId = part.approvalId ?? '';
  const initialCmd = part.editedCommand || part.command || '';
  const riskTier: HitlRiskTier | undefined = part.riskTier;
  const hasRiskTier = riskTier === 'L1' || riskTier === 'L2';
  const canGrantSessionHost = Boolean(part.canGrantSessionHost) && riskTier === 'L1';

  const [editing, setEditing] = useState(false);
  const [cmdDraft, setCmdDraft] = useState(initialCmd);
  const [cmdExpanded, setCmdExpanded] = useState(false);
  const [copiedCmd, setCopiedCmd] = useState(false);
  const [mode, setMode] = useState<MultiHostExecMode>(part.mode ?? 'canary');
  const [failPolicy, setFailPolicy] = useState<MultiHostFailPolicy>(part.failPolicy ?? 'stop_on_error');
  const [expandedHosts, setExpandedHosts] = useState<Set<string>>(() => new Set());
  const [validationErr, setValidationErr] = useState('');
  const [busy, setBusy] = useState(false);
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    if (!editing) {
      setCmdDraft(part.editedCommand || part.command || '');
    }
  }, [editing, part.command, part.editedCommand]);

  useEffect(() => {
    setCmdExpanded(false);
  }, [approvalId]);

  useEffect(() => {
    setCopiedCmd(false);
    if (copyTimerRef.current !== null) {
      clearTimeout(copyTimerRef.current);
      copyTimerRef.current = null;
    }
    return () => {
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
        copyTimerRef.current = null;
      }
    };
  }, [cmdDraft, approvalId]);

  const modeLabel = (m: MultiHostExecMode) =>
    m === 'canary'
      ? t('core.agent.hitl.mode.canary')
      : m === 'serial'
        ? t('core.agent.hitl.mode.serial')
        : t('core.agent.hitl.mode.parallel');

  const failPolicyLabel = (fp: MultiHostFailPolicy) =>
    fp === 'stop_on_error'
      ? t('core.agent.hitl.failPolicy.stopOnError')
      : t('core.agent.hitl.failPolicy.continueOnError');

  const status = part.approvalStatus ?? 'pending';
  const isResolved = status !== 'pending';
  const isResolvedCompact = status === 'completed' || status === 'rejected' || status === 'expired';
  const isSsh =
    part.approvalKind === 'ssh_exec' ||
    part.approvalKind === 'workflow_multihost' ||
    part.approvalKind === 'workflow_rescue';
  const isMultihost = (part.matrix?.length ?? 0) > 1 || part.approvalKind === 'workflow_multihost';
  const hasWaitingCanary = Boolean(part.matrix?.some((r) => r.status === 'waiting_confirm'));
  const isActionable = status === 'pending' || hasWaitingCanary;

  const handleCopyCommand = async () => {
    const raw = cmdDraft;
    if (!raw) return;
    try {
      if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(raw);
      }
      setCopiedCmd(true);
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
      }
      copyTimerRef.current = setTimeout(() => {
        setCopiedCmd(false);
        copyTimerRef.current = null;
      }, 1800);
    } catch {
      void 0;
    }
  };

  const handleApproveClick = async (grantSessionHost = false) => {
    setValidationErr('');
    if (isSsh && !cmdDraft.trim()) {
      setValidationErr(t('core.agent.hitl.emptyCommandErr'));
      return;
    }
    setBusy(true);
    try {
      if (grantSessionHost && canGrantSessionHost && onApproveWithScope) {
        await onApproveWithScope(approvalId, isSsh ? cmdDraft.trim() : undefined, true);
      } else {
        await onApprove(
          approvalId,
          isSsh ? cmdDraft.trim() : undefined,
          isMultihost ? mode : undefined,
          isMultihost ? failPolicy : undefined,
        );
      }
      setEditing(false);
    } catch (e) {
      setValidationErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const handleRejectClick = async () => {
    setValidationErr('');
    setBusy(true);
    try {
      await onReject(approvalId);
      setEditing(false);
    } catch (e) {
      setValidationErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const handleRetryHostClick = async (hostId: string) => {
    setValidationErr('');
    setBusy(true);
    try {
      await onRetryHost(approvalId, hostId);
    } catch (e) {
      setValidationErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const toggleHostExpanded = (hostId: string) => {
    setExpandedHosts((prev) => {
      const next = new Set(prev);
      if (next.has(hostId)) next.delete(hostId);
      else next.add(hostId);
      return next;
    });
  };

  const kindStr = String(part.approvalKind ?? '');
  const isSftpTransfer = kindStr === 'sftp_transfer';
  const isConnectorRegister = kindStr === 'connector_register';
  const isConnectorHttp = kindStr === 'connector_http_call';
  const isConnectorSkill = kindStr === 'connector_save_skill';
  const isConnectorKind = isConnectorRegister || isConnectorHttp || isConnectorSkill;
  const isSubscriptionKind =
    kindStr === 'sub_source_manage' ||
    kindStr === 'sub_node_manage' ||
    kindStr === 'sub_routing_save' ||
    kindStr === 'sub_profile_publish';
  const isSubPublishKind = kindStr === 'sub_profile_publish';
  const sp = part.subscriptionPreview;
  const isProbeHubKind = kindStr === 'probe_hub_manage';
  const isFlowRunKind = kindStr === 'flow_run';
  const isWorkflowManageKind =
    isFlowRunKind ||
    kindStr === 'workflow_save' ||
    kindStr === 'custom_node_manage' ||
    kindStr === 'workflow_test_step';
  const isWorkflowTestStepKind = kindStr === 'workflow_test_step';
  const isSnippetManageKind = kindStr === 'terminal_snippet_manage';
  const isSftpChmodKind = kindStr === 'sftp_chmod';
  const flowSlug = (part.flowSlug || part.workflowId || '').trim();
  const flowTrustDiff = isFlowRunKind ? parseFlowTrustDiff(part.flowTrustDiff, flowSlug) : null;
  const isZhLocale = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');
  const cp = part.connectorPreview;
  const httpMethod = (cp?.method || 'POST').toUpperCase();
  const httpMethodTone =
    httpMethod === 'DELETE'
      ? 'danger'
      : httpMethod === 'GET' || httpMethod === 'HEAD'
        ? 'primary'
        : 'warning';

  const headerTitle = normalizeHitlTitle(part, locale);
  const l2ReasonLabel =
    riskTier === 'L2' && status === 'pending'
      ? resolveL2RiskReasonLabel(part.riskReason, locale)
      : '';

  const matrix = part.matrix ?? [];
  const hostLabels = resolveHitlHostLabels(part);
  const rowHasLog = (row: MultiHostHostStatus) =>
    Boolean((row.logExcerpt ?? '').trim() || (row.error ?? '').trim());
  const canRetryRow = (row: MultiHostHostStatus) =>
    row.status === 'fail' && !part.workflowId && !cmdDraft.startsWith('workflow.run(');
  const omitSinglePendingMatrix =
    matrix.length === 1 &&
    status === 'pending' &&
    matrix[0].status === 'pending' &&
    !rowHasLog(matrix[0]) &&
    !canRetryRow(matrix[0]);
  const showMatrixSection = matrix.length > 0 && !omitSinglePendingMatrix;
  const showInlineHostPill = hostLabels.length === 1 && !showMatrixSection;
  const singleHostLabel = showInlineHostPill ? hostLabels[0] : '';

  const formattedCmd = isSsh ? formatCommandPreview(cmdDraft) : '';
  const formattedLines = formattedCmd ? formattedCmd.split('\n') : [];
  const canCollapseCmd = isResolvedCompact
    ? formattedLines.length > 1 || formattedCmd.length > 96
    : formattedLines.length > 4 || formattedCmd.length > 240;
  const isCollapsedOneLine = isResolvedCompact && canCollapseCmd && !cmdExpanded;
  const isCollapsedFourLine = !isResolvedCompact && canCollapseCmd && !cmdExpanded;
  const displayedCmdBody = isCollapsedOneLine
    ? (formattedLines[0] ?? '')
    : isCollapsedFourLine && formattedLines.length > 4
      ? formattedLines.slice(0, 4).join('\n')
      : formattedCmd;
  const renderedCmdText = `$ ${displayedCmdBody}`;
  const renderedCmdIsAscii = isAsciiOnly(renderedCmdText);

  const cardAccentStyle: React.CSSProperties = (() => {
    if (isResolved) {
      const leftColor =
        status === 'completed' || status === 'approved'
          ? 'var(--rh-success)'
          : status === 'rejected' || status === 'failed'
            ? 'var(--rh-danger)'
            : 'var(--rh-border-strong)';
      return {
        borderLeftColor: leftColor,
        background: 'var(--rh-bg-subtle)',
        boxShadow: 'none',
      };
    }
    if (riskTier === 'L2') {
      return {
        borderColor: 'var(--rh-danger-border)',
        borderLeftColor: 'var(--rh-danger)',
      };
    }
    if (riskTier === 'L1') {
      return {
        borderLeftColor: 'var(--rh-warning)',
      };
    }
    return {
      borderLeftColor: isConnectorKind ? 'var(--rh-agent)' : 'var(--rh-warning)',
    };
  })();

  const iconTintClass = isResolved
    ? 'bg-[var(--rh-bg-muted)] text-[var(--rh-text-secondary)]'
    : riskTier === 'L2'
      ? 'bg-[var(--rh-danger-soft)] text-[var(--rh-danger)]'
      : isSsh || isConnectorHttp || isSftpChmodKind || isSftpTransfer
        ? 'bg-[var(--rh-warning-soft)] text-[var(--rh-warning)]'
        : isConnectorSkill || isProbeHubKind || isWorkflowManageKind || isSnippetManageKind
          ? 'bg-[var(--rh-primary-soft)] text-[var(--rh-primary)]'
          : 'bg-[var(--rh-agent-soft)] text-[var(--rh-agent-text)]';

  const renderHostRowLog = (text: string) =>
    isAsciiOnly(text) ? (
      <CodeBlock code={text} className="text-[10.5px]" />
    ) : (
      <div
        className="max-h-[140px] overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] px-2.5 py-1.5 text-[10.5px] leading-[1.45] whitespace-pre-wrap break-words text-[var(--rh-term-fg)]"
        style={{ fontFamily: 'var(--rh-font-sans)' }}
      >
        {text}
      </div>
    );

  const renderMatrixRow = (row: MultiHostHostStatus, idx: number, showIndex: boolean) => {
    const isExp = expandedHosts.has(row.hostId);
    const hasLog = rowHasLog(row);
    const logText = (row.logExcerpt ?? '').trim() || (row.error ?? '').trim();
    const effectiveRowStatus =
      row.status === 'pending' && status === 'rejected'
        ? 'rejected'
        : row.status === 'pending' && status === 'expired'
          ? 'expired'
          : row.status;

    return (
      <div key={row.hostId} className="flex flex-col gap-1.5 px-2.5 py-1.5">
        <div className="flex items-center justify-between gap-2">
          {hasLog ? (
            <button
              type="button"
              aria-expanded={isExp}
              aria-label={`${t('core.agent.hitl.toggleHostLog')} ${row.hostName}`}
              className="flex min-w-0 cursor-pointer items-center gap-1.5 truncate text-left text-[11.5px] font-medium text-[var(--rh-text-primary)] hover:text-[var(--rh-brand-text)]"
              onClick={() => toggleHostExpanded(row.hostId)}
            >
              {isExp ? (
                <ChevronDownIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
              ) : (
                <ChevronRightIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
              )}
              <ServerIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" aria-hidden="true" />
              <span className="truncate">
                {showIndex ? `${idx + 1}. ${row.hostName}` : row.hostName}
              </span>
            </button>
          ) : (
            <div className="flex min-w-0 items-center gap-1.5 truncate text-[11.5px] font-medium text-[var(--rh-text-primary)]">
              <ServerIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" aria-hidden="true" />
              <span className="truncate">
                {showIndex ? `${idx + 1}. ${row.hostName}` : row.hostName}
              </span>
            </div>
          )}
          <div className="flex shrink-0 items-center gap-1.5">
            <Badge
              variant={
                effectiveRowStatus === 'pass'
                  ? 'success'
                  : effectiveRowStatus === 'fail' || effectiveRowStatus === 'rejected'
                    ? 'danger'
                    : effectiveRowStatus === 'waiting_confirm' || effectiveRowStatus === 'running'
                      ? 'warning'
                      : 'neutral'
              }
              className="mono"
              data-testid={`agent-hitl-matrix-status-${approvalId}-${row.hostId}`}
            >
              {effectiveRowStatus.toUpperCase()}
              {row.durationMs > 0 ? ` ${(row.durationMs / 1000).toFixed(1)}s` : ''}
            </Badge>
            {canRetryRow(row) && (
              <Button
                size="xs"
                variant="outline"
                disabled={busy}
                aria-label={`${t('core.agent.hitl.retryHost')} ${row.hostName}`}
                data-testid={`agent-hitl-retry-host-${row.hostId}`}
                onClick={() => void handleRetryHostClick(row.hostId)}
              >
                <RotateCcwIcon className="h-3 w-3" />
                {t('core.agent.hitl.retryHost')}
              </Button>
            )}
          </div>
        </div>
        {isExp && hasLog && renderHostRowLog(logText)}
      </div>
    );
  };

  return (
    <HitlCard
      tone={riskTier === 'L1' ? 'warning' : 'agent'}
      style={cardAccentStyle}
      className="min-w-0 w-full max-w-full gap-2 overflow-hidden p-3 text-[12px]"
      data-testid={`agent-hitl-card-${approvalId}`}
      data-hitl-status={status}
      data-hitl-kind={part.approvalKind}
      data-hitl-tier={riskTier ?? ''}
    >
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
          <span
            aria-hidden="true"
            className={`flex h-5 w-5 shrink-0 items-center justify-center rounded-[var(--rh-radius-sm)] ${iconTintClass}`}
          >
            {isConnectorRegister ? (
              <PlugIcon className="h-3 w-3" />
            ) : isConnectorHttp || isSubscriptionKind ? (
              <GlobeIcon className="h-3 w-3" />
            ) : isConnectorSkill ? (
              <BookOpenIcon className="h-3 w-3" />
            ) : isProbeHubKind ? (
              <RadioIcon className="h-3 w-3" />
            ) : isWorkflowManageKind ? (
              <WorkflowIcon className="h-3 w-3" />
            ) : isSsh || isSnippetManageKind ? (
              <TerminalIcon className="h-3 w-3" />
            ) : isSftpTransfer ? (
              <FileUpIcon className="h-3 w-3" />
            ) : isSftpChmodKind ? (
              <LockIcon className="h-3 w-3" />
            ) : (
              <ShieldAlertIcon className="h-3 w-3" />
            )}
          </span>
          <span className="min-w-0 break-words text-[12px] font-semibold leading-snug text-[var(--rh-text-primary)] [overflow-wrap:anywhere]">
            {headerTitle}
          </span>
          {singleHostLabel && (
            <span
              data-testid={`agent-hitl-host-pill-${approvalId}`}
              className="inline-flex max-w-[180px] shrink-0 items-center gap-1 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-0.5 text-[10.5px] font-medium text-[var(--rh-text-secondary)]"
              title={singleHostLabel}
            >
              <ServerIcon className="h-2.5 w-2.5 shrink-0 text-[var(--rh-text-muted)]" aria-hidden="true" />
              <span className="truncate">{singleHostLabel}</span>
            </span>
          )}
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-1">
          {status === 'pending' ? (
            hasRiskTier ? (
              <Badge
                variant={riskTier === 'L2' ? 'danger' : 'warning'}
                className="gap-1 shrink-0"
                data-testid={`agent-hitl-risk-tier-${approvalId}`}
              >
                <span>
                  {riskTier === 'L2'
                    ? tFallback(locale, 'core.agent.risk.l2', 'L2 · 高危红线', 'L2 · High Risk')
                    : tFallback(locale, 'core.agent.risk.l1', 'L1 · 常规变更', 'L1 · Routine Change')}
                </span>
              </Badge>
            ) : (
              <Badge
                variant={isConnectorKind ? 'neutral' : 'warning'}
                className="shrink-0"
              >
                {isFlowRunKind
                  ? t('flow.trust.needsReview')
                  : isConnectorKind
                    ? t('core.agent.hitl.highTrustBadge')
                    : t('core.agent.hitl.highRiskWrite')}
              </Badge>
            )
          ) : (
            <>
              {hasRiskTier && (
                <Badge
                  variant="neutral"
                  className="mono shrink-0 px-1.5 py-0 text-[10px] opacity-80"
                  data-testid={`agent-hitl-risk-tier-${approvalId}`}
                >
                  {riskTier}
                </Badge>
              )}
              <Badge
                variant={
                  status === 'rejected' || status === 'failed'
                    ? 'danger'
                    : status === 'expired'
                      ? 'neutral'
                      : 'success'
                }
                className="shrink-0"
              >
                {status === 'rejected'
                  ? t('core.agent.hitl.rejected')
                  : status === 'failed'
                    ? t('flow.run.status.failed')
                    : status === 'expired'
                      ? t('flow.run.status.aborted')
                      : status === 'completed'
                        ? t('core.agent.hitl.completed')
                        : t('core.agent.hitl.approved')}
              </Badge>
            </>
          )}
        </div>
      </div>

      {l2ReasonLabel && (
        <div
          data-testid={`agent-hitl-l2-reason-${approvalId}`}
          className="flex min-w-0 items-center gap-1.5 text-[11px] leading-snug text-[var(--rh-text-muted)]"
        >
          <ShieldAlertIcon className="h-3 w-3 shrink-0 text-[var(--rh-danger)]/80" aria-hidden="true" />
          <span className="min-w-0 break-words">{l2ReasonLabel}</span>
        </div>
      )}

      {isMultihost && (
        <div className="flex flex-wrap items-center gap-2 text-[11px] text-[var(--rh-text-secondary)]">
          <div className="flex shrink-0 items-center gap-1.5">
            <span className="shrink-0 whitespace-nowrap">{t('core.agent.hitl.strategyLabel')}:</span>
            {isActionable && !hasWaitingCanary ? (
              <Select value={mode} disabled={busy} onValueChange={(v) => v && setMode(v as MultiHostExecMode)}>
                <SelectTrigger disabled={busy} aria-label={t('core.agent.hitl.strategyLabel')} className="h-6 w-auto min-w-[96px] shrink-0 whitespace-nowrap text-[11px]">
                  <SelectValue>{modeLabel(mode)}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="canary">{t('core.agent.hitl.mode.canary')}</SelectItem>
                  <SelectItem value="serial">{t('core.agent.hitl.mode.serial')}</SelectItem>
                  <SelectItem value="parallel">{t('core.agent.hitl.mode.parallel')}</SelectItem>
                </SelectPopup>
              </Select>
            ) : (
              <Badge variant="agent" className="shrink-0">{modeLabel(mode)}</Badge>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            <span className="shrink-0 whitespace-nowrap">{t('core.agent.hitl.failPolicyLabel')}:</span>
            {isActionable && !hasWaitingCanary ? (
              <Select value={failPolicy} disabled={busy} onValueChange={(v) => v && setFailPolicy(v as MultiHostFailPolicy)}>
                <SelectTrigger disabled={busy} aria-label={t('core.agent.hitl.failPolicyLabel')} className="h-6 w-auto min-w-[120px] shrink-0 whitespace-nowrap text-[11px]">
                  <SelectValue>{failPolicyLabel(failPolicy)}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="stop_on_error">{t('core.agent.hitl.failPolicy.stopOnError')}</SelectItem>
                  <SelectItem value="continue_on_error">{t('core.agent.hitl.failPolicy.continueOnError')}</SelectItem>
                </SelectPopup>
              </Select>
            ) : (
              <Badge variant="neutral" className="shrink-0">{failPolicyLabel(failPolicy)}</Badge>
            )}
          </div>
          {matrix.length > 0 && (() => {
            const passed = matrix.filter((r) => r.status === 'pass').length;
            const failed = matrix.some((r) => r.status === 'fail');
            const total = matrix.length;
            const activeMode = part.mode ?? mode;
            const tone =
              passed === total
                ? 'success'
                : failed
                  ? 'danger'
                  : status === 'pending'
                    ? 'neutral'
                    : 'warning';
            return (
              <Badge
                variant={tone}
                className="mono ml-auto shrink-0"
                data-testid={`agent-hitl-progress-${approvalId}`}
              >
                {activeMode} ({passed}/{total})
              </Badge>
            );
          })()}
        </div>
      )}

      {isFlowRunKind && (flowTrustDiff || flowSlug) && (
        <div
          className="flex min-w-0 max-w-full flex-col gap-2 overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-warning-border)] bg-[var(--rh-bg-subtle)]/75 p-2.5 text-[11.5px]"
          data-testid={`agent-hitl-flow-trust-${approvalId}`}
        >
          <div className="flex min-w-0 flex-wrap items-center justify-between gap-1.5">
            <span className="flex min-w-0 items-center gap-1.5 font-semibold text-[var(--rh-text-primary)]">
              <FileCode2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
              <span className="mono truncate text-[11px]">
                {stripCjkInMono(flowTrustDiff?.slug || flowSlug)}
              </span>
            </span>
            {flowTrustDiff?.newDigest && (
              <Badge variant="neutral" className="mono shrink-0 text-[9.5px]">
                {flowTrustDiff.oldDigest && !flowTrustDiff.firstTrust
                  ? `${shortDigestLabel(flowTrustDiff.oldDigest)} -> ${shortDigestLabel(flowTrustDiff.newDigest)}`
                  : `sha256:${shortDigestLabel(flowTrustDiff.newDigest)}`}
              </Badge>
            )}
          </div>

          {flowTrustDiff && flowTrustDiff.escalationReasons.length > 0 && (
            <div
              className="flex min-w-0 flex-wrap gap-1"
              data-testid={`agent-hitl-flow-escalation-${approvalId}`}
            >
              {flowTrustDiff.escalationReasons.map((code) => (
                <Badge
                  key={code}
                  variant="danger"
                  className="max-w-full whitespace-normal break-words text-[10px]"
                  style={{ fontFamily: 'var(--rh-font-sans)' }}
                >
                  {formatEscalationReasonLabel(code, locale)}
                </Badge>
              ))}
            </div>
          )}

          {flowTrustDiff && flowTrustDiff.declaredEffects.length > 0 && (
            <div
              className="flex min-w-0 flex-col gap-1"
              data-testid={`agent-hitl-flow-effects-${approvalId}`}
            >
              <span className="text-[10.5px] font-medium text-[var(--rh-text-muted)]">
                {t('agent.flow.effectsHeader')}
              </span>
              <div className="flex min-w-0 flex-wrap gap-1">
                {flowTrustDiff.declaredEffects.map((eff) => {
                  const meta = FLOW_EFFECT_LABELS[eff];
                  return (
                    <Badge
                      key={eff}
                      variant="warning"
                      className="max-w-full gap-1 whitespace-normal break-all text-[10px]"
                      style={{ fontFamily: 'var(--rh-font-sans)' }}
                    >
                      {meta && <span>{isZhLocale ? meta.zh : meta.en}</span>}
                      <span className="mono text-[9.5px] opacity-85">{stripCjkInMono(eff)}</span>
                    </Badge>
                  );
                })}
              </div>
            </div>
          )}

          {flowTrustDiff && flowTrustDiff.changedFiles.length > 0 && (
            <div
              className="flex min-w-0 flex-col gap-1.5"
              data-testid={`agent-hitl-flow-diff-${approvalId}`}
            >
              <span className="text-[10.5px] font-medium text-[var(--rh-text-muted)]">
                {translate(locale, 'agent.flow.diffFilesCount', {
                  count: flowTrustDiff.changedFiles.length,
                })}
              </span>
              <div className="flex max-h-[190px] flex-col gap-1.5 overflow-y-auto pr-0.5">
                {flowTrustDiff.changedFiles.map((file) => {
                  const fileStatusTone =
                    file.status === 'added'
                      ? 'success'
                      : file.status === 'removed'
                        ? 'danger'
                        : 'warning';
                  const visibleLines = file.lines.slice(0, 60);
                  return (
                    <div
                      key={file.path}
                      data-testid={`agent-hitl-flow-diff-file-${approvalId}-${file.path}`}
                      className="min-w-0 overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]"
                    >
                      <div className="flex min-w-0 items-center justify-between gap-1.5 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-2 py-1">
                        <span className="mono min-w-0 flex-1 truncate text-[10.5px] text-[var(--rh-text-primary)]">
                          {stripCjkInMono(file.path)}
                        </span>
                        <Badge variant={fileStatusTone} className="mono shrink-0 px-1 py-0 text-[9px]">
                          {stripCjkInMono(file.status.toUpperCase())}
                        </Badge>
                      </div>
                      {visibleLines.length > 0 && (
                        <div className="max-h-[130px] overflow-auto bg-[var(--rh-bg-surface)] py-1 text-[10.5px] leading-[1.4]">
                          {visibleLines.map((ln, idx) => {
                            const prefix =
                              ln.kind === 'add' ? '+' : ln.kind === 'remove' ? '-' : ' ';
                            const rowClass =
                              ln.kind === 'add'
                                ? 'bg-[var(--rh-success-soft)]/60 text-[var(--rh-success)]'
                                : ln.kind === 'remove'
                                  ? 'bg-[var(--rh-danger-soft)]/60 text-[var(--rh-danger)]'
                                  : 'text-[var(--rh-text-secondary)]';
                            const lineIsAscii = isAsciiOnly(ln.text);
                            return (
                              <div
                                key={`${file.path}-${idx}`}
                                className={`flex min-w-0 items-start gap-1.5 px-2 py-0.5 ${rowClass}`}
                              >
                                <span className="mono w-3 shrink-0 select-none text-center opacity-80">
                                  {prefix}
                                </span>
                                <span
                                  className={
                                    lineIsAscii
                                      ? 'mono min-w-0 flex-1 whitespace-pre-wrap break-all'
                                      : 'min-w-0 flex-1 whitespace-pre-wrap break-all'
                                  }
                                  style={lineIsAscii ? undefined : { fontFamily: 'var(--rh-font-sans)' }}
                                >
                                  {ln.text}
                                </span>
                              </div>
                            );
                          })}
                          {file.lines.length > visibleLines.length && (
                            <div className="mono px-2 py-0.5 text-[9.5px] text-[var(--rh-text-muted)]">
                              ... +{file.lines.length - visibleLines.length} lines
                            </div>
                          )}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          {flowTrustDiff && flowTrustDiff.changedFiles.length === 0 && flowTrustDiff.summary && (
            <div className="min-w-0 break-words text-[11px] text-[var(--rh-text-secondary)]">
              {flowTrustDiff.summary}
            </div>
          )}
        </div>
      )}

      {part.diffCard?.unifiedDiff && (
        <DiffBlock diff={part.diffCard.unifiedDiff} className="max-h-[140px] overflow-y-auto" />
      )}

      {isSsh && (
        <div className="flex flex-col gap-1.5">
          {editing ? (
            <Textarea
              disabled={busy}
              aria-label={t('core.agent.hitl.editCommand')}
              data-testid={`agent-hitl-edit-input-${approvalId}`}
              className={
                isAsciiOnly(cmdDraft)
                  ? 'mono min-h-[54px] text-[11.5px]'
                  : 'min-h-[54px] text-[11.5px]'
              }
              style={isAsciiOnly(cmdDraft) ? undefined : { fontFamily: 'var(--rh-font-sans)' }}
              value={cmdDraft}
              onChange={(e) => setCmdDraft(e.target.value)}
            />
          ) : (
            <div
              data-testid={`agent-hitl-cmd-block-${approvalId}`}
              className="relative flex min-w-0 max-w-full flex-col overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] text-[var(--rh-term-fg)]"
            >
              <div className="relative min-w-0">
                <button
                  type="button"
                  data-testid={`agent-hitl-copy-cmd-${approvalId}`}
                  aria-label={
                    copiedCmd
                      ? t('core.agent.hitl.copiedCommand')
                      : t('core.agent.hitl.copyCommand')
                  }
                  title={
                    copiedCmd
                      ? t('core.agent.hitl.copiedCommand')
                      : t('core.agent.hitl.copyCommand')
                  }
                  onClick={() => void handleCopyCommand()}
                  className="absolute top-1.5 right-1.5 z-10 inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded-[var(--rh-radius-sm)] text-[var(--rh-term-muted)] transition-colors hover:bg-white/10 hover:text-[var(--rh-term-fg)]"
                >
                  {copiedCmd ? (
                    <CheckIcon className="h-3 w-3 text-[var(--rh-term-green)]" aria-hidden="true" />
                  ) : (
                    <CopyIcon className="h-3 w-3" aria-hidden="true" />
                  )}
                </button>
                <div
                  className={`min-w-0 py-2 pl-2.5 pr-9 [scrollbar-width:thin] ${
                    isCollapsedOneLine || isCollapsedFourLine
                      ? 'overflow-hidden'
                      : 'max-h-[260px] overflow-auto'
                  }`}
                >
                  {renderedCmdIsAscii ? (
                    <pre
                      data-testid={`agent-hitl-cmd-preview-${approvalId}`}
                      className={`mono m-0 max-w-full p-0 text-[11px] leading-[16px] text-[var(--rh-term-fg)] ${
                        isCollapsedOneLine
                          ? 'truncate overflow-hidden whitespace-nowrap'
                          : isCollapsedFourLine
                            ? 'max-h-[64px] overflow-hidden whitespace-pre-wrap break-words'
                            : 'whitespace-pre-wrap break-words'
                      }`}
                      style={{
                        background: 'transparent',
                        border: 'none',
                        fontFamily: 'var(--rh-font-mono)',
                      }}
                    >
                      <code
                        className={`mono bg-transparent p-0 text-inherit ${
                          isCollapsedFourLine
                            ? 'line-clamp-4'
                            : isCollapsedOneLine
                              ? 'block truncate'
                              : 'block'
                        }`}
                        style={{ fontFamily: 'var(--rh-font-mono)' }}
                      >
                        {renderedCmdText}
                      </code>
                    </pre>
                  ) : (
                    <div
                      data-testid={`agent-hitl-cmd-preview-${approvalId}`}
                      className={`max-w-full p-0 text-[11px] leading-[16px] text-[var(--rh-term-fg)] ${
                        isCollapsedOneLine
                          ? 'truncate overflow-hidden whitespace-nowrap'
                          : isCollapsedFourLine
                            ? 'max-h-[64px] line-clamp-4 overflow-hidden whitespace-pre-wrap break-words'
                            : 'whitespace-pre-wrap break-words'
                      }`}
                      style={{ fontFamily: 'var(--rh-font-sans)' }}
                    >
                      {renderedCmdText}
                    </div>
                  )}
                </div>
              </div>
              {canCollapseCmd && (
                <div className="flex items-center justify-between border-t border-white/10 bg-white/[0.03] px-2.5 py-1">
                  <button
                    type="button"
                    data-testid={`agent-hitl-cmd-toggle-${approvalId}`}
                    aria-expanded={cmdExpanded}
                    onClick={() => setCmdExpanded((prev) => !prev)}
                    className="inline-flex cursor-pointer items-center gap-1 text-[10.5px] font-medium text-[var(--rh-term-muted)] transition-colors hover:text-[var(--rh-term-fg)]"
                  >
                    {cmdExpanded ? (
                      <>
                        <ChevronUpIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
                        <span>{t('core.agent.hitl.collapseCommand')}</span>
                      </>
                    ) : (
                      <>
                        <ChevronDownIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
                        <span>
                          {formattedLines.length > 1
                            ? t('core.agent.hitl.expandCommand', { count: formattedLines.length })
                            : t('core.agent.hitl.showCommand')}
                        </span>
                      </>
                    )}
                  </button>
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {isSftpChmodKind && (part.command || part.remotePath) && (
        <CodeBlock
          code={
            part.command
              ? `$ ${stripCjkInMono(part.command)}`
              : `chmod ${stripCjkInMono(part.remotePath || '')}`
          }
          data-testid={`agent-hitl-sftp-chmod-${approvalId}`}
        />
      )}

      {isSnippetManageKind && part.command && !isSsh && (
        isAsciiOnly(part.command) ? (
          <CodeBlock
            code={part.command}
            data-testid={`agent-hitl-snippet-cmd-${approvalId}`}
          />
        ) : (
          <div
            data-testid={`agent-hitl-snippet-cmd-${approvalId}`}
            className="max-h-[140px] overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] px-2.5 py-2 text-[11px] leading-[1.45] whitespace-pre-wrap break-all text-[var(--rh-term-fg)]"
            style={{ fontFamily: 'var(--rh-font-sans)' }}
          >
            {part.command}
          </div>
        )
      )}

      {isWorkflowTestStepKind && part.command && !isSsh && (
        isAsciiOnly(part.command) ? (
          <CodeBlock
            code={part.command}
            data-testid={`agent-hitl-workflow-test-cmd-${approvalId}`}
          />
        ) : (
          <div
            data-testid={`agent-hitl-workflow-test-cmd-${approvalId}`}
            className="max-h-[140px] overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] px-2.5 py-2 text-[11px] leading-[1.45] whitespace-pre-wrap break-all text-[var(--rh-term-fg)]"
            style={{ fontFamily: 'var(--rh-font-sans)' }}
          >
            {part.command}
          </div>
        )
      )}

      {part.remotePath && !isSsh && !isSftpChmodKind && (
        <div
          data-testid={`agent-hitl-sftp-path-${approvalId}`}
          className="flex min-w-0 items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 px-2.5 py-1.5 text-[11px]"
        >
          <span
            className={
              isAsciiOnly(part.remotePath)
                ? 'mono min-w-0 flex-1 truncate text-[var(--rh-text-primary)]'
                : 'min-w-0 flex-1 truncate text-[var(--rh-text-primary)]'
            }
            style={isAsciiOnly(part.remotePath) ? undefined : { fontFamily: 'var(--rh-font-sans)' }}
            title={part.remotePath}
          >
            {part.remotePath}
          </span>
          <Badge variant="neutral" className="shrink-0 px-1.5 py-0 text-[10px]">
            {t('core.agent.hitl.backupEnabled')}
          </Badge>
        </div>
      )}

      {isSubPublishKind && sp && (
        <div
          className="flex min-w-0 max-w-full flex-col gap-2 overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 p-2.5 text-[11.5px]"
          data-testid={`agent-hitl-sub-publish-${approvalId}`}
        >
          <div className="flex min-w-0 flex-wrap items-center justify-between gap-1.5">
            <span className="min-w-0 flex-1 truncate font-semibold text-[var(--rh-text-primary)]">
              {sp.profileName || sp.profileId || t('core.agent.trace.tool.sub_profile_publish')}
            </span>
            <div className="flex shrink-0 flex-wrap items-center gap-1">
              {sp.action && (
                <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                  {stripCjkInMono(sp.action)}
                </Badge>
              )}
              {typeof sp.publishVersion === 'number' && sp.publishVersion > 0 && (
                <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                  v{sp.publishVersion}
                </Badge>
              )}
              {sp.compileOk !== undefined && sp.compileOk !== null && (
                <Badge variant={sp.compileOk ? 'success' : 'danger'} className="px-1.5 py-0 text-[10px]">
                  {sp.compileOk ? t('sub.publish.compilePass') : t('sub.publish.compileFail')}
                </Badge>
              )}
              {sp.strictLocked && (
                <Badge variant="warning" className="px-1.5 py-0 text-[10px]">
                  {t('sub.publish.strictLocked')}
                </Badge>
              )}
            </div>
          </div>

          <div className="grid grid-cols-1 gap-1.5 text-[11px] sm:grid-cols-2">
            {typeof sp.nodeCount === 'number' && (
              <div className="flex items-center justify-between gap-2 rounded bg-[var(--rh-bg-surface)] px-2 py-1">
                <span className="text-[var(--rh-text-muted)]">
                  {tFallback(locale, 'sub.hitl.nodeCount', '装配节点', 'Nodes')}
                </span>
                <span className="mono font-medium text-[var(--rh-text-primary)]">
                  {sp.nodeCount}
                  {typeof sp.externalSourceCount === 'number' && sp.externalSourceCount > 0
                    ? ` (+${sp.externalSourceCount} ext)`
                    : ''}
                </span>
              </div>
            )}

            {(sp.routingProfileName || sp.routingProfileId || sp.regionAutoGroups) && (
              <div className="flex items-center justify-between gap-2 rounded bg-[var(--rh-bg-surface)] px-2 py-1">
                <span className="text-[var(--rh-text-muted)]">
                  {tFallback(locale, 'sub.hitl.routing', '分流规则', 'Routing')}
                </span>
                <span className="truncate font-medium text-[var(--rh-text-primary)]">
                  {sp.routingProfileName ||
                    sp.routingProfileId ||
                    (sp.regionAutoGroups
                      ? tFallback(locale, 'sub.hitl.regionAutoShort', '地区自动', 'Region Auto')
                      : '')}
                  {(sp.routingProfileName || sp.routingProfileId) && sp.regionAutoGroups
                    ? ` · ${tFallback(locale, 'sub.hitl.regionAutoShort', '地区自动', 'Region Auto')}`
                    : ''}
                </span>
              </div>
            )}

            {(sp.publishMode || sp.publishTarget || sp.cloudflareCustomDomain || sp.cloudflareWorkerName) && (
              <div className="flex items-center justify-between gap-2 rounded bg-[var(--rh-bg-surface)] px-2 py-1">
                <span className="text-[var(--rh-text-muted)]">
                  {tFallback(locale, 'sub.hitl.publishTarget', '发布目标', 'Target')}
                </span>
                <span className="truncate font-medium text-[var(--rh-text-primary)]">
                  {sp.publishMode === 'cloudflare_worker'
                    ? 'Cloudflare Workers'
                    : sp.publishMode === 'sftp_static'
                      ? 'SFTP'
                      : sp.publishMode === 'local_export'
                        ? t('sub.publish.modeLocalExport')
                        : sp.publishMode || ''}
                  {(() => {
                    const targetDetail =
                      sp.publishTarget || sp.cloudflareCustomDomain || sp.cloudflareWorkerName || '';
                    return targetDetail ? ` · ${targetDetail}` : '';
                  })()}
                </span>
              </div>
            )}

            {((typeof sp.externalSourceCount === 'number' && sp.externalSourceCount > 0) ||
              sp.remoteQuotaHeaderMode ||
              sp.injectRemoteQuotaNodes) && (
              <div className="flex items-center justify-between gap-2 rounded bg-[var(--rh-bg-surface)] px-2 py-1">
                <span className="text-[var(--rh-text-muted)]">
                  {tFallback(locale, 'sub.hitl.remoteQuota', '远端流量', 'Remote Quota')}
                </span>
                <span className="truncate text-[var(--rh-text-primary)]">
                  {sp.remoteQuotaHeaderMode || 'auto'}
                  {sp.injectRemoteQuotaNodes
                    ? ` · ${tFallback(locale, 'sub.hitl.quotaRowsOn', '含流量行', 'Quota Rows')}`
                    : ''}
                </span>
              </div>
            )}
          </div>

          {Array.isArray(sp.summaryLines) && sp.summaryLines.length > 0 && (
            <ul className="flex flex-col gap-0.5 rounded bg-[var(--rh-bg-surface)] px-2 py-1 text-[10.5px] text-[var(--rh-text-secondary)]">
              {sp.summaryLines.slice(0, 6).map((line, i) => (
                <li key={`${approvalId}-sp-line-${i}`} className="break-words">
                  {line}
                </li>
              ))}
            </ul>
          )}

          {sp.maskedUrl && (
            <div className="mono break-all rounded bg-[var(--rh-bg-surface)] px-2 py-1 text-[10.5px] text-[var(--rh-text-secondary)]">
              {stripCjkInMono(sp.maskedUrl)}
            </div>
          )}
        </div>
      )}

      {isConnectorRegister && cp && (
        <div
          className="flex min-w-0 max-w-full flex-col gap-2 overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 p-2.5 text-[11.5px]"
          data-testid={`agent-hitl-connector-register-${approvalId}`}
        >
          {(() => {
            const connLabel = (cp.name || cp.connectorId || '').trim();
            const showConnLabel = Boolean(connLabel) && !headerTitle.includes(connLabel);
            if (!showConnLabel && !cp.authType) return null;
            return (
              <div className="flex min-w-0 flex-wrap items-center justify-between gap-1.5">
                {showConnLabel ? (
                  <span className="min-w-0 flex-1 break-words font-semibold text-[var(--rh-text-primary)] [overflow-wrap:anywhere]">
                    {connLabel}
                  </span>
                ) : (
                  <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                    {stripCjkInMono(cp.connectorId || '')}
                  </span>
                )}
                {cp.authType && (
                  <Badge variant="neutral" className="shrink-0 text-[10px]">
                    {(() => {
                      const k = `core.connectors.authType.${cp.authType}`;
                      const v = t(k);
                      return v === k ? cp.authType : v;
                    })()}
                  </Badge>
                )}
              </div>
            );
          })()}
          {cp.baseUrl && (
            <div className="mono break-all rounded bg-[var(--rh-bg-surface)] px-2 py-1 text-[11px] text-[var(--rh-text-secondary)]">
              {stripCjkInMono(cp.baseUrl)}
            </div>
          )}
          {cp.allowedHosts && cp.allowedHosts.length > 0 && (
            <div
              className="flex min-w-0 flex-col gap-1"
              data-testid={`agent-hitl-allowed-hosts-${approvalId}`}
            >
              <span className="text-[10.5px] font-medium text-[var(--rh-text-muted)]">
                {t('core.agent.hitl.allowedHosts')}
              </span>
              <div className="flex min-w-0 flex-wrap gap-1">
                {cp.allowedHosts.map((host) => (
                  <Badge key={host} variant="primary" className="mono max-w-full gap-1 whitespace-normal break-all text-[10.5px]">
                    <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                    <span className="break-all">{stripCjkInMono(host)}</span>
                  </Badge>
                ))}
              </div>
            </div>
          )}
          {cp.authDescription && (
            <div className="min-w-0 break-words text-[11px] leading-snug text-[var(--rh-text-secondary)] [overflow-wrap:anywhere]">
              <span className="text-[var(--rh-text-muted)]">{t('core.agent.secret.authMethodLabel')}: </span>
              <span>{cp.authDescription}</span>
            </div>
          )}
          {cp.secretPaths && cp.secretPaths.length > 0 && (
            <div className="flex min-w-0 flex-wrap items-center gap-1">
              <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                {t('core.agent.hitl.secretPaths')}:
              </span>
              {cp.secretPaths.map((secretPath) => (
                <Badge key={secretPath} variant="neutral" className="mono max-w-full whitespace-normal break-all text-[10px]">
                  {stripCjkInMono(secretPath)}
                </Badge>
              ))}
            </div>
          )}
          {cp.requiresSecret !== false && status === 'pending' && (
            <div className="flex min-w-0 items-start gap-1.5 rounded bg-[var(--rh-success-soft)]/70 px-2 py-1 text-[10.5px] text-[var(--rh-success)]">
              <ShieldCheckIcon className="mt-0.5 h-3 w-3 shrink-0" />
              <span className="min-w-0 flex-1 break-words [overflow-wrap:anywhere]">
                {t('core.agent.hitl.requiresSecretHint')}
              </span>
            </div>
          )}
        </div>
      )}

      {isConnectorHttp && cp && (
        <div
          className="flex min-w-0 max-w-full flex-col gap-2 overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 p-2.5 text-[11.5px]"
          data-testid={`agent-hitl-connector-http-${approvalId}`}
        >
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <Badge
              variant={httpMethodTone}
              className="mono shrink-0 px-1.5 py-0.5 text-[10.5px] font-semibold"
              data-testid={`agent-hitl-http-method-${approvalId}`}
            >
              {stripCjkInMono(httpMethod)}
            </Badge>
            {cp.name && !headerTitle.includes(cp.name) && (
              <span className="min-w-0 flex-1 break-words font-semibold text-[var(--rh-text-primary)] [overflow-wrap:anywhere]">
                {cp.name}
              </span>
            )}
          </div>
          {(cp.url || cp.path) && (
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                {t('core.agent.hitl.targetUrl')}
              </span>
              <div className="mono break-all rounded bg-[var(--rh-bg-surface)] px-2 py-1 text-[11px] text-[var(--rh-text-primary)]">
                {stripCjkInMono(cp.url || cp.path || '')}
              </div>
            </div>
          )}
          {cp.headers && Object.keys(cp.headers).length > 0 && (
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                {t('core.agent.hitl.requestHeaders')}
              </span>
              <CodeBlock
                code={JSON.stringify(cp.headers, null, 2)}
                className="max-h-[100px] max-w-full overflow-auto p-1.5 text-[10.5px]"
              />
            </div>
          )}
          {cp.bodyPreview && (
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                {t('core.agent.hitl.requestBody')}
              </span>
              {!isAsciiOnly(cp.bodyPreview) ? (
                <div
                  className="max-h-[140px] max-w-full overflow-y-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2 text-[11px] whitespace-pre-wrap break-words text-[var(--rh-text-primary)] [overflow-wrap:anywhere]"
                  style={{ fontFamily: 'var(--rh-font-sans)' }}
                  data-testid={`agent-hitl-http-body-${approvalId}`}
                >
                  {cp.bodyPreview}
                </div>
              ) : (
                <CodeBlock
                  code={cp.bodyPreview}
                  className="max-h-[140px] max-w-full overflow-auto p-1.5 text-[10.5px]"
                  data-testid={`agent-hitl-http-body-${approvalId}`}
                />
              )}
            </div>
          )}
        </div>
      )}

      {isConnectorSkill && cp && (
        <div
          className="flex min-w-0 max-w-full flex-col gap-2 overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 p-2.5 text-[11.5px]"
          data-testid={`agent-hitl-connector-skill-${approvalId}`}
        >
          <div className="flex min-w-0 flex-col gap-0.5">
            <span className="text-[10.5px] text-[var(--rh-text-muted)]">
              {t('core.agent.hitl.skillSlug')}
            </span>
            <span
              className="mono break-all rounded bg-[var(--rh-bg-surface)] px-2 py-1 text-[11px] text-[var(--rh-brand-text)]"
              data-testid={`agent-hitl-skill-path-${approvalId}`}
            >
              {stripCjkInMono(cp.targetPath || `skills/${cp.slug || 'skill'}/SKILL.md`)}
            </span>
          </div>
          {cp.title && cp.title.trim() !== headerTitle && (
            <div className="break-words font-semibold text-[var(--rh-text-primary)] [overflow-wrap:anywhere]">
              {cp.title}
            </div>
          )}
          {cp.description && (
            <div className="break-words text-[11px] leading-snug text-[var(--rh-text-secondary)] [overflow-wrap:anywhere]">
              {cp.description}
            </div>
          )}
          {cp.contentPreview && (
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                {t('core.agent.hitl.skillPreview')}
              </span>
              <div
                className="max-h-[156px] max-w-full overflow-y-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words text-[var(--rh-text-primary)] [overflow-wrap:anywhere]"
                style={{ fontFamily: 'var(--rh-font-sans)' }}
                data-testid={`agent-hitl-skill-preview-${approvalId}`}
              >
                {cp.contentPreview}
              </div>
            </div>
          )}
        </div>
      )}

      {showMatrixSection && (
        <div
          className="flex flex-col divide-y divide-[var(--rh-border-subtle)]/75 overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]"
          data-testid={`agent-hitl-matrix-${approvalId}`}
        >
          {matrix.map((row, idx) => renderMatrixRow(row, idx, matrix.length > 1))}
        </div>
      )}

      {validationErr && (
        <Alert
          variant="danger"
          className="px-2.5 py-1.5 text-[11px] text-[var(--rh-danger)]"
          data-testid={`agent-hitl-error-${approvalId}`}
        >
          {validationErr}
        </Alert>
      )}

      {isActionable && (
        <div className="mt-0.5 flex flex-wrap items-center justify-end gap-1.5 border-t border-[var(--rh-border-subtle)]/75 pt-2">
          {isSsh && (
            <Button
              size="xs"
              variant="ghost"
              disabled={busy}
              className="mr-auto"
              aria-label={editing ? t('core.agent.hitl.cancelEdit') : t('core.agent.hitl.editCommand')}
              data-testid={`agent-hitl-edit-btn-${approvalId}`}
              onClick={() => {
                if (editing) {
                  setCmdDraft(initialCmd);
                  setValidationErr('');
                }
                setEditing(!editing);
              }}
            >
              <Edit3Icon className="h-3 w-3" />
              {editing ? t('core.agent.hitl.cancelEdit') : t('core.agent.hitl.editCommand')}
            </Button>
          )}
          <div className="flex flex-wrap items-center justify-end gap-1.5">
            <Button
              size="xs"
              variant="danger"
              disabled={busy}
              aria-label={`${t('core.agent.hitl.reject')} ${approvalId}`}
              data-testid={`agent-hitl-reject-btn-${approvalId}`}
              onClick={() => void handleRejectClick()}
            >
              <XIcon className="h-3 w-3" />
              {t('core.agent.hitl.reject')}
            </Button>
            {canGrantSessionHost && !hasWaitingCanary ? (
              <>
                <Button
                  size="xs"
                  variant="outline"
                  disabled={busy}
                  aria-label={`${t('core.agent.hitl.approveOnceSecondary')} ${approvalId}`}
                  data-testid={`agent-hitl-approve-btn-${approvalId}`}
                  data-cta-tier="secondary"
                  onClick={() => void handleApproveClick(false)}
                >
                  <CheckIcon className="h-3 w-3" />
                  <span>{t('core.agent.hitl.approveOnceSecondary')}</span>
                </Button>
                <Button
                  size="xs"
                  variant="primary"
                  disabled={busy}
                  aria-label={
                    isFlowRunKind
                      ? tFallback(
                          locale,
                          'agent.flow.hitlGrantFlowSessionPrimary',
                          '批准并本会话自动执行此流程',
                          'Approve & Auto-Run This Flow',
                        )
                      : t('core.agent.hitl.grantSessionHostPrimary')
                  }
                  data-testid={`agent-hitl-grant-session-btn-${approvalId}`}
                  data-cta-tier="primary"
                  onClick={() => void handleApproveClick(true)}
                >
                  <ShieldCheckIcon className="h-3 w-3" />
                  <span>
                    {isFlowRunKind
                      ? tFallback(
                          locale,
                          'agent.flow.hitlGrantFlowSessionPrimary',
                          '批准并本会话自动执行此流程',
                          'Approve & Auto-Run This Flow',
                        )
                      : t('core.agent.hitl.grantSessionHostPrimary')}
                  </span>
                </Button>
              </>
            ) : (
              <Button
                size="xs"
                variant={isFlowRunKind ? 'primary' : 'agent'}
                disabled={busy}
                aria-label={
                  hasWaitingCanary
                    ? t('core.agent.hitl.approveCanaryNext')
                    : isFlowRunKind
                      ? t('flow.trust.approveAndRun')
                      : `${t('core.agent.hitl.approve')} ${approvalId}`
                }
                data-testid={`agent-hitl-approve-btn-${approvalId}`}
                data-cta-tier="primary"
                onClick={() => void handleApproveClick(false)}
              >
                {isFlowRunKind ? <ShieldCheckIcon className="h-3 w-3" /> : <CheckIcon className="h-3 w-3" />}
                <span>
                  {hasWaitingCanary
                    ? t('core.agent.hitl.approveCanaryNext')
                    : isFlowRunKind
                      ? t('flow.trust.approveAndRun')
                      : t('core.agent.hitl.approve')}
                </span>
              </Button>
            )}
          </div>
        </div>
      )}
    </HitlCard>
  );
}
