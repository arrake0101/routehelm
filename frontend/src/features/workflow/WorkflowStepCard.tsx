import {
  AlertTriangleIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  BotIcon,
  CheckCircle2Icon,
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  Code2Icon,
  CopyIcon,
  DownloadIcon,
  EyeIcon,
  FileCode2Icon,
  FileTextIcon,
  FolderOpenIcon,
  GlobeIcon,
  GripVerticalIcon,
  LaptopIcon,
  Link2Icon,
  Loader2Icon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  QrCodeIcon,
  RotateCcwIcon,
  ServerIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  StarIcon,
  TableIcon,
  TerminalIcon,
  Trash2Icon,
  WorkflowIcon,
  XCircleIcon,
  XIcon,
} from 'lucide-react';
import QRCode from 'qrcode';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  CodeBlock,
  Collapsible,
  CollapsiblePanel,
  CollapsibleTrigger,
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
  Tabs,
  TabsList,
  TabsTab,
  Textarea,
  cn,
} from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import type { ConnectorConfig } from '@/lib/settings-schema';
import {
  ATOMIC_BLOCKS,
  CONCURRENCY_KEY_PRESETS,
  extractOutputValueByPath,
  flattenOutputKeys,
  isCustomNode,
  normalizeCustomNodeDef,
  type ArtifactKind,
  type ArtifactSpec,
  type BatchStrategy,
  type BlockMeta,
  type BranchCase,
  type CustomNodeDef,
  type CustomNodeInputField,
  type CustomNodeRiskLevel,
  type ExecPolicy,
  type LocalScriptMeta,
  type NodeRunState,
  type ResolveApprovalRequest,
  type ResolvedHostTarget,
  type RunDetail,
  type ScriptInterpreter,
  type ScriptSourceKind,
  type StepExecutionPlan,
  type StepLogStreamChunk,
  type StepPlanTargetKind,
  type TestStepResult,
  type ValidationIssue,
  type WorkflowAgentHandoffPayload,
  type WorkflowApprovalRequest,
  type WorkflowArtifact,
  type WorkflowDefinition,
  type WorkflowInputField,
  type WorkflowInputFieldType,
  type WorkflowNode,
  type WorkflowTarget,
} from '@/lib/workflow-types';
import { resolveStepHostTargets, summarizeRunbookStep } from './runbookAdapter';
import { VariablePicker, insertVariableAtCursor } from './VariablePicker';
import {
  isZhLocale,
  localizeTargetLabel,
  localizeWorkflowName,
  localizeWorkflowText,
} from './workflowLocalization';

export interface WorkflowStepCardProps {
  locale: string;
  workflow: WorkflowDefinition;
  node: WorkflowNode;
  index: number;
  totalCount: number;
  isExpanded: boolean;
  isSelected?: boolean;
  readOnly?: boolean;
  canMoveUp?: boolean;
  canMoveDown?: boolean;
  blocks?: BlockMeta[];
  hosts?: HostRecord[];
  workflowTargetHostIds?: string[];
  connectors?: ConnectorConfig[];
  customNodes?: CustomNodeDef[];
  allWorkflows?: WorkflowDefinition[];
  providers?: Array<{ id: string; models: string[] }>;
  plan?: StepExecutionPlan | null;
  planLoading?: boolean;
  stepTestResults?: Record<string, TestStepResult>;
  latestRun?: RunDetail | null;
  testResult?: TestStepResult | null;
  testRunning?: boolean;
  liveLogChunks?: StepLogStreamChunk[];
  nodeRunState?: NodeRunState | null;
  pendingApproval?: WorkflowApprovalRequest | null;
  resolvingApproval?: boolean;
  validationIssues?: ValidationIssue[];
  onToggleExpand: () => void;
  onUpdateNode: (patch: Partial<WorkflowNode>) => void;
  onDeleteNode: () => void;
  onDuplicateNode?: () => void;
  onMoveUp?: () => void;
  onMoveDown?: () => void;
  onOpenHostPicker?: () => void;
  onTestStep?: (
    node: WorkflowNode,
    opts?: {
      targetHostId?: string;
      confirmed?: boolean;
      approvalId?: string;
      tweakValues?: Record<string, unknown>;
    },
  ) => Promise<void> | void;
  onClearTestResult?: (nodeId: string) => void;
  onRejectStepApproval?: (approvalId: string) => Promise<void> | void;
  onResolveRunApproval?: (req: ResolveApprovalRequest) => Promise<void> | void;
  onSaveAsFavorite?: (def: CustomNodeDef) => Promise<void> | void;
  onResetOfficialDefault?: (node: WorkflowNode) => Promise<void> | void;
  onInspectLocalPath?: (path: string, isDir: boolean) => Promise<LocalScriptMeta>;
  onPickLocalPath?: (mode: 'file' | 'dir') => Promise<string>;
  onRerunFromNode?: (nodeId: string) => void;
  onAskAgentRescue?: (payload: WorkflowAgentHandoffPayload) => void;
  dragHandleProps?: React.HTMLAttributes<HTMLButtonElement>;
}

const NONE_SENTINEL = '__routehelm_none__';
const PREVIEW_MAX_LINES = 4;
const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'] as const;
const ARTIFACT_KINDS: ArtifactKind[] = ['url_copy', 'qr', 'metrics_table', 'text_file'];
const TARGET_OPTIONS: WorkflowTarget[] = ['host', 'connector', 'local', 'ai', 'memory'];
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
const READONLY_AI_TOOLS = [
  'vps_facts_read',
  'logs_search',
  'read_skill',
  'workflow_list',
  'updater_check',
] as const;

type ScriptEditorSourceTab = ScriptSourceKind | 'subflow';

function deepClone<T>(v: T): T {
  return JSON.parse(JSON.stringify(v)) as T;
}

function isPureAscii(text: string): boolean {
  return Array.from(text).every((ch) => ch.charCodeAt(0) <= 0x7f);
}

async function copyTextSafe(text: string): Promise<void> {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      // ignore clipboard restrictions
    }
  }
}

function downloadTextFile(filename: string, content: string): void {
  if (typeof document === 'undefined' || typeof URL === 'undefined' || !URL.createObjectURL) return;
  const blob = new Blob([content], { type: 'text/plain;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename || 'artifact.txt';
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function formatOutputSample(val: unknown): string {
  if (val === null || val === undefined) return '';
  if (typeof val === 'string') return val.length > 160 ? `${val.slice(0, 157)}...` : val;
  if (typeof val === 'number' || typeof val === 'boolean') return String(val);
  try {
    const s = JSON.stringify(val);
    return s.length > 160 ? `${s.slice(0, 157)}...` : s;
  } catch {
    return String(val);
  }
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

interface InlineVarFieldProps {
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
  pickerTestId?: string;
}

function InlineVarField({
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
  pickerTestId,
}: InlineVarFieldProps): React.ReactElement {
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
            testId={pickerTestId}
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

/** Pure-JS offline SVG QR & delivery artifact card (0 CDN, Light/Dark quiet zone). */
function InlineArtifactCard({
  artifact,
  locale,
}: {
  artifact: WorkflowArtifact;
  locale: string;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [svgDataUri, setSvgDataUri] = useState('');
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    let cancelled = false;
    if (artifact.kind !== 'qr' || !artifact.value) {
      setSvgDataUri('');
      return;
    }
    void QRCode.toString(artifact.value, {
      type: 'svg',
      margin: 2,
      width: 144,
      errorCorrectionLevel: 'M',
      color: { dark: '#111827', light: '#ffffff' },
    })
      .then((svg) => {
        if (!cancelled) {
          setSvgDataUri(`data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`);
        }
      })
      .catch(() => {
        if (!cancelled) setSvgDataUri('');
      });
    return () => {
      cancelled = true;
    };
  }, [artifact.kind, artifact.value]);

  const handleCopy = () => {
    void copyTextSafe(artifact.value);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1400);
  };

  if (artifact.kind === 'metrics_table') {
    const rows = Array.isArray(artifact.rows) ? artifact.rows : [];
    const cols =
      Array.isArray(artifact.columns) && artifact.columns.length > 0
        ? artifact.columns
        : Array.from(new Set(rows.flatMap((r) => Object.keys(r))));
    return (
      <div
        className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5"
        data-testid={`step-artifact-${artifact.id}`}
      >
        <div className="flex items-center gap-1.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
          <TableIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
          <span>{artifact.title}</span>
        </div>
        {rows.length === 0 ? (
          <div className="text-[11px] text-[var(--rh-text-muted)]">-</div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left text-[11px]">
              <thead>
                <tr className="border-b border-[var(--rh-border-subtle)] text-[var(--rh-text-muted)]">
                  {cols.map((c) => (
                    <th key={c} className="px-2 py-1 font-medium">
                      {c}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {rows.map((row, idx) => (
                  <tr key={idx} className="border-b border-[var(--rh-border-subtle)]/50">
                    {cols.map((c) => {
                      const text = formatOutputSample(row[c]);
                      return (
                        <td
                          key={c}
                          className={cn(
                            'px-2 py-1 text-[var(--rh-text-primary)]',
                            text && isPureAscii(text) && 'mono',
                          )}
                        >
                          {text && isPureAscii(text) ? stripCjkInMono(text) : text || '-'}
                        </td>
                      );
                    })}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    );
  }

  return (
    <div
      className="flex flex-col gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5"
      data-testid={`step-artifact-${artifact.id}`}
    >
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
          {artifact.kind === 'qr' ? (
            <QrCodeIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
          ) : artifact.kind === 'text_file' ? (
            <FileTextIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
          ) : (
            <Link2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
          )}
          <span className="truncate">{artifact.title}</span>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {artifact.kind === 'text_file' && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              onClick={() => downloadTextFile(artifact.filename || 'output.txt', artifact.value)}
            >
              <DownloadIcon className="h-3 w-3" />
              <span>{t('workflow.artifact.download')}</span>
            </Button>
          )}
          <Button type="button" size="xs" variant="outline" onClick={handleCopy}>
            {copied ? (
              <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
            ) : (
              <CopyIcon className="h-3 w-3" />
            )}
            <span>{copied ? t('core.agent.action.copied') : t('workflow.artifact.copyUrl')}</span>
          </Button>
        </div>
      </div>

      {artifact.kind === 'qr' && svgDataUri && (
        <div className="flex justify-center">
          <div className="inline-flex rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-white p-2">
            <img
              src={svgDataUri}
              alt={artifact.title}
              width={144}
              height={144}
              className="block h-[144px] w-[144px]"
              data-testid={`step-artifact-qr-img-${artifact.id}`}
            />
          </div>
        </div>
      )}

      {artifact.value && (
        <div
          className={cn(
            'max-h-[120px] overflow-auto rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)] px-2 py-1.5 text-[11px] break-all whitespace-pre-wrap text-[var(--rh-text-secondary)]',
            isPureAscii(artifact.value) && 'mono',
          )}
        >
          {isPureAscii(artifact.value) ? stripCjkInMono(artifact.value) : artifact.value}
        </div>
      )}
    </div>
  );
}

/** Inline Zero-Trust approval gate shown inside Block 3 for TestStep or full-run pause. */
function InlineStepApprovalGate({
  nodeId,
  approval,
  locale,
  hosts,
  busy,
  onApprove,
  onReject,
}: {
  nodeId: string;
  approval: WorkflowApprovalRequest;
  locale: string;
  hosts: HostRecord[];
  busy: boolean;
  onApprove: (tweakValues: Record<string, unknown>) => Promise<void> | void;
  onReject: () => Promise<void> | void;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [tweaks, setTweaks] = useState<Record<string, unknown>>(() => ({
    ...(approval.currentValues ?? {}),
  }));
  const [submitting, setSubmitting] = useState(false);
  const [err, setErr] = useState('');

  useEffect(() => {
    setTweaks({ ...(approval.currentValues ?? {}) });
    setErr('');
  }, [approval.approvalId, approval.currentValues]);

  const handleAction = async (approve: boolean) => {
    setSubmitting(true);
    setErr('');
    try {
      if (approve) {
        await onApprove(tweaks);
      } else {
        await onReject();
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setSubmitting(false);
    }
  };

  const fields = approval.tweakFields ?? [];

  return (
    <div
      className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/55 p-3"
      data-testid={`runbook-step-approval-${nodeId}`}
    >
      <div className="flex items-start gap-2">
        <ShieldAlertIcon className="mt-0.5 h-4 w-4 shrink-0 text-[var(--rh-warning)]" />
        <div className="min-w-0 flex-1">
          <div className="text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
            {t('workflow.step.approvalGateTitle')}
          </div>
          <div className="mt-0.5 text-[11.5px] text-[var(--rh-text-secondary)]">
            {approval.summary || t('workflow.step.approvalGateDesc')}
          </div>
        </div>
      </div>

      {approval.command && (
        <CodeBlock
          code={stripCjkInMono(approval.command)}
          className="max-h-[140px] overflow-auto text-[11px]"
          data-testid={`runbook-step-approval-cmd-${nodeId}`}
        />
      )}

      {(approval.scriptPath ||
        approval.scriptSha256 ||
        (approval.envKeys && approval.envKeys.length > 0)) && (
        <div className="flex flex-wrap items-center gap-1.5 text-[10.5px]">
          {approval.scriptPath && (
            <Badge variant="neutral" className={cn(isPureAscii(approval.scriptPath) && 'mono')}>
              {isPureAscii(approval.scriptPath)
                ? stripCjkInMono(approval.scriptPath)
                : approval.scriptPath}
            </Badge>
          )}
          {approval.scriptSha256 && (
            <Badge
              variant="warning"
              className="mono"
              data-testid={`runbook-step-approval-sha-${nodeId}`}
            >
              SHA-256: {stripCjkInMono(approval.scriptSha256.slice(0, 16))}...
            </Badge>
          )}
          {approval.interpreter && (
            <Badge variant="neutral" className="mono">
              {stripCjkInMono(approval.interpreter)}
            </Badge>
          )}
          {approval.envKeys && approval.envKeys.length > 0 && (
            <Badge variant="neutral" className="mono">
              ENV: {stripCjkInMono(approval.envKeys.join(', '))}
            </Badge>
          )}
        </div>
      )}

      {fields.length > 0 && (
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
          {fields.map((f) => {
            const val = tweaks[f.key] ?? f.defaultValue ?? '';
            const label = localizeWorkflowText(f.label || f.key, locale);
            if (f.type === 'boolean') {
              return (
                <label
                  key={f.key}
                  className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5 text-[11.5px]"
                >
                  <span>{label}</span>
                  <Switch
                    checked={Boolean(val)}
                    aria-label={label}
                    onCheckedChange={(checked) => setTweaks((p) => ({ ...p, [f.key]: checked }))}
                  />
                </label>
              );
            }
            if (f.type === 'host') {
              return (
                <label key={f.key} className="flex flex-col gap-1 text-[11.5px]">
                  <span>{label}</span>
                  <Select
                    value={typeof val === 'string' ? val : ''}
                    onValueChange={(v) => v && setTweaks((p) => ({ ...p, [f.key]: v }))}
                  >
                    <SelectTrigger aria-label={label}>
                      <SelectValue>
                        {hosts.find((h) => h.id === val)?.name || String(val || '-')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      {hosts.map((h) => (
                        <SelectItem key={h.id} value={h.id}>
                          {h.name}
                        </SelectItem>
                      ))}
                    </SelectPopup>
                  </Select>
                </label>
              );
            }
            return (
              <label key={f.key} className="flex flex-col gap-1 text-[11.5px]">
                <span>{label}</span>
                <Input
                  aria-label={label}
                  data-testid={`runbook-step-approval-tweak-${f.key}`}
                  value={val === undefined || val === null ? '' : String(val)}
                  onChange={(e) => setTweaks((p) => ({ ...p, [f.key]: e.target.value }))}
                />
              </label>
            );
          })}
        </div>
      )}

      {err && (
        <Alert variant="danger" className="text-[11px]">
          {err}
        </Alert>
      )}

      <div className="flex flex-wrap items-center justify-end gap-2">
        <Button
          type="button"
          size="xs"
          variant="outline"
          disabled={busy || submitting}
          data-testid={`runbook-step-reject-approval-${nodeId}`}
          onClick={() => void handleAction(false)}
        >
          <XCircleIcon className="h-3.5 w-3.5" />
          <span>{t('workflow.step.rejectTestBtn')}</span>
        </Button>
        <Button
          type="button"
          size="xs"
          variant="primary"
          disabled={busy || submitting}
          data-testid={`runbook-step-approve-approval-${nodeId}`}
          onClick={() => void handleAction(true)}
        >
          {busy || submitting ? (
            <Loader2Icon className="h-3.5 w-3.5 animate-spin motion-reduce:animate-none" />
          ) : (
            <CheckCircle2Icon className="h-3.5 w-3.5" />
          )}
          <span>{t('workflow.step.approveAndRunBtn')}</span>
        </Button>
      </div>
    </div>
  );
}

/** Build a reusable favorite CustomNodeDef from a custom step or atomic action step. */
function buildFavoriteFromNode(
  node: WorkflowNode,
  effectiveCustomDef: CustomNodeDef | null,
  isZh: boolean,
): CustomNodeDef {
  if (effectiveCustomDef) {
    const cloned = normalizeCustomNodeDef(deepClone(effectiveCustomDef));
    const baseSlug = cloned.id.replace(/^(official|inline)\./, '').replace(/[^a-z0-9_-]+/gi, '_');
    return {
      ...cloned,
      id: `fav_${baseSlug || 'step'}_${Date.now().toString(36)}`,
      name: node.label || cloned.name,
      origin: 'user',
    };
  }
  const cfg = node.config ?? {};
  const id = `fav_${node.type.replace(/[^a-z0-9]+/g, '_')}_${Date.now().toString(36)}`;
  if (node.type === 'local.exec') {
    return normalizeCustomNodeDef({
      id,
      version: 1,
      name: node.label || (isZh ? '本机常用步骤' : 'Local Favorite Step'),
      description: node.ruleSummary || '',
      category: 'local',
      origin: 'user',
      riskLevel: cfg.readOnlyProbe ? 'read_only' : 'local_confirm',
      defaultTarget: 'local',
      inputs: [],
      runner: {
        kind: 'script_local',
        source: {
          kind: 'inline',
          inlineScript: String(cfg.command ?? ''),
          interpreter: 'auto',
          convertCrlfToLf: true,
        },
        timeoutSec: Number(cfg.timeoutSec ?? 45),
      },
      outputs: [
        { key: 'stdout', label: '标准输出', labelEn: 'Stdout', type: 'string', extractor: 'stdout' },
      ],
    });
  }
  return normalizeCustomNodeDef({
    id,
    version: 1,
    name: node.label || (isZh ? '远端常用步骤' : 'Remote Favorite Step'),
    description: node.ruleSummary || '',
    category: 'remote',
    origin: 'user',
    riskLevel: cfg.requiresApproval ? 'write_confirm' : 'read_only',
    defaultTarget: node.target || 'host',
    inputs: [],
    runner: {
      kind: 'script_remote',
      source: {
        kind: 'inline',
        inlineScript: String(cfg.script ?? cfg.command ?? cfg.template ?? 'uname -a'),
        interpreter: 'sh',
        convertCrlfToLf: true,
      },
      timeoutSec: Number(cfg.timeoutSec ?? 60),
    },
    outputs: [
      { key: 'stdout', label: '标准输出', labelEn: 'Stdout', type: 'string', extractor: 'stdout' },
    ],
  });
}

export function WorkflowStepCard({
  locale,
  workflow,
  node,
  index,
  totalCount,
  isExpanded,
  isSelected = false,
  readOnly = false,
  canMoveUp,
  canMoveDown,
  blocks = ATOMIC_BLOCKS,
  hosts = [],
  workflowTargetHostIds,
  connectors = [],
  customNodes = [],
  allWorkflows = [],
  providers = [],
  plan = null,
  planLoading = false,
  stepTestResults,
  latestRun = null,
  testResult = null,
  testRunning = false,
  liveLogChunks = [],
  nodeRunState = null,
  pendingApproval = null,
  resolvingApproval = false,
  validationIssues = [],
  onToggleExpand,
  onUpdateNode,
  onDeleteNode,
  onDuplicateNode,
  onMoveUp,
  onMoveDown,
  onOpenHostPicker,
  onTestStep,
  onClearTestResult,
  onRejectStepApproval,
  onResolveRunApproval,
  onSaveAsFavorite,
  onResetOfficialDefault,
  onInspectLocalPath,
  onPickLocalPath,
  onRerunFromNode,
  onAskAgentRescue,
  dragHandleProps,
}: WorkflowStepCardProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const isZh = isZhLocale(locale);
  const isTemplateDerived = Boolean(workflow.templateId || workflow.isOfficial);

  const [hostPopoverOpen, setHostPopoverOpen] = useState(false);
  const [fullScriptOpen, setFullScriptOpen] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [testTab, setTestTab] = useState<'logs' | 'output' | 'artifacts'>('output');
  const [favoritedNotice, setFavoritedNotice] = useState(false);
  const [savingFavorite, setSavingFavorite] = useState(false);
  const [resettingDefault, setResettingDefault] = useState(false);
  const [localMeta, setLocalMeta] = useState<LocalScriptMeta | null>(null);
  const [inspectingLocal, setInspectingLocal] = useState(false);
  const [inspectError, setInspectError] = useState('');
  const [copiedVarKey, setCopiedVarKey] = useState('');

  const effectiveWorkflowHostIds = workflowTargetHostIds ?? workflow.targetHostIds ?? [];
  const nodeConfig = (node.config ?? {}) as Record<string, unknown>;
  const customNodeId =
    node.customNodeId ||
    (typeof nodeConfig.customNodeId === 'string' ? nodeConfig.customNodeId : '');

  const effectiveCustomDef = useMemo<CustomNodeDef | null>(() => {
    if (!isCustomNode(node)) return null;
    if (node.inlineDef) return node.inlineDef;
    if (customNodeId) {
      return customNodes.find((c) => c.id === customNodeId) ?? null;
    }
    return null;
  }, [node, customNodeId, customNodes]);

  const summary = useMemo(
    () =>
      summarizeRunbookStep(node, {
        locale,
        hosts,
        connectors,
        customNodes,
        isTemplateDerived,
        workflowTargetHostIds: effectiveWorkflowHostIds,
        plan,
      }),
    [node, locale, hosts, connectors, customNodes, isTemplateDerived, effectiveWorkflowHostIds, plan],
  );

  const targetKind: StepPlanTargetKind =
    plan?.targetKind ?? inferTargetKind(node, effectiveCustomDef);

  const resolvedHosts = useMemo<ResolvedHostTarget[]>(() => {
    if (plan && plan.resolvedHosts.length > 0) {
      return plan.resolvedHosts;
    }
    if (targetKind !== 'host') return [];
    return resolveStepHostTargets({ targetHostIds: effectiveWorkflowHostIds }, node, hosts);
  }, [plan, targetKind, effectiveWorkflowHostIds, node, hosts]);

  const primaryHost = resolvedHosts.find((h) => !h.missing) ?? resolvedHosts[0] ?? null;
  const isHostOverridden = Boolean(node.hostId?.trim());

  const inheritedHostNames = useMemo(() => {
    return effectiveWorkflowHostIds
      .map((id) => hosts.find((h) => h.id === id)?.name || id)
      .filter(Boolean);
  }, [effectiveWorkflowHostIds, hosts]);

  const updateConfig = (patch: Record<string, unknown>) => {
    const nextCfg = { ...nodeConfig, ...patch };
    onUpdateNode({ config: nextCfg, params: nextCfg });
  };

  const updatePolicy = (patch: Partial<ExecPolicy>) => {
    onUpdateNode({
      policy: {
        ...(node.policy ?? {}),
        ...patch,
      },
    });
  };

  /** Single-source host binding via Block 1 badge (clears legacy targetHostId/hostRef noise). */
  const handleSelectTargetHost = (nextHostId: string | undefined) => {
    const nextCfg = { ...nodeConfig };
    delete nextCfg.targetHostId;
    if (
      nextCfg.inputValues &&
      typeof nextCfg.inputValues === 'object' &&
      !Array.isArray(nextCfg.inputValues) &&
      'targetHostId' in (nextCfg.inputValues as Record<string, unknown>)
    ) {
      const cleanedInputs = { ...(nextCfg.inputValues as Record<string, unknown>) };
      delete cleanedInputs.targetHostId;
      nextCfg.inputValues = cleanedInputs;
    }
    if (nextHostId) {
      nextCfg.hostRef = nextHostId;
    } else {
      delete nextCfg.hostRef;
    }
    onUpdateNode({
      hostId: nextHostId || undefined,
      config: nextCfg,
      params: nextCfg,
    });
    setHostPopoverOpen(false);
  };

  /** Copy-on-Insert mutation helper: edits node.inlineDef directly without mutating global presets. */
  const updateInlineDef = (updater: (prev: CustomNodeDef) => CustomNodeDef) => {
    const base: CustomNodeDef = effectiveCustomDef
      ? normalizeCustomNodeDef(deepClone(effectiveCustomDef))
      : normalizeCustomNodeDef({
          id: customNodeId || `inline.${node.id}`,
          version: 1,
          name: node.label || node.id,
          description: node.ruleSummary || '',
          category: 'remote',
          origin: 'user',
          riskLevel: 'write_confirm',
          defaultTarget: node.target || 'host',
          inputs: [],
          runner: {
            kind: 'script_remote',
            source: { kind: 'inline', inlineScript: '', interpreter: 'sh', convertCrlfToLf: true },
            timeoutSec: 90,
          },
          outputs: [],
        });
    const next = normalizeCustomNodeDef(updater(base));
    onUpdateNode({
      inlineDef: next,
      target: next.defaultTarget || node.target,
    });
  };

  // Switch active test tab intelligently when testResult arrives
  useEffect(() => {
    if (!testResult) return;
    if (testResult.artifacts && testResult.artifacts.length > 0) {
      setTestTab('artifacts');
    } else if (testResult.status === 'failed') {
      setTestTab('logs');
    } else if (testResult.output && Object.keys(testResult.output).length > 0) {
      setTestTab('output');
    } else {
      setTestTab('logs');
    }
  }, [testResult?.runId, testResult?.status]);

  // Visual status dot across live TestStep & Run state
  const activeStatus = useMemo<'running' | 'passed' | 'failed' | 'waiting_approval' | 'idle'>(
    () => {
      if (testRunning) return 'running';
      if (testResult?.status === 'waiting_approval' || pendingApproval?.status === 'pending') {
        return 'waiting_approval';
      }
      if (testResult?.status === 'failed') return 'failed';
      if (testResult?.status === 'completed') return 'passed';
      const rs = (nodeRunState?.status || '').toLowerCase();
      if (rs === 'running') return 'running';
      if (rs === 'waiting_hitl' || rs === 'waiting_gate' || rs === 'waiting_approval') {
        return 'waiting_approval';
      }
      if (rs === 'failed' || rs === 'fail' || rs === 'error') return 'failed';
      if (rs === 'passed' || rs === 'pass' || rs === 'succeeded' || rs === 'completed') {
        return 'passed';
      }
      return 'idle';
    },
    [testRunning, testResult, pendingApproval, nodeRunState],
  );

  const statusDotClass =
    activeStatus === 'passed'
      ? 'bg-[var(--rh-success)]'
      : activeStatus === 'failed'
        ? 'bg-[var(--rh-danger)]'
        : activeStatus === 'running'
          ? 'bg-[var(--rh-primary)] animate-pulse motion-reduce:animate-none'
          : activeStatus === 'waiting_approval'
            ? 'bg-[var(--rh-warning)]'
            : 'bg-[var(--rh-border-strong)]';

  const testApproval: WorkflowApprovalRequest | null =
    testResult?.status === 'waiting_approval' && testResult.approval
      ? testResult.approval
      : null;
  const activeApproval =
    testApproval ?? (pendingApproval?.status === 'pending' ? pendingApproval : null);
  const isTestApproval = Boolean(testApproval);

  const showUp = canMoveUp !== undefined ? canMoveUp : index > 0;
  const showDown = canMoveDown !== undefined ? canMoveDown : index < totalCount - 1;

  const outputEntries = useMemo(() => {
    if (!testResult?.output || Object.keys(testResult.output).length === 0) return [];
    const keys =
      testResult.outputKeys && testResult.outputKeys.length > 0
        ? testResult.outputKeys
        : flattenOutputKeys(testResult.output);
    return keys.map((k) => ({
      key: k,
      token: `{{steps.${node.id}.output.${k}}}`,
      value: formatOutputSample(extractOutputValueByPath(testResult.output, k)),
    }));
  }, [testResult, node.id]);

  // Block 2 transparent execution preview calculation
  const fallbackPreview = useMemo(
    () => deriveFallbackExactContent(node, effectiveCustomDef, locale),
    [node, effectiveCustomDef, locale],
  );
  const rawPlanExactContent = plan?.exactContent?.trim() ?? '';
  const exactContent = (
    rawPlanExactContent
      ? plan?.exactContentKind === 'approval' || plan?.exactContentKind === 'ai_prompt'
        ? localizeWorkflowText(rawPlanExactContent, locale)
        : rawPlanExactContent
      : fallbackPreview.content ?? ''
  ).trim();
  const previewTargetPath = plan?.targetPath ?? fallbackPreview.targetPath;
  const previewHttpMethod = plan?.httpMethod ?? fallbackPreview.httpMethod;
  const previewHttpUrl = plan?.httpUrl ?? fallbackPreview.httpUrl;
  const previewSummary = plan?.actionSummary?.trim() || summary.primaryLine;
  const previewWarnings = plan?.warnings ?? [];
  const exactLines = useMemo(() => (exactContent ? exactContent.split(/\r?\n/) : []), [exactContent]);
  const hiddenLineCount = Math.max(0, exactLines.length - PREVIEW_MAX_LINES);
  const visibleContent =
    fullScriptOpen || hiddenLineCount === 0
      ? exactContent
      : exactLines.slice(0, PREVIEW_MAX_LINES).join('\n');
  const hasRedactedMarker =
    exactContent.includes('[已加密注入]') ||
    exactContent.includes('[VAULT_SECRET]') ||
    exactContent.includes('[REDACTED]');

  const requiresConfirm = plan ? plan.requiresApproval : summary.requiresConfirm;
  const connectorName = useMemo(() => {
    const cid = String(nodeConfig.connectorId ?? '');
    if (!cid) return '';
    return connectors.find((c) => c.id === cid)?.name || cid;
  }, [nodeConfig.connectorId, connectors]);

  const handleSaveFavoriteClick = async () => {
    if (!onSaveAsFavorite) return;
    setSavingFavorite(true);
    try {
      const fav = buildFavoriteFromNode(node, effectiveCustomDef, isZh);
      await onSaveAsFavorite(fav);
      setFavoritedNotice(true);
      window.setTimeout(() => setFavoritedNotice(false), 2200);
    } finally {
      setSavingFavorite(false);
    }
  };

  const handleResetDefaultClick = async () => {
    if (!onResetOfficialDefault) return;
    setResettingDefault(true);
    try {
      await onResetOfficialDefault(node);
    } finally {
      setResettingDefault(false);
    }
  };

  const latestNodeRef = useRef(node);
  latestNodeRef.current = node;
  const latestCustomDefRef = useRef(effectiveCustomDef);
  latestCustomDefRef.current = effectiveCustomDef;
  const latestOnUpdateNodeRef = useRef(onUpdateNode);
  latestOnUpdateNodeRef.current = onUpdateNode;
  const inspectReqSeqRef = useRef(0);

  const runInspectLocal = async (targetPath: string, isDir: boolean) => {
    const cleanPath = targetPath.trim();
    if (!onInspectLocalPath || !cleanPath) return;
    const nodeIdAtStart = latestNodeRef.current.id;
    const reqSeq = ++inspectReqSeqRef.current;
    setInspectingLocal(true);
    setInspectError('');
    try {
      const meta = await onInspectLocalPath(cleanPath, isDir);
      if (latestNodeRef.current.id !== nodeIdAtStart || inspectReqSeqRef.current !== reqSeq) {
        return;
      }
      setLocalMeta(meta);
      if (meta.error) {
        setInspectError(meta.error);
      } else if (
        meta.detectedInterpreter &&
        INTERPRETERS.includes(meta.detectedInterpreter as ScriptInterpreter)
      ) {
        const curNode = latestNodeRef.current;
        const curDef = latestCustomDefRef.current;
        const base: CustomNodeDef = curDef
          ? normalizeCustomNodeDef(deepClone(curDef))
          : normalizeCustomNodeDef({
              id: customNodeId || `inline.${curNode.id}`,
              version: 1,
              name: curNode.label || curNode.id,
              description: curNode.ruleSummary || '',
              category: 'remote',
              origin: 'user',
              riskLevel: 'write_confirm',
              defaultTarget: curNode.target || 'host',
              inputs: [],
              runner: {
                kind: 'script_remote',
                source: {
                  kind: isDir ? 'local_bundle' : 'local_file',
                  interpreter: 'sh',
                  convertCrlfToLf: true,
                },
                timeoutSec: 90,
              },
              outputs: [],
            });
        const next = normalizeCustomNodeDef({
          ...base,
          runner: {
            ...base.runner,
            source: {
              kind: base.runner.source?.kind ?? (isDir ? 'local_bundle' : 'local_file'),
              ...(base.runner.source ?? {}),
              ...(isDir ? { localDir: cleanPath } : { localPath: cleanPath }),
              interpreter: meta.detectedInterpreter as ScriptInterpreter,
            },
          },
        });
        latestOnUpdateNodeRef.current({
          inlineDef: next,
          target: next.defaultTarget || curNode.target,
        });
      }
    } catch (e) {
      if (latestNodeRef.current.id === nodeIdAtStart && inspectReqSeqRef.current === reqSeq) {
        setInspectError(e instanceof Error ? e.message : String(e));
      }
    } finally {
      if (inspectReqSeqRef.current === reqSeq) {
        setInspectingLocal(false);
      }
    }
  };

  // Block 1 Target Badge renderer (clickable real host selector for host steps!)
  const renderTargetBadge = (): React.ReactNode => {
    if (targetKind === 'host') {
      const missingHost = !primaryHost || primaryHost.missing;
      const safeAddr = primaryHost?.address ? stripCjkInMono(primaryHost.address) : '';
      return (
        <Popover open={hostPopoverOpen} onOpenChange={setHostPopoverOpen}>
          <PopoverTrigger
            disabled={readOnly}
            data-testid={`runbook-step-target-badge-${node.id}`}
            aria-label={
              missingHost
                ? t('workflow.card.hostMissing')
                : `${primaryHost.name}${safeAddr ? ` ${safeAddr}` : ''}`
            }
            className={cn(
              'inline-flex max-w-[300px] cursor-pointer items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] disabled:cursor-default',
              missingHost
                ? 'border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] text-[var(--rh-warning)] hover:bg-[var(--rh-warning-soft)]/80'
                : isHostOverridden
                  ? 'border-[var(--rh-primary)]/50 bg-[var(--rh-primary-soft)]/60 text-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]'
                  : 'border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-primary)] hover:border-[var(--rh-primary)]/60',
            )}
          >
            {missingHost ? (
              <>
                <AlertTriangleIcon className="h-3 w-3 shrink-0" />
                <span className="truncate">{t('workflow.card.hostMissing')}</span>
              </>
            ) : (
              <>
                <ServerIcon className="h-3 w-3 shrink-0 text-[var(--rh-primary)]" />
                <span className="truncate">{primaryHost.name}</span>
                {safeAddr && (
                  <>
                    <span aria-hidden="true" className="text-[var(--rh-text-muted)]">
                      ·
                    </span>
                    <span className="mono shrink-0 text-[10.5px] text-[var(--rh-text-secondary)]">
                      {safeAddr}
                    </span>
                  </>
                )}
                {resolvedHosts.length > 1 && (
                  <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                    +{resolvedHosts.length - 1}
                  </span>
                )}
                <span className="shrink-0 rounded bg-[var(--rh-bg-surface)]/80 px-1 text-[9.5px] text-[var(--rh-text-muted)]">
                  {isHostOverridden ? t('workflow.card.overrideTag') : t('workflow.card.inheritedTag')}
                </span>
              </>
            )}
          </PopoverTrigger>

          <PopoverPopup
            side="bottom"
            align="start"
            className="w-[290px] p-1.5"
            data-testid={`runbook-step-host-picker-popup-${node.id}`}
          >
            <div className="flex flex-col gap-1">
              <button
                type="button"
                data-testid={`runbook-step-host-follow-${node.id}`}
                onClick={() => handleSelectTargetHost(undefined)}
                className={cn(
                  'flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2.5 py-1.5 text-left text-[12px] transition-colors',
                  !isHostOverridden
                    ? 'bg-[var(--rh-primary-soft)]/70 font-medium text-[var(--rh-primary)]'
                    : 'text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-subtle)]',
                )}
              >
                <span className="min-w-0 flex-1">
                  <span className="block truncate">{t('workflow.card.followFlowHost')}</span>
                  {inheritedHostNames.length > 0 && (
                    <span className="block truncate text-[10.5px] text-[var(--rh-text-muted)]">
                      {inheritedHostNames.join(', ')}
                    </span>
                  )}
                </span>
                {!isHostOverridden && <CheckIcon className="h-3.5 w-3.5 shrink-0" />}
              </button>

              <div className="border-t border-[var(--rh-border-subtle)] px-2 pt-1.5 text-[10.5px] font-medium text-[var(--rh-text-muted)]">
                {t('workflow.card.overrideHost')}
              </div>

              {hosts.length === 0 ? (
                <div className="px-2.5 py-2 text-[11px] text-[var(--rh-text-muted)]">
                  {t('workflow.hostsBar.unbound')}
                </div>
              ) : (
                <div className="flex max-h-[210px] flex-col gap-0.5 overflow-y-auto">
                  {hosts.map((h) => {
                    const selected = isHostOverridden && node.hostId === h.id;
                    const addr = stripCjkInMono(`${h.host}${h.port && h.port !== 22 ? `:${h.port}` : ''}`);
                    return (
                      <button
                        key={h.id}
                        type="button"
                        data-testid={`runbook-step-host-pick-${node.id}-${h.id}`}
                        onClick={() => handleSelectTargetHost(h.id)}
                        className={cn(
                          'flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2.5 py-1.5 text-left text-[12px] transition-colors',
                          selected
                            ? 'bg-[var(--rh-primary-soft)]/70 font-medium text-[var(--rh-primary)]'
                            : 'text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-subtle)]',
                        )}
                      >
                        <span className="min-w-0 flex-1">
                          <span className="block truncate">{h.name}</span>
                          {addr && (
                            <span className="mono block truncate text-[10px] text-[var(--rh-text-muted)]">
                              {addr}
                            </span>
                          )}
                        </span>
                        {selected && <CheckIcon className="h-3.5 w-3.5 shrink-0" />}
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          </PopoverPopup>
        </Popover>
      );
    }

    if (targetKind === 'local') {
      return (
        <Badge
          variant="warning"
          className="gap-1 px-2 py-0.5 text-[10.5px]"
          data-testid={`runbook-step-target-badge-${node.id}`}
        >
          <LaptopIcon className="h-3 w-3 shrink-0" />
          <span>{t('workflow.card.targetLocal')}</span>
        </Badge>
      );
    }
    if (targetKind === 'connector') {
      return (
        <Badge
          variant="primary"
          className="gap-1 px-2 py-0.5 text-[10.5px]"
          data-testid={`runbook-step-target-badge-${node.id}`}
        >
          <GlobeIcon className="h-3 w-3 shrink-0" />
          <span>{connectorName || t('workflow.card.targetConnector')}</span>
        </Badge>
      );
    }
    if (targetKind === 'ai') {
      return (
        <Badge
          variant="agent"
          className="gap-1 px-2 py-0.5 text-[10.5px]"
          data-testid={`runbook-step-target-badge-${node.id}`}
        >
          <BotIcon className="h-3 w-3 shrink-0" />
          <span>{t('workflow.card.targetAi')}</span>
        </Badge>
      );
    }
    return (
      <Badge
        variant="neutral"
        className="gap-1 px-2 py-0.5 text-[10.5px]"
        data-testid={`runbook-step-target-badge-${node.id}`}
      >
        <WorkflowIcon className="h-3 w-3 shrink-0" />
        <span>{t('workflow.card.targetControl')}</span>
      </Badge>
    );
  };

  // Inline Edit Mode for Custom/Official steps (NO duplicate target host input!)
  const renderCustomNodeInlineEditor = (): React.ReactNode => {
    const def = effectiveCustomDef;
    const runner = def?.runner ?? {
      kind: 'script_remote' as const,
      source: { kind: 'inline' as const, inlineScript: '', interpreter: 'sh' as const },
    };
    const src = runner.source;
    const activeSourceTab: ScriptEditorSourceTab =
      runner.kind === 'subflow' ? 'subflow' : (src?.kind ?? 'inline');
    const inputValues =
      nodeConfig.inputValues &&
      typeof nodeConfig.inputValues === 'object' &&
      !Array.isArray(nodeConfig.inputValues)
        ? (nodeConfig.inputValues as Record<string, unknown>)
        : {};
    // Filter out redundant targetHostId input since Block 1 badge owns host binding!
    const declaredInputs: CustomNodeInputField[] = (def?.inputs ?? []).filter(
      (f) => f.key !== 'targetHostId',
    );

    const setCustomInputValue = (key: string, val: unknown) => {
      updateConfig({ inputValues: { ...inputValues, [key]: val } });
    };

    const switchSourceMode = (mode: ScriptEditorSourceTab) => {
      setLocalMeta(null);
      setInspectError('');
      if (mode === 'subflow') {
        updateInlineDef((prev) => ({
          ...prev,
          defaultTarget: 'memory',
          runner: {
            ...prev.runner,
            kind: 'subflow',
            subflowWorkflowId:
              prev.runner.subflowWorkflowId ||
              allWorkflows.find((w) => w.id !== workflow.id)?.id ||
              '',
          },
        }));
        return;
      }
      updateInlineDef((prev) => {
        const nextKind = prev.runner.kind === 'script_local' ? 'script_local' : 'script_remote';
        return {
          ...prev,
          defaultTarget: nextKind === 'script_local' ? 'local' : 'host',
          runner: {
            ...prev.runner,
            kind: nextKind,
            source: {
              ...(prev.runner.source ?? {}),
              kind: mode,
              interpreter: prev.runner.source?.interpreter ?? 'auto',
              convertCrlfToLf: prev.runner.source?.convertCrlfToLf !== false,
              ...(mode === 'remote_url'
                ? { remoteKind: prev.runner.source?.remoteKind ?? 'script' }
                : {}),
            },
          },
        };
      });
    };

    const updateSource = (patch: Partial<NonNullable<CustomNodeDef['runner']['source']>>) => {
      updateInlineDef((prev) => ({
        ...prev,
        runner: {
          ...prev.runner,
          source: {
            kind: prev.runner.source?.kind ?? 'inline',
            ...(prev.runner.source ?? {}),
            ...patch,
          },
        },
      }));
    };

    const otherWorkflows = allWorkflows.filter((w) => w.id !== workflow.id);

    return (
      <div className="flex flex-col gap-3">
        {/* Concrete Input Parameters (direct values, zero duplicate host picker!) */}
        {declaredInputs.length > 0 && (
          <div className="flex flex-col gap-2" data-testid={`runbook-step-inputs-${node.id}`}>
            <div className="text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
              {t('workflow.step.editInlineParams')}
            </div>
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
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
                      className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-2.5 py-1.5"
                    >
                      <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                        {fieldLabel}
                      </span>
                      <Switch
                        checked={Boolean(rawVal)}
                        disabled={readOnly}
                        aria-label={fieldLabel}
                        data-testid={`runbook-step-input-${node.id}-${field.key}`}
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
                        <SelectTrigger
                          aria-label={fieldLabel}
                          data-testid={`runbook-step-input-${node.id}-${field.key}`}
                        >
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
                    <InlineVarField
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
                      testId={`runbook-step-input-${node.id}-${field.key}`}
                      onChange={(next) => setCustomInputValue(field.key, next)}
                    />
                  </div>
                );
              })}
            </div>
          </div>
        )}

        {/* Inline 4-Source Script / Subflow Editor (Copy-on-Insert -> mutates node.inlineDef) */}
        <div
          className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-2.5"
          data-testid={`runbook-step-source-editor-${node.id}`}
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
              {t('workflow.step.scriptSourceTitle')}
            </span>
            {activeSourceTab !== 'subflow' && (
              <div className="flex flex-wrap items-center gap-1.5">
                <Select
                  value={runner.kind === 'script_local' ? 'script_local' : 'script_remote'}
                  disabled={readOnly}
                  onValueChange={(v) => {
                    if (v !== 'script_remote' && v !== 'script_local') return;
                    updateInlineDef((prev) => ({
                      ...prev,
                      defaultTarget: v === 'script_local' ? 'local' : 'host',
                      riskLevel:
                        v === 'script_local' && prev.riskLevel === 'write_confirm'
                          ? 'local_confirm'
                          : v === 'script_remote' && prev.riskLevel === 'local_confirm'
                            ? 'write_confirm'
                            : prev.riskLevel,
                      runner: { ...prev.runner, kind: v },
                    }));
                  }}
                >
                  <SelectTrigger className="h-6 min-w-[96px] text-[10.5px]">
                    <SelectValue>
                      {runner.kind === 'script_local'
                        ? t('workflow.target.local')
                        : t('workflow.target.host')}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value="script_remote">{t('workflow.target.host')}</SelectItem>
                    <SelectItem value="script_local">{t('workflow.target.local')}</SelectItem>
                  </SelectPopup>
                </Select>
                <Select
                  value={def?.riskLevel ?? 'write_confirm'}
                  disabled={readOnly}
                  onValueChange={(v) =>
                    v &&
                    updateInlineDef((prev) => ({
                      ...prev,
                      riskLevel: v as CustomNodeRiskLevel,
                    }))
                  }
                >
                  <SelectTrigger className="h-6 min-w-[104px] text-[10.5px]">
                    <SelectValue>
                      {def?.riskLevel === 'read_only'
                        ? t('workflow.step.readOnlyBadge')
                        : t('workflow.step.requiresConfirmBadge')}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value="read_only">{t('workflow.step.readOnlyBadge')}</SelectItem>
                    <SelectItem value="write_confirm">
                      {t('workflow.step.requiresConfirmBadge')}
                    </SelectItem>
                    <SelectItem value="local_confirm">
                      {t('workflow.target.local')} · {t('workflow.step.requiresConfirmBadge')}
                    </SelectItem>
                  </SelectPopup>
                </Select>
              </div>
            )}
          </div>

          <div className="flex flex-wrap gap-1">
            {(
              [
                ['inline', t('workflow.custom.source.inline'), Code2Icon],
                ['local_file', t('workflow.custom.source.localFile'), FileCode2Icon],
                ['local_bundle', t('workflow.custom.source.localBundle'), FolderOpenIcon],
                ['remote_url', t('workflow.custom.source.remoteUrl'), GlobeIcon],
                ['subflow', t('workflow.custom.source.subflow'), WorkflowIcon],
              ] as const
            ).map(([mode, label, IconComp]) => (
              <Button
                key={mode}
                type="button"
                size="xs"
                disabled={readOnly}
                variant={activeSourceTab === mode ? 'primary' : 'outline'}
                data-testid={`runbook-step-src-tab-${node.id}-${mode}`}
                onClick={() => switchSourceMode(mode)}
              >
                <IconComp className="h-3 w-3" />
                <span>{label}</span>
              </Button>
            ))}
          </div>

          {activeSourceTab === 'inline' && (
            <div className="flex flex-col gap-2">
              <div className="flex items-center justify-between gap-2">
                <Select
                  value={src?.interpreter ?? 'sh'}
                  disabled={readOnly}
                  onValueChange={(v) => v && updateSource({ interpreter: v as ScriptInterpreter })}
                >
                  <SelectTrigger className="h-6 w-[112px] text-[11px]">
                    <SelectValue>{src?.interpreter ?? 'sh'}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    {INTERPRETERS.map((interp) => (
                      <SelectItem key={interp} value={interp}>
                        {interp}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
                <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                  {t('workflow.step.inlineBadge')}
                </span>
              </div>
              <Textarea
                aria-label={t('workflow.custom.source.inline')}
                data-testid={`runbook-step-inline-script-${node.id}`}
                disabled={readOnly}
                rows={5}
                className="text-[11.5px]"
                value={src?.inlineScript ?? ''}
                placeholder="#!/usr/bin/env sh&#10;uname -a"
                onChange={(e) => updateSource({ inlineScript: e.target.value })}
              />
            </div>
          )}

          {activeSourceTab === 'local_file' && (
            <div className="flex flex-col gap-2">
              <div className="flex items-center gap-1.5">
                <Input
                  aria-label={t('workflow.custom.source.localFile')}
                  data-testid={`runbook-step-local-path-${node.id}`}
                  disabled={readOnly}
                  placeholder="/path/to/script.sh"
                  value={src?.localPath ?? ''}
                  onChange={(e) => updateSource({ localPath: e.target.value })}
                />
                {onPickLocalPath && !readOnly && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    onClick={async () => {
                      const picked = (await onPickLocalPath('file')).trim();
                      if (picked) {
                        updateSource({ localPath: picked });
                        void runInspectLocal(picked, false);
                      }
                    }}
                  >
                    <FolderOpenIcon className="h-3.5 w-3.5" />
                  </Button>
                )}
                {onInspectLocalPath && !readOnly && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={inspectingLocal || !(src?.localPath ?? '').trim()}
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
              {src?.trustedSha256 && (
                <div className="flex items-center gap-1.5 text-[10.5px] text-[var(--rh-success)]">
                  <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                  <span className="mono truncate">
                    SHA-256: {stripCjkInMono(src.trustedSha256.slice(0, 24))}...
                  </span>
                </div>
              )}
              {localMeta?.sha256 && localMeta.sha256 !== src?.trustedSha256 && !readOnly && (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2 py-1.5 text-[11px]">
                  <span className="mono truncate text-[var(--rh-text-secondary)]">
                    SHA-256: {stripCjkInMono(localMeta.sha256.slice(0, 20))}...
                  </span>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    onClick={() => updateSource({ trustedSha256: localMeta.sha256 })}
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

          {activeSourceTab === 'local_bundle' && (
            <div className="flex flex-col gap-2">
              <div className="flex items-center gap-1.5">
                <Input
                  aria-label={t('workflow.custom.source.localBundle')}
                  data-testid={`runbook-step-local-dir-${node.id}`}
                  disabled={readOnly}
                  placeholder="/path/to/bundle-dir"
                  value={src?.localDir ?? ''}
                  onChange={(e) => updateSource({ localDir: e.target.value })}
                />
                {onPickLocalPath && !readOnly && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    onClick={async () => {
                      const picked = (await onPickLocalPath('dir')).trim();
                      if (picked) {
                        updateSource({ localDir: picked });
                        void runInspectLocal(picked, true);
                      }
                    }}
                  >
                    <FolderOpenIcon className="h-3.5 w-3.5" />
                  </Button>
                )}
              </div>
              <Input
                aria-label="Entry command"
                data-testid={`runbook-step-entry-cmd-${node.id}`}
                disabled={readOnly}
                placeholder="sh deploy.sh"
                value={src?.entryCommand ?? ''}
                onChange={(e) => updateSource({ entryCommand: e.target.value })}
              />
            </div>
          )}

          {activeSourceTab === 'remote_url' && (
            <div className="flex flex-col gap-2">
              <Input
                aria-label={t('workflow.custom.source.remoteUrl')}
                data-testid={`runbook-step-remote-url-${node.id}`}
                disabled={readOnly}
                placeholder="https://raw.githubusercontent.com/..."
                value={src?.url ?? ''}
                onChange={(e) => updateSource({ url: e.target.value })}
              />
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <Input
                  aria-label="Expected SHA-256"
                  disabled={readOnly}
                  className="mono"
                  placeholder="expected SHA-256 (optional)"
                  value={src?.expectedSha256 ?? ''}
                  onChange={(e) => updateSource({ expectedSha256: e.target.value })}
                />
                <Input
                  aria-label="Git ref"
                  disabled={readOnly}
                  className="mono"
                  placeholder="gitRef (main / v1.0)"
                  value={src?.gitRef ?? ''}
                  onChange={(e) => updateSource({ gitRef: e.target.value })}
                />
              </div>
            </div>
          )}

          {activeSourceTab === 'subflow' && (
            <Select
              value={runner.subflowWorkflowId || NONE_SENTINEL}
              disabled={readOnly}
              onValueChange={(v) => {
                if (v !== null) {
                  updateInlineDef((prev) => ({
                    ...prev,
                    runner: {
                      ...prev.runner,
                      kind: 'subflow',
                      subflowWorkflowId: v === NONE_SENTINEL ? '' : v,
                    },
                  }));
                }
              }}
            >
              <SelectTrigger data-testid={`runbook-step-subflow-select-${node.id}`}>
                <SelectValue>
                  {(() => {
                    const wf = otherWorkflows.find((w) => w.id === runner.subflowWorkflowId);
                    return wf ? localizeWorkflowName(wf, locale) : runner.subflowWorkflowId || '-';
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
          )}
        </div>
      </div>
    );
  };

  // Inline Edit Mode for Atomic Steps (ZERO duplicate Target Host input — owned by Block 1 badge!)
  const renderAtomicInlineEditor = (): React.ReactNode => {
    switch (node.type) {
      case 'ssh.exec': {
        const script = String(nodeConfig.script ?? nodeConfig.command ?? '');
        const captureRegex = String(nodeConfig.captureRegex ?? '');
        return (
          <div className="flex flex-col gap-2.5">
            <InlineVarField
              locale={locale}
              workflow={workflow}
              nodeId={node.id}
              customNodes={customNodes}
              stepTestResults={stepTestResults}
              latestRun={latestRun}
              label={t('workflow.inspector.sshScript')}
              value={script}
              multiline
              rows={5}
              placeholder="uname -a && ss -tulnp"
              disabled={readOnly}
              testId={`runbook-step-ssh-script-${node.id}`}
              onChange={(next) => updateConfig({ script: next })}
            />
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.captureRegex')}</span>
                <Input
                  disabled={readOnly}
                  className="mono"
                  placeholder="latency=([0-9.]+)ms"
                  value={captureRegex}
                  onChange={(e) => updateConfig({ captureRegex: e.target.value })}
                />
              </label>
              <div className="flex flex-col justify-end gap-1.5">
                <label className="flex items-center justify-between gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.inspector.parseJson')}</span>
                  <Switch
                    checked={Boolean(nodeConfig.parseJson)}
                    disabled={readOnly}
                    aria-label={t('workflow.inspector.parseJson')}
                    onCheckedChange={(checked) => updateConfig({ parseJson: checked })}
                  />
                </label>
                <label className="flex items-center justify-between gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.inspector.requiresApproval')}</span>
                  <Switch
                    checked={Boolean(nodeConfig.requiresApproval)}
                    disabled={readOnly}
                    aria-label={t('workflow.inspector.requiresApproval')}
                    onCheckedChange={(checked) => updateConfig({ requiresApproval: checked })}
                  />
                </label>
              </div>
            </div>
          </div>
        );
      }

      case 'sftp.render': {
        const remotePath = String(nodeConfig.remotePath ?? '/etc/sing-box/config.json');
        const template = String(nodeConfig.template ?? nodeConfig.content ?? '');
        const fileMode = String(nodeConfig.mode ?? '0644');
        return (
          <div className="flex flex-col gap-2.5">
            <InlineVarField
              locale={locale}
              workflow={workflow}
              nodeId={node.id}
              customNodes={customNodes}
              stepTestResults={stepTestResults}
              latestRun={latestRun}
              label={t('workflow.inspector.remotePath')}
              value={remotePath}
              disabled={readOnly}
              testId={`runbook-step-sftp-path-${node.id}`}
              onChange={(next) => updateConfig({ remotePath: next })}
            />
            <InlineVarField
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
              testId={`runbook-step-sftp-template-${node.id}`}
              onChange={(next) => updateConfig({ template: next })}
            />
            <div className="flex flex-wrap items-center gap-4">
              <label className="flex items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.fileMode')}</span>
                <Input
                  disabled={readOnly}
                  className="mono h-7 w-[76px]"
                  value={fileMode}
                  onChange={(e) => updateConfig({ mode: e.target.value })}
                />
              </label>
              <label className="flex items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                <Switch
                  checked={nodeConfig.readbackVerify !== false}
                  disabled={readOnly}
                  onCheckedChange={(checked) => updateConfig({ readbackVerify: checked })}
                />
                <span>{t('workflow.inspector.readbackVerify')}</span>
              </label>
              <label className="flex items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                <Switch
                  checked={nodeConfig.rollbackOnFail !== false}
                  disabled={readOnly}
                  onCheckedChange={(checked) => updateConfig({ rollbackOnFail: checked })}
                />
                <span>{t('workflow.inspector.rollbackOnFail')}</span>
              </label>
            </div>
          </div>
        );
      }

      case 'connector.http': {
        const connectorId = String(nodeConfig.connectorId ?? '');
        const method = String(nodeConfig.method ?? 'GET').toUpperCase();
        const path = String(nodeConfig.path ?? '/');
        const body =
          typeof nodeConfig.body === 'string'
            ? nodeConfig.body
            : JSON.stringify(nodeConfig.body ?? '', null, 2);
        const extractJsonPath = String(nodeConfig.extractJsonPath ?? '');
        const activeConnector = connectors.find((c) => c.id === connectorId) ?? null;

        return (
          <div className="flex flex-col gap-2.5">
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.connectorSelect')}</span>
                <Select
                  value={connectorId || NONE_SENTINEL}
                  disabled={readOnly}
                  onValueChange={(v) =>
                    v !== null && updateConfig({ connectorId: v === NONE_SENTINEL ? '' : v })
                  }
                >
                  <SelectTrigger>
                    <SelectValue>
                      {activeConnector ? activeConnector.name : connectorId || '-'}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value={NONE_SENTINEL}>
                      {t('workflow.inspector.connectorNone')}
                    </SelectItem>
                    {connectors.map((c) => (
                      <SelectItem key={c.id} value={c.id}>
                        {c.name}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </label>
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.httpMethod')}</span>
                <Select
                  value={
                    HTTP_METHODS.includes(method as (typeof HTTP_METHODS)[number]) ? method : 'GET'
                  }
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
              <InlineVarField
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
              <InlineVarField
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
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.extractJsonPath')}</span>
              <Input
                disabled={readOnly}
                className="mono"
                placeholder="data.ip"
                value={extractJsonPath}
                onChange={(e) => updateConfig({ extractJsonPath: e.target.value })}
              />
            </label>
          </div>
        );
      }

      case 'local.exec': {
        const command = String(nodeConfig.command ?? '');
        const workingDir = String(nodeConfig.workingDir ?? '');
        return (
          <div className="flex flex-col gap-2.5">
            <Alert variant="warning" className="text-[11px]">
              <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0" />
              <span>{t('workflow.inspector.localExecGuard')}</span>
            </Alert>
            <InlineVarField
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
              testId={`runbook-step-local-cmd-${node.id}`}
              onChange={(next) => updateConfig({ command: next })}
            />
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.workingDir')}</span>
                <Input
                  disabled={readOnly}
                  value={workingDir}
                  onChange={(e) => updateConfig({ workingDir: e.target.value })}
                />
              </label>
              <div className="flex flex-col justify-end gap-1.5">
                <label className="flex items-center justify-between gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.inspector.requiresApproval')}</span>
                  <Switch
                    checked={nodeConfig.requiresApproval !== false}
                    disabled={readOnly}
                    onCheckedChange={(checked) => updateConfig({ requiresApproval: checked })}
                  />
                </label>
                <label className="flex items-center justify-between gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.inspector.readOnlyProbe')}</span>
                  <Switch
                    checked={Boolean(nodeConfig.readOnlyProbe)}
                    disabled={readOnly}
                    onCheckedChange={(checked) => updateConfig({ readOnlyProbe: checked })}
                  />
                </label>
              </div>
            </div>
          </div>
        );
      }

      case 'data.transform': {
        const modeVal = String(nodeConfig.mode ?? 'template');
        const normalizedMode = modeVal === 'table' ? 'metrics_rows' : modeVal;
        return (
          <div className="flex flex-col gap-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <Select
                value={normalizedMode}
                disabled={readOnly}
                onValueChange={(v) => v && updateConfig({ mode: v })}
              >
                <SelectTrigger className="w-[200px]">
                  <SelectValue>{normalizedMode}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="template">{isZh ? '模板拼接' : 'Template Render'}</SelectItem>
                  <SelectItem value="jsonpath">
                    {isZh ? 'JSON 字段提取' : 'JSONPath Extract'}
                  </SelectItem>
                  <SelectItem value="regex">{isZh ? '正则文本提取' : 'Regex Capture'}</SelectItem>
                  <SelectItem value="metrics_rows">
                    {isZh ? '多机表格汇总' : 'Metrics Aggregate'}
                  </SelectItem>
                </SelectPopup>
              </Select>
              <label className="flex items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                <Switch
                  checked={Boolean(nodeConfig.encodeBase64)}
                  disabled={readOnly}
                  onCheckedChange={(checked) => updateConfig({ encodeBase64: checked })}
                />
                <span>{t('workflow.inspector.encodeBase64')}</span>
              </label>
            </div>
            {normalizedMode === 'jsonpath' ? (
              <Input
                disabled={readOnly}
                className="mono"
                placeholder="data.items[0]"
                value={String(nodeConfig.jsonPath ?? '')}
                onChange={(e) => updateConfig({ jsonPath: e.target.value })}
              />
            ) : normalizedMode === 'regex' ? (
              <Input
                disabled={readOnly}
                className="mono"
                placeholder="([0-9]+)"
                value={String(nodeConfig.captureRegex ?? '')}
                onChange={(e) => updateConfig({ captureRegex: e.target.value })}
              />
            ) : (
              <InlineVarField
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
                onChange={(next) =>
                  updateConfig(
                    normalizedMode === 'metrics_rows' ? { rowsExpr: next } : { template: next },
                  )
                }
              />
            )}
          </div>
        );
      }

      case 'logic.branch': {
        const cases: BranchCase[] = Array.isArray(nodeConfig.cases)
          ? (nodeConfig.cases as BranchCase[])
          : [{ port: 'pass', label: isZh ? '达标' : 'Pass', expr: 'true' }];
        return (
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between gap-2">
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
              <div
                key={idx}
                className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-2"
              >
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
                    className="h-7 flex-1 text-[11px]"
                    value={isTemplateDerived ? localizeWorkflowText(c.label, locale) : c.label}
                    onChange={(e) =>
                      updateConfig({
                        cases: cases.map((item, i) =>
                          i === idx ? { ...item, label: e.target.value } : item,
                        ),
                      })
                    }
                  />
                  {!readOnly && (
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      disabled={cases.length <= 1}
                      onClick={() => updateConfig({ cases: cases.filter((_, i) => i !== idx) })}
                    >
                      <Trash2Icon className="h-3 w-3" />
                    </Button>
                  )}
                </div>
                <InlineVarField
                  locale={locale}
                  workflow={workflow}
                  nodeId={node.id}
                  customNodes={customNodes}
                  stepTestResults={stepTestResults}
                  latestRun={latestRun}
                  label={t('workflow.inspector.branchExpr')}
                  value={c.expr}
                  disabled={readOnly}
                  onChange={(next) =>
                    updateConfig({
                      cases: cases.map((item, i) => (i === idx ? { ...item, expr: next } : item)),
                    })
                  }
                />
              </div>
            ))}
          </div>
        );
      }

      case 'logic.batch': {
        const itemsExpr = String(nodeConfig.itemsExpr ?? '{{inputs.hostIds}}');
        const strategy = (String(nodeConfig.strategy ?? 'canary') as BatchStrategy) || 'canary';
        const maxConcurrency =
          typeof nodeConfig.maxConcurrency === 'number' ? nodeConfig.maxConcurrency : 3;
        const strategyLabels: Record<BatchStrategy, string> = {
          serial: t('workflow.option.mode.serial'),
          parallel: t('workflow.option.mode.parallel'),
          canary: t('workflow.option.mode.canary'),
        };
        return (
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
            <InlineVarField
              locale={locale}
              workflow={workflow}
              nodeId={node.id}
              customNodes={customNodes}
              stepTestResults={stepTestResults}
              latestRun={latestRun}
              label={t('workflow.runbook.batchItemsLabel')}
              value={itemsExpr}
              disabled={readOnly}
              onChange={(next) => updateConfig({ itemsExpr: next })}
            />
            <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
              <span>{t('workflow.runbook.batchStrategyLabel')}</span>
              <Select
                value={strategy in strategyLabels ? strategy : 'canary'}
                disabled={readOnly}
                onValueChange={(v) => v && updateConfig({ strategy: v })}
              >
                <SelectTrigger>
                  <SelectValue>{strategyLabels[strategy] ?? strategy}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  {(['canary', 'serial', 'parallel'] as BatchStrategy[]).map((st) => (
                    <SelectItem key={st} value={st}>
                      {strategyLabels[st]}
                    </SelectItem>
                  ))}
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

      case 'hitl.approve': {
        const summaryText = String(nodeConfig.summary ?? '');
        const tweakFields = Array.isArray(nodeConfig.tweakFields)
          ? (nodeConfig.tweakFields as WorkflowInputField[])
          : [];
        return (
          <div className="flex flex-col gap-2.5">
            <InlineVarField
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
            <div className="flex items-center justify-between text-[11.5px] text-[var(--rh-text-secondary)]">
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
                          label: isZh
                            ? `参数 ${tweakFields.length + 1}`
                            : `Param ${tweakFields.length + 1}`,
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

      case 'ai.step': {
        const providerId = String(nodeConfig.providerId ?? node.policy?.providerId ?? '');
        const modelId = String(nodeConfig.modelId ?? node.policy?.modelId ?? '');
        const promptTemplate = String(nodeConfig.promptTemplate ?? '');
        const allowedTools = Array.isArray(nodeConfig.allowedTools)
          ? (nodeConfig.allowedTools as string[])
          : [];
        const maxLoopIterations =
          typeof nodeConfig.maxLoopIterations === 'number' ? nodeConfig.maxLoopIterations : 2;
        const activeProvider = providers.find((p) => p.id === providerId);
        const providerModels = activeProvider?.models ?? [];

        return (
          <div className="flex flex-col gap-2.5">
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.aiProvider')}</span>
                <Select
                  value={providerId || NONE_SENTINEL}
                  disabled={readOnly}
                  onValueChange={(v) =>
                    v !== null &&
                    updateConfig({ providerId: v === NONE_SENTINEL ? '' : v, modelId: '' })
                  }
                >
                  <SelectTrigger>
                    <SelectValue>
                      {providerId || t('workflow.inspector.aiDefaultRoute')}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value={NONE_SENTINEL}>
                      {t('workflow.inspector.aiDefaultRoute')}
                    </SelectItem>
                    {providers.map((p) => (
                      <SelectItem key={p.id} value={p.id}>
                        {p.id}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </label>
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.aiModel')}</span>
                {providerModels.length > 0 ? (
                  <Select
                    value={modelId || NONE_SENTINEL}
                    disabled={readOnly}
                    onValueChange={(v) =>
                      v !== null && updateConfig({ modelId: v === NONE_SENTINEL ? '' : v })
                    }
                  >
                    <SelectTrigger>
                      <SelectValue>
                        {modelId || t('workflow.inspector.aiDefaultRoute')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      <SelectItem value={NONE_SENTINEL}>
                        {t('workflow.inspector.aiDefaultRoute')}
                      </SelectItem>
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
                    className="mono"
                    placeholder="auto"
                    value={modelId}
                    onChange={(e) => updateConfig({ modelId: e.target.value })}
                  />
                )}
              </label>
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.aiMaxLoops')}</span>
                <Input
                  type="number"
                  min={1}
                  max={5}
                  disabled={readOnly}
                  className="mono"
                  value={String(maxLoopIterations)}
                  onChange={(e) => {
                    const n = Number(e.target.value);
                    if (Number.isFinite(n) && n >= 1) {
                      updateConfig({ maxLoopIterations: Math.min(5, Math.max(1, Math.round(n))) });
                    }
                  }}
                />
              </label>
            </div>
            <InlineVarField
              locale={locale}
              workflow={workflow}
              nodeId={node.id}
              customNodes={customNodes}
              stepTestResults={stepTestResults}
              latestRun={latestRun}
              label={t('workflow.inspector.aiPrompt')}
              value={promptTemplate}
              multiline
              rows={3}
              disabled={readOnly}
              onChange={(next) => updateConfig({ promptTemplate: next })}
            />
            <div className="flex flex-wrap gap-1">
              {READONLY_AI_TOOLS.map((tool) => {
                const active = allowedTools.includes(tool);
                return (
                  <Button
                    key={tool}
                    type="button"
                    size="xs"
                    disabled={readOnly}
                    variant={active ? 'primary' : 'outline'}
                    className="mono h-6 text-[10.5px]"
                    onClick={() =>
                      updateConfig({
                        allowedTools: active
                          ? allowedTools.filter((x) => x !== tool)
                          : [...allowedTools, tool],
                      })
                    }
                  >
                    {tool}
                  </Button>
                );
              })}
            </div>
          </div>
        );
      }

      case 'output.artifact': {
        const specs: ArtifactSpec[] = Array.isArray(nodeConfig.artifacts)
          ? (nodeConfig.artifacts as ArtifactSpec[])
          : [];
        const kindLabel = (k: ArtifactKind): string => {
          const map: Record<ArtifactKind, string> = {
            url_copy: t('workflow.artifact.kindUrl'),
            qr: t('workflow.artifact.kindQr'),
            metrics_table: t('workflow.artifact.kindTable'),
            text_file: t('workflow.artifact.kindFile'),
          };
          return map[k] ?? k;
        };
        return (
          <div className="flex flex-col gap-2">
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
                className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-2"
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
                    <SelectTrigger className="h-7 w-[112px] text-[11px]">
                      <SelectValue>{kindLabel(spec.kind)}</SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      {ARTIFACT_KINDS.map((k) => (
                        <SelectItem key={k} value={k}>
                          {kindLabel(k)}
                        </SelectItem>
                      ))}
                    </SelectPopup>
                  </Select>
                  <Input
                    disabled={readOnly}
                    className="h-7 flex-1 text-[11px]"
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
                      onClick={() => updateConfig({ artifacts: specs.filter((_, i) => i !== idx) })}
                    >
                      <Trash2Icon className="h-3 w-3" />
                    </Button>
                  )}
                </div>
                <InlineVarField
                  locale={locale}
                  workflow={workflow}
                  nodeId={node.id}
                  customNodes={customNodes}
                  stepTestResults={stepTestResults}
                  latestRun={latestRun}
                  label={
                    spec.kind === 'metrics_table'
                      ? t('workflow.inspector.artifactRowsExpr')
                      : t('workflow.inspector.artifactValueTemplate')
                  }
                  value={
                    spec.kind === 'metrics_table'
                      ? (spec.rowsExpr ?? '')
                      : (spec.valueTemplate ?? '')
                  }
                  multiline={spec.kind === 'text_file'}
                  rows={2}
                  disabled={readOnly}
                  onChange={(next) =>
                    updateConfig({
                      artifacts: specs.map((s, i) =>
                        i === idx
                          ? spec.kind === 'metrics_table'
                            ? { ...s, rowsExpr: next }
                            : { ...s, valueTemplate: next }
                          : s,
                      ),
                    })
                  }
                />
              </div>
            ))}
          </div>
        );
      }

      case 'trigger.cron': {
        const cronExpr = String(nodeConfig.cronExpr ?? workflow.cronExpr ?? '0 * * * *');
        return (
          <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
            <span>{t('workflow.inspector.cronExpr')}</span>
            <Input
              disabled={readOnly}
              className="mono"
              placeholder="0 * * * *"
              value={cronExpr}
              onChange={(e) => updateConfig({ cronExpr: e.target.value })}
            />
          </label>
        );
      }

      default: {
        const blockMeta = blocks.find((b) => b.type === node.type);
        return (
          <div className="text-[11.5px] text-[var(--rh-text-muted)]">
            {blockMeta ? (isZh ? blockMeta.summaryZh : blockMeta.summaryEn) : summary.primaryLine}
          </div>
        );
      }
    }
  };

  const hasTestPanel = Boolean(testRunning || testResult || liveLogChunks.length > 0);
  const canFavorite = Boolean(
    onSaveAsFavorite &&
      !readOnly &&
      (isCustomNode(node) ||
        node.type === 'ssh.exec' ||
        node.type === 'local.exec' ||
        node.type === 'sftp.render' ||
        node.type === 'connector.http'),
  );

  const buildRescuePayload = (): WorkflowAgentHandoffPayload => ({
    workflowId: workflow.id,
    workflowName: workflow.name,
    runId: testResult?.runId || latestRun?.id,
    nodeId: node.id,
    nodeLabel: summary.title,
    nodeType: node.type,
    error: testResult?.error || nodeRunState?.error,
    logsExcerpt:
      testResult?.logsExcerpt ||
      liveLogChunks.map((c) => c.chunk).join('\n').slice(-1200),
  });

  return (
    <div
      data-testid={`runbook-step-card-${node.id}`}
      data-expanded={isExpanded ? 'true' : 'false'}
      data-step-status={activeStatus}
      className={cn(
        'flex min-w-0 flex-col rounded-[var(--rh-radius-md)] border bg-[var(--rh-bg-surface)] transition-colors',
        activeStatus === 'waiting_approval'
          ? 'border-[var(--rh-warning-border)] shadow-[var(--rh-shadow-sm)]'
          : activeStatus === 'failed'
            ? 'border-[var(--rh-danger-border)]'
            : isSelected || isExpanded
              ? 'border-[var(--rh-primary)]/70 shadow-[var(--rh-shadow-sm)]'
              : 'border-[var(--rh-border-subtle)] hover:border-[var(--rh-border-default)]',
        node.policy?.disabled && 'opacity-65',
      )}
    >
      {/* BLOCK 1: Header + Clickable Real Target Host Badge + Lightweight Actions */}
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 px-3 py-2.5">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
          {!readOnly && (
            <button
              type="button"
              aria-label={t('workflow.step.moveUp')}
              className="inline-flex h-6 w-5 shrink-0 cursor-grab items-center justify-center rounded-[var(--rh-radius-sm)] text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)] active:cursor-grabbing"
              {...dragHandleProps}
            >
              <GripVerticalIcon className="h-3.5 w-3.5" />
            </button>
          )}

          <span
            className={cn('h-2 w-2 shrink-0 rounded-full', statusDotClass)}
            aria-hidden="true"
          />
          <span className="mono inline-flex h-5 min-w-[20px] shrink-0 items-center justify-center rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)] px-1 text-[10.5px] font-semibold text-[var(--rh-text-secondary)]">
            {index + 1}
          </span>

          <button
            type="button"
            onClick={onToggleExpand}
            aria-expanded={isExpanded}
            data-testid={`runbook-step-toggle-${node.id}`}
            className="min-w-0 cursor-pointer truncate text-left text-[13.5px] font-semibold text-[var(--rh-text-primary)] hover:text-[var(--rh-primary)]"
          >
            {summary.title}
          </button>

          {renderTargetBadge()}

          {requiresConfirm ? (
            <Badge variant="warning" className="px-1.5 py-0 text-[10px]">
              {t('workflow.step.requiresConfirmBadge')}
            </Badge>
          ) : (
            <Badge variant="success" className="px-1.5 py-0 text-[10px]">
              {t('workflow.step.readOnlyBadge')}
            </Badge>
          )}

          {(plan?.engineMode === 'native_engine' ||
            plan?.engineMode === 'native_probe' ||
            plan?.engineMode === 'native_subscription' ||
            plan?.engineMode === 'official_native') && (
            <Badge variant="primary" className="px-1.5 py-0 text-[10px]">
              {t('workflow.card.engineNativeBadge')}
            </Badge>
          )}

          {validationIssues.length > 0 && (
            <Badge variant="danger" className="gap-0.5 px-1.5 py-0 text-[10px]">
              <AlertTriangleIcon className="h-2.5 w-2.5" />
              <span>{validationIssues.length}</span>
            </Badge>
          )}
        </div>

        {/* Right Lightweight Toolbar */}
        <div className="flex shrink-0 items-center gap-1">
          {!readOnly && onTestStep && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={testRunning}
              aria-label={`${t('workflow.step.testBtn')} ${summary.title}`}
              data-testid={`runbook-step-test-${node.id}`}
              onClick={() => void onTestStep(node)}
            >
              {testRunning ? (
                <Loader2Icon className="h-3 w-3 animate-spin motion-reduce:animate-none" />
              ) : (
                <PlayIcon className="h-3 w-3 text-[var(--rh-primary)]" />
              )}
              <span>
                {testRunning
                  ? t('workflow.step.testing')
                  : testResult
                    ? t('workflow.step.retestBtn')
                    : t('workflow.step.testBtn')}
              </span>
            </Button>
          )}
          {readOnly && onRerunFromNode && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              data-testid={`runbook-step-rerun-${node.id}`}
              onClick={() => onRerunFromNode(node.id)}
            >
              <RotateCcwIcon className="h-3 w-3" />
              <span>{t('workflow.step.rerunFromHere')}</span>
            </Button>
          )}
          <Button
            type="button"
            size="xs"
            variant={isExpanded ? 'primary' : 'outline'}
            aria-label={isExpanded ? t('workflow.card.doneEditBtn') : t('workflow.card.editBtn')}
            data-testid={`runbook-step-expand-${node.id}`}
            onClick={onToggleExpand}
          >
            <PencilIcon className="h-3 w-3" />
            <span>{isExpanded ? t('workflow.card.doneEditBtn') : t('workflow.card.editBtn')}</span>
          </Button>
          {!readOnly && onMoveUp && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              disabled={!showUp}
              aria-label={t('workflow.step.moveUp')}
              data-testid={`runbook-step-up-${node.id}`}
              onClick={onMoveUp}
            >
              <ArrowUpIcon className="h-3 w-3" />
            </Button>
          )}
          {!readOnly && onMoveDown && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              disabled={!showDown}
              aria-label={t('workflow.step.moveDown')}
              data-testid={`runbook-step-down-${node.id}`}
              onClick={onMoveDown}
            >
              <ArrowDownIcon className="h-3 w-3" />
            </Button>
          )}
          {!readOnly && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              aria-label={`${t('workflow.step.delete')} ${summary.title}`}
              data-testid={`runbook-step-delete-${node.id}`}
              onClick={onDeleteNode}
            >
              <Trash2Icon className="h-3 w-3 text-[var(--rh-danger)]" />
            </Button>
          )}
        </div>
      </div>

      {/* BLOCK 2: Always-Visible Transparent "Actual Execution Content" Preview */}
      <div
        className="flex flex-col gap-2 border-t border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-subtle)]/35 px-3.5 py-2.5"
        data-testid={`runbook-step-plan-preview-${node.id}`}
      >
        {/* 1-sentence real action summary */}
        <div className="flex flex-wrap items-center justify-between gap-2 text-[12px] text-[var(--rh-text-secondary)]">
          <span className="min-w-0 flex-1 break-words">{previewSummary}</span>
          {planLoading && (
            <span className="inline-flex shrink-0 items-center gap-1 text-[11px] text-[var(--rh-text-muted)]">
              <Loader2Icon className="h-3 w-3 animate-spin motion-reduce:animate-none" />
              <span>{t('workflow.card.planLoading')}</span>
            </span>
          )}
        </div>

        {/* Plan Warnings (e.g. unbound host or missing connector) */}
        {previewWarnings.length > 0 && (
          <Alert variant="warning" className="text-[11.5px]" data-testid={`runbook-step-warnings-${node.id}`}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-col gap-0.5">
                {previewWarnings.map((w, idx) => (
                  <span key={idx}>{w}</span>
                ))}
              </div>
              {onOpenHostPicker && targetKind === 'host' && (
                <Button type="button" size="xs" variant="outline" onClick={onOpenHostPicker}>
                  {t('workflow.hostsBar.switchBtn')}
                </Button>
              )}
            </div>
          </Alert>
        )}

        {/* Transparent Actual Script / File Write / HTTP Request Box */}
        {(exactContent || previewTargetPath || previewHttpUrl) && (
          <div
            className="overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]"
            data-testid={`runbook-step-exact-box-${node.id}`}
          >
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-subtle)]/65 px-2.5 py-1">
              <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-[10.5px] font-medium text-[var(--rh-text-muted)]">
                <TerminalIcon className="h-3 w-3 shrink-0 text-[var(--rh-primary)]" />
                <span>{t('workflow.card.actualExecutionLabel')}</span>
                {previewTargetPath && (
                  <Badge
                    variant="neutral"
                    className={cn('px-1.5 py-0 text-[10px]', isPureAscii(previewTargetPath) && 'mono')}
                  >
                    {previewTargetPath}
                  </Badge>
                )}
                {previewHttpMethod && previewHttpUrl && (
                  <Badge
                    variant="primary"
                    className={cn(
                      'px-1.5 py-0 text-[10px]',
                      isPureAscii(`${previewHttpMethod} ${previewHttpUrl}`) && 'mono',
                    )}
                  >
                    {`${previewHttpMethod} ${previewHttpUrl}`}
                  </Badge>
                )}
              </div>

              <div className="flex shrink-0 items-center gap-1">
                {hiddenLineCount > 0 && (
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    data-testid={`runbook-step-view-full-${node.id}`}
                    onClick={() => setFullScriptOpen((v) => !v)}
                    className="h-5 px-1.5 text-[10.5px]"
                  >
                    <EyeIcon className="h-3 w-3" />
                    <span>
                      {fullScriptOpen
                        ? t('workflow.card.collapseScript')
                        : t('workflow.card.viewFullScript')}
                    </span>
                  </Button>
                )}
              </div>
            </div>

            {visibleContent && (
              <div className="px-2.5 py-2">
                {isPureAscii(visibleContent) ? (
                  <pre
                    className="mono m-0 max-h-[260px] overflow-auto whitespace-pre-wrap break-all text-[11px] leading-[1.45] text-[var(--rh-text-primary)]"
                    data-testid={`runbook-step-exact-content-${node.id}`}
                  >
                    {stripCjkInMono(visibleContent)}
                  </pre>
                ) : (
                  <div
                    className="max-h-[260px] overflow-auto whitespace-pre-wrap break-words text-[11.5px] leading-[1.5] text-[var(--rh-text-primary)]"
                    style={{ fontFamily: 'var(--rh-font-sans)' }}
                    data-testid={`runbook-step-exact-content-${node.id}`}
                  >
                    {visibleContent}
                  </div>
                )}

                {!fullScriptOpen && hiddenLineCount > 0 && (
                  <button
                    type="button"
                    onClick={() => setFullScriptOpen(true)}
                    className="mt-1.5 cursor-pointer text-[11px] font-medium text-[var(--rh-primary)] hover:underline"
                  >
                    + {t('workflow.card.linesMore', { count: hiddenLineCount })}
                  </button>
                )}
              </div>
            )}

            {hasRedactedMarker && (
              <div className="flex items-center gap-1.5 border-t border-[var(--rh-border-subtle)]/60 bg-[var(--rh-success-soft)]/35 px-2.5 py-1 text-[10.5px] text-[var(--rh-success)]">
                <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                <span>{t('workflow.card.secretRedactedNote')}</span>
              </div>
            )}
          </div>
        )}
      </div>

      {/* Expanded Inline Edit Mode (parameters + script source + default-collapsed advanced; ZERO duplicate host box) */}
      {isExpanded && (
        <div
          className="flex flex-col gap-3 border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3.5 py-3"
          data-testid={`runbook-step-editor-${node.id}`}
        >
          {validationIssues.length > 0 && (
            <Alert variant="danger" className="text-[11.5px]">
              {validationIssues.map((iss, idx) => (
                <div key={idx}>{iss.message}</div>
              ))}
            </Alert>
          )}

          {/* Step Title & Section */}
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.nodeTitle')}</span>
              <Input
                disabled={readOnly}
                data-testid={`runbook-step-title-input-${node.id}`}
                value={node.label}
                onChange={(e) => onUpdateNode({ label: e.target.value, title: e.target.value })}
              />
            </label>
            <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
              <span>{t('workflow.step.sectionPlaceholder')}</span>
              <Input
                disabled={readOnly}
                data-testid={`runbook-step-section-input-${node.id}`}
                placeholder={t('workflow.step.sectionPlaceholder')}
                value={node.section ?? ''}
                onChange={(e) => onUpdateNode({ section: e.target.value || undefined })}
              />
            </label>
          </div>

          {/* Official Restore Default / Save as Favorite / Duplicate */}
          {!readOnly && (
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5">
                {summary.isOfficialDerived && onResetOfficialDefault && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={resettingDefault}
                    data-testid={`runbook-step-restore-default-${node.id}`}
                    onClick={() => void handleResetDefaultClick()}
                  >
                    <RotateCcwIcon className="h-3 w-3" />
                    <span>{t('workflow.step.restoreDefault')}</span>
                  </Button>
                )}
                {canFavorite && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={savingFavorite}
                    data-testid={`runbook-step-save-fav-${node.id}`}
                    onClick={() => void handleSaveFavoriteClick()}
                  >
                    <StarIcon className="h-3 w-3 text-[var(--rh-warning)]" />
                    <span>
                      {favoritedNotice
                        ? t('workflow.step.favoritedNotice')
                        : t('workflow.step.saveFavorite')}
                    </span>
                  </Button>
                )}
                {onDuplicateNode && (
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    data-testid={`runbook-step-duplicate-${node.id}`}
                    onClick={onDuplicateNode}
                  >
                    <CopyIcon className="h-3 w-3" />
                    <span>{t('workflow.step.duplicate')}</span>
                  </Button>
                )}
              </div>
              <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                {stripCjkInMono(`${customNodeId || node.type} | ${node.id}`)}
              </span>
            </div>
          )}

          {/* Core Inline Parameters */}
          {isCustomNode(node) ? renderCustomNodeInlineEditor() : renderAtomicInlineEditor()}

          {/* Default-Collapsed Advanced Settings */}
          <Collapsible
            open={advancedOpen}
            onOpenChange={setAdvancedOpen}
            className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/35"
          >
            <CollapsibleTrigger
              data-testid={`runbook-step-advanced-toggle-${node.id}`}
              className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-md)] px-2.5 py-1.5 text-left text-[11.5px] font-semibold text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
            >
              <span className="flex items-center gap-1.5">
                <SlidersHorizontalIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
                <span>{t('workflow.inspector.advancedSettings')}</span>
              </span>
              {advancedOpen ? (
                <ChevronDownIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
              ) : (
                <ChevronRightIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
              )}
            </CollapsibleTrigger>

            <CollapsiblePanel
              data-testid={`runbook-step-advanced-panel-${node.id}`}
              className="border-t border-[var(--rh-border-subtle)] px-3 py-2.5"
            >
              <div className="flex flex-col gap-2.5">
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('workflow.inspector.targetLabel')}</span>
                    <Select
                      value={node.target || 'memory'}
                      disabled={readOnly}
                      onValueChange={(v) => v && onUpdateNode({ target: v as WorkflowTarget })}
                    >
                      <SelectTrigger>
                        <SelectValue>
                          {localizeTargetLabel(locale, node.target || 'memory')}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {TARGET_OPTIONS.map((tg) => (
                          <SelectItem key={tg} value={tg}>
                            {localizeTargetLabel(locale, tg)}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                  </label>
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('workflow.inspector.concurrencyKey')}</span>
                    <Input
                      disabled={readOnly}
                      className="mono"
                      placeholder="local-nic"
                      value={node.concurrencyKey ?? ''}
                      onChange={(e) => onUpdateNode({ concurrencyKey: e.target.value })}
                    />
                  </label>
                </div>

                {!readOnly && (
                  <div className="flex flex-wrap gap-1">
                    {CONCURRENCY_KEY_PRESETS.map((p) => (
                      <Button
                        key={p.key}
                        type="button"
                        size="xs"
                        variant={node.concurrencyKey === p.key ? 'primary' : 'outline'}
                        onClick={() => onUpdateNode({ concurrencyKey: p.key })}
                        className="h-6 text-[10.5px]"
                      >
                        {isZh ? p.labelZh : p.labelEn}
                      </Button>
                    ))}
                  </div>
                )}

                <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('workflow.inspector.timeoutSec')}</span>
                    <Input
                      type="number"
                      min={5}
                      max={3600}
                      disabled={readOnly}
                      className="mono"
                      value={String(node.policy?.timeoutSec ?? 90)}
                      onChange={(e) => {
                        const n = Number(e.target.value);
                        if (Number.isFinite(n) && n >= 1) updatePolicy({ timeoutSec: Math.round(n) });
                      }}
                    />
                  </label>
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('workflow.inspector.retries')}</span>
                    <Input
                      type="number"
                      min={0}
                      max={5}
                      disabled={readOnly}
                      className="mono"
                      value={String(node.policy?.retries ?? 0)}
                      onChange={(e) => {
                        const n = Number(e.target.value);
                        if (Number.isFinite(n) && n >= 0) updatePolicy({ retries: Math.round(n) });
                      }}
                    />
                  </label>
                  <div className="flex items-end justify-between rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5 text-[11.5px]">
                    <span className="text-[var(--rh-text-secondary)]">
                      {t('workflow.inspector.disabledShort')}
                    </span>
                    <Switch
                      checked={Boolean(node.policy?.disabled)}
                      disabled={readOnly}
                      onCheckedChange={(checked) => updatePolicy({ disabled: checked })}
                    />
                  </div>
                </div>
              </div>
            </CollapsiblePanel>
          </Collapsible>
        </div>
      )}

      {/* BLOCK 3: Inline Zero-Trust Approval Gate & Live Test / Execution Output */}
      {activeApproval && (
        <div className="border-t border-[var(--rh-border-subtle)] px-3.5 py-2.5">
          <InlineStepApprovalGate
            nodeId={node.id}
            approval={activeApproval}
            locale={locale}
            hosts={hosts}
            busy={resolvingApproval || testRunning}
            onApprove={async (tweakValues) => {
              if (isTestApproval && onTestStep) {
                await onTestStep(node, {
                  confirmed: true,
                  approvalId: activeApproval.approvalId,
                  tweakValues,
                });
              } else if (onResolveRunApproval) {
                await onResolveRunApproval({
                  runId: activeApproval.runId,
                  approvalId: activeApproval.approvalId,
                  approve: true,
                  tweakParams: tweakValues,
                });
              }
            }}
            onReject={async () => {
              if (isTestApproval && onRejectStepApproval) {
                await onRejectStepApproval(activeApproval.approvalId);
              } else if (onResolveRunApproval) {
                await onResolveRunApproval({
                  runId: activeApproval.runId,
                  approvalId: activeApproval.approvalId,
                  approve: false,
                });
              }
            }}
          />
        </div>
      )}

      {hasTestPanel && (
        <div
          className="flex flex-col gap-2 border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 px-3.5 py-2.5"
          data-testid={`runbook-step-test-panel-${node.id}`}
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <TerminalIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                {t('workflow.step.testPanelTitle')}
              </span>
              {testRunning ? (
                <Badge variant="primary">{t('workflow.step.testing')}</Badge>
              ) : testResult?.status === 'completed' ? (
                <Badge variant="success">{t('workflow.step.testPassed')}</Badge>
              ) : testResult?.status === 'failed' ? (
                <Badge variant="danger">{t('workflow.step.testFailed')}</Badge>
              ) : testResult?.status === 'waiting_approval' ? (
                <Badge variant="warning">{t('workflow.step.testWaitingApproval')}</Badge>
              ) : null}
              {testResult && testResult.durationMs > 0 && (
                <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                  {(testResult.durationMs / 1000).toFixed(2)}s
                </span>
              )}
            </div>

            <div className="flex items-center gap-1">
              {testResult?.status === 'failed' && onAskAgentRescue && (
                <Button
                  type="button"
                  size="xs"
                  variant="agent"
                  data-testid={`runbook-step-rescue-${node.id}`}
                  onClick={() => onAskAgentRescue(buildRescuePayload())}
                >
                  <BotIcon className="h-3 w-3" />
                  <span>{t('workflow.inspector.openAgentRescue')}</span>
                </Button>
              )}
              {onClearTestResult && !testRunning && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  aria-label={t('workflow.step.clearTestResult')}
                  data-testid={`runbook-step-clear-test-${node.id}`}
                  onClick={() => onClearTestResult(node.id)}
                >
                  <XIcon className="h-3 w-3" />
                </Button>
              )}
            </div>
          </div>

          {testResult?.error && (
            <Alert variant="danger" className="text-[11.5px]">
              {testResult.error}
            </Alert>
          )}

          <Tabs
            value={testTab}
            onValueChange={(v) => setTestTab((v as 'logs' | 'output' | 'artifacts') || 'output')}
          >
            <TabsList>
              <TabsTab value="output" data-testid={`runbook-step-test-tab-output-${node.id}`}>
                {t('workflow.step.testOutputTab')} ({outputEntries.length})
              </TabsTab>
              <TabsTab value="logs" data-testid={`runbook-step-test-tab-logs-${node.id}`}>
                {t('workflow.step.testLogsTab')}
              </TabsTab>
              <TabsTab value="artifacts" data-testid={`runbook-step-test-tab-artifacts-${node.id}`}>
                {t('workflow.step.testArtifactsTab')} ({testResult?.artifacts?.length ?? 0})
              </TabsTab>
            </TabsList>
          </Tabs>

          {testTab === 'output' && (
            <div className="flex flex-col gap-1" data-testid={`runbook-step-test-outputs-${node.id}`}>
              {outputEntries.length === 0 ? (
                <div className="py-2 text-[11.5px] text-[var(--rh-text-muted)]">
                  {t('workflow.step.noOutputsYet')}
                </div>
              ) : (
                outputEntries.map((entry) => (
                  <div
                    key={entry.key}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5 text-[11px]"
                  >
                    <button
                      type="button"
                      title={entry.token}
                      onClick={() => {
                        void copyTextSafe(entry.token);
                        setCopiedVarKey(entry.key);
                        window.setTimeout(() => setCopiedVarKey(''), 1200);
                      }}
                      className="mono cursor-pointer text-left font-medium text-[var(--rh-primary)] hover:underline"
                    >
                      {stripCjkInMono(entry.key)}
                      {copiedVarKey === entry.key ? ' [copied]' : ''}
                    </button>
                    <span
                      className={cn(
                        'min-w-0 max-w-full break-all text-[var(--rh-text-secondary)]',
                        entry.value && isPureAscii(entry.value) && 'mono',
                      )}
                    >
                      {entry.value && isPureAscii(entry.value)
                        ? stripCjkInMono(entry.value)
                        : entry.value || '-'}
                    </span>
                  </div>
                ))
              )}
            </div>
          )}

          {testTab === 'logs' && (
            <div
              className="max-h-[180px] overflow-y-auto rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-terminal)] px-3 py-2 text-[11px] leading-[1.45] text-[var(--rh-term-fg)]"
              data-testid={`runbook-step-test-logs-${node.id}`}
            >
              {liveLogChunks.length > 0 ? (
                liveLogChunks.map((c, idx) => {
                  const chunkHasCjk = hasCjk(c.chunk);
                  return (
                    <div
                      key={`${c.ts}-${idx}`}
                      className={cn(
                        'whitespace-pre-wrap break-words',
                        c.stream === 'stderr' && 'text-[var(--rh-term-red)]',
                      )}
                    >
                      <span
                        className={chunkHasCjk ? undefined : 'mono'}
                        style={chunkHasCjk ? { fontFamily: 'var(--rh-font-sans)' } : undefined}
                      >
                        {chunkHasCjk ? c.chunk : stripCjkInMono(c.chunk)}
                      </span>
                    </div>
                  );
                })
              ) : testResult?.logsExcerpt ? (
                <div
                  className={cn(
                    'whitespace-pre-wrap break-words',
                    !hasCjk(testResult.logsExcerpt) && 'mono',
                  )}
                >
                  {hasCjk(testResult.logsExcerpt)
                    ? testResult.logsExcerpt
                    : stripCjkInMono(testResult.logsExcerpt)}
                </div>
              ) : (
                <div className="text-[var(--rh-term-muted)]">-</div>
              )}
            </div>
          )}

          {testTab === 'artifacts' && (
            <div className="flex flex-col gap-2" data-testid={`runbook-step-test-artifacts-${node.id}`}>
              {(testResult?.artifacts ?? []).length === 0 ? (
                <div className="py-2 text-[11.5px] text-[var(--rh-text-muted)]">-</div>
              ) : (
                (testResult?.artifacts ?? []).map((art) => (
                  <InlineArtifactCard key={art.id} artifact={art} locale={locale} />
                ))
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
