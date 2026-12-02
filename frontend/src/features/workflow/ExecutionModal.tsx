import {
  ActivityIcon,
  AlertTriangleIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  BotIcon,
  CheckCircle2Icon,
  CheckIcon,
  CopyIcon,
  DownloadIcon,
  FileTextIcon,
  HistoryIcon,
  Link2Icon,
  Loader2Icon,
  PlayIcon,
  QrCodeIcon,
  RotateCcwIcon,
  ServerIcon,
  SettingsIcon,
  ShieldCheckIcon,
  SkipForwardIcon,
  SquareIcon,
  TableIcon,
  TerminalIcon,
  XCircleIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CodeBlock,
  ConfirmDialog,
  Dialog,
  DialogFooter,
  DialogPopup,
  Input,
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
  flattenOutputKeys,
  extractOutputValueByPath,
  type HostRunState,
  type PreFlightCheckItem,
  type ResolveApprovalRequest,
  type RunDetail,
  type StepLogDTO,
  type StepLogStreamChunk,
  type TestStepResult,
  type WorkflowAgentHandoffPayload,
  type WorkflowApprovalRequest,
  type WorkflowArtifact,
  type WorkflowDefinition,
  type WorkflowInputField,
  type WorkflowNode,
} from '@/lib/workflow-types';
import {
  isZhLocale,
  localizeNodeTitle,
  localizeRunStatus,
  localizeWorkflowName,
  localizeWorkflowText,
  runStatusBadgeVariant,
} from './workflowLocalization';

export interface ExecutionModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  workflow: WorkflowDefinition;
  hosts: HostRecord[];
  /** Active full run or historical run being inspected */
  runDetail: RunDetail | null;
  /** Recent runs for this workflow to power the history switcher dropdown */
  recentRuns?: RunDetail[];
  /** Optional single-step test mode */
  testStepNode?: WorkflowNode | null;
  testStepResult?: TestStepResult | null;
  testStepRunning?: boolean;
  /** Live log stream chunks for active run or test step */
  liveLogChunks?: StepLogStreamChunk[];
  running?: boolean;
  retryingFailedHosts?: boolean;
  resolvingApproval?: boolean;
  onSelectRun?: (runId: string) => void;
  onRerunAll?: () => Promise<void> | void;
  onRerunTestStep?: (
    node: WorkflowNode,
    opts?: { confirmed?: boolean; approvalId?: string; tweakValues?: Record<string, unknown> },
  ) => Promise<void> | void;
  onRejectTestStepApproval?: (approvalId: string) => Promise<void> | void;
  onRetryFailedHosts?: (runId: string) => Promise<void> | void;
  onRerunFromNode?: (runId: string, nodeId: string) => Promise<void> | void;
  onResolveApproval?: (req: ResolveApprovalRequest) => Promise<void> | void;
  onCancelRun?: (runId: string) => Promise<void> | void;
  onAskAgentRescue?: (payload: WorkflowAgentHandoffPayload) => void;
  /** Wave 26: Navigate to Settings -> Probe Hub when Step 5 blocks on an unready Probe Hub */
  onOpenProbeHubSettings?: () => void;
  /** Wave 26: Initialize a fallback Probe Hub on an eligible public-IP host (guarded by ConfirmDialog) */
  onInitFallbackProbeHub?: (hostId: string) => Promise<void> | void;
  /** Wave 26: Loading flag while initializing fallback Probe Hub */
  initFallbackHubBusy?: boolean;
  /** Wave 26: Re-run workflow with skipProbeIfUnready: true so Steps 1-4 succeed and Step 5 tags 待装探针 */
  onRunSkipProbeIfUnready?: () => Promise<void> | void;
}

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

function formatDurationShort(ms?: number): string {
  if (!ms || !Number.isFinite(ms) || ms <= 0) return '';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

function formatOutputValue(val: unknown): string {
  if (val === null || val === undefined) return '-';
  if (typeof val === 'string') return val.length > 220 ? `${val.slice(0, 217)}...` : val;
  if (typeof val === 'number' || typeof val === 'boolean') return String(val);
  try {
    const s = JSON.stringify(val);
    return s.length > 220 ? `${s.slice(0, 217)}...` : s;
  } catch {
    return String(val);
  }
}

function formatRunTimestamp(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso.slice(0, 16);
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  const ss = String(d.getSeconds()).padStart(2, '0');
  return `${hh}:${mm}:${ss}`;
}

/** Pure-JS offline SVG QR renderer with white quiet zone (0 external CDN, works in Light/Dark & jsdom). */
function OfflineQrArtifact({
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
    if (!artifact.value) {
      setSvgDataUri('');
      return;
    }
    void import('qrcode')
      .then((mod) => {
        const QRCode = mod.default ?? mod;
        return QRCode.toString(artifact.value, {
          type: 'svg',
          margin: 2,
          width: 156,
          errorCorrectionLevel: 'M',
          color: { dark: '#111827', light: '#ffffff' },
        });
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
  }, [artifact.value]);

  return (
    <Card className="p-2.5" data-testid={`exec-artifact-qr-${artifact.id}`}>
      <div className="mb-2 flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
          <QrCodeIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
          <span className="truncate">{localizeWorkflowText(artifact.title, locale)}</span>
        </div>
        <Button
          type="button"
          size="xs"
          variant="outline"
          onClick={() => {
            void copyTextSafe(artifact.value);
            setCopied(true);
            window.setTimeout(() => setCopied(false), 1500);
          }}
        >
          {copied ? <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" /> : <CopyIcon className="h-3 w-3" />}
          <span>{copied ? t('core.agent.action.copied') : t('workflow.artifact.copyPayload')}</span>
        </Button>
      </div>
      <div className="flex flex-col items-center gap-1.5">
        {svgDataUri && (
          <div className="inline-flex rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-white p-2">
            <img
              src={svgDataUri}
              alt={artifact.title}
              width={156}
              height={156}
              className="block h-[156px] w-[156px]"
              data-testid={`exec-artifact-qr-img-${artifact.id}`}
            />
          </div>
        )}
        <div
          className={cn(
            'w-full truncate rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)] px-2 py-1 text-center text-[10.5px] text-[var(--rh-text-secondary)]',
            !hasCjk(artifact.value) && 'mono',
          )}
        >
          {hasCjk(artifact.value) ? artifact.value : stripCjkInMono(artifact.value)}
        </div>
      </div>
    </Card>
  );
}

function ArtifactRenderer({
  artifact,
  locale,
}: {
  artifact: WorkflowArtifact;
  locale: string;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [copied, setCopied] = useState(false);
  const [sortCol, setSortCol] = useState('');
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('asc');

  const handleCopy = () => {
    void copyTextSafe(artifact.value);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  if (artifact.kind === 'qr') {
    return <OfflineQrArtifact artifact={artifact} locale={locale} />;
  }

  if (artifact.kind === 'metrics_table') {
    const rows = Array.isArray(artifact.rows) ? artifact.rows : [];
    const columns =
      Array.isArray(artifact.columns) && artifact.columns.length > 0
        ? artifact.columns
        : Array.from(new Set(rows.flatMap((r) => Object.keys(r))));
    const sorted = !sortCol
      ? rows
      : [...rows].sort((a, b) => {
          const av = a[sortCol];
          const bv = b[sortCol];
          const an = typeof av === 'number' ? av : Number(String(av ?? '').replace(/[^0-9.-]/g, ''));
          const bn = typeof bv === 'number' ? bv : Number(String(bv ?? '').replace(/[^0-9.-]/g, ''));
          const cmp =
            Number.isFinite(an) && Number.isFinite(bn) && String(av ?? '').trim() !== '' && String(bv ?? '').trim() !== ''
              ? an - bn
              : String(av ?? '').localeCompare(String(bv ?? ''));
          return sortDir === 'asc' ? cmp : -cmp;
        });

    return (
      <Card className="p-2.5" data-testid={`exec-artifact-table-${artifact.id}`}>
        <div className="mb-2 flex items-center justify-between gap-2">
          <div className="flex items-center gap-1.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
            <TableIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
            <span>{localizeWorkflowText(artifact.title, locale)}</span>
          </div>
          <Badge variant="neutral" className="mono text-[10px]">
            {rows.length} rows
          </Badge>
        </div>
        <div className="max-w-full overflow-x-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]">
          <table className="w-full border-collapse text-left text-[11px]">
            <thead className="bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)]">
              <tr>
                {columns.map((col) => (
                  <th key={col} className="border-b border-[var(--rh-border-subtle)] px-2 py-1 font-semibold">
                    <button
                      type="button"
                      onClick={() => {
                        if (sortCol === col) setSortDir((d) => (d === 'asc' ? 'desc' : 'asc'));
                        else {
                          setSortCol(col);
                          setSortDir('asc');
                        }
                      }}
                      className="inline-flex cursor-pointer items-center gap-1"
                    >
                      <span>{col}</span>
                      {sortCol === col &&
                        (sortDir === 'asc' ? (
                          <ArrowUpIcon className="h-3 w-3" />
                        ) : (
                          <ArrowDownIcon className="h-3 w-3" />
                        ))}
                    </button>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {sorted.map((r, rIdx) => (
                <tr key={rIdx} className="border-b border-[var(--rh-border-subtle)]/70 last:border-b-0">
                  {columns.map((col) => {
                    const txt = r[col] === undefined || r[col] === null ? '-' : String(r[col]);
                    const ascii = isPureAscii(txt);
                    return (
                      <td key={col} className={cn('px-2 py-1 text-[var(--rh-text-primary)]', ascii && 'mono')}>
                        {ascii ? txt : txt}
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Card>
    );
  }

  if (artifact.kind === 'text_file') {
    return (
      <Card className="p-2.5" data-testid={`exec-artifact-file-${artifact.id}`}>
        <div className="mb-2 flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
            <FileTextIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
            <span className="truncate">{localizeWorkflowText(artifact.title, locale)}</span>
          </div>
          <div className="flex shrink-0 items-center gap-1">
            <Button type="button" size="xs" variant="outline" onClick={handleCopy}>
              {copied ? <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" /> : <CopyIcon className="h-3 w-3" />}
              <span>{copied ? t('core.agent.action.copied') : t('core.agent.action.copy')}</span>
            </Button>
            <Button
              type="button"
              size="xs"
              variant="outline"
              onClick={() => downloadTextFile(artifact.filename || `${artifact.id}.txt`, artifact.value)}
            >
              <DownloadIcon className="h-3 w-3" />
              <span>{t('workflow.artifact.download')}</span>
            </Button>
          </div>
        </div>
        {isPureAscii(artifact.value) ? (
          <CodeBlock code={artifact.value} className="max-h-[140px]" />
        ) : (
          <div
            className="max-h-[140px] overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words text-[var(--rh-text-primary)]"
            style={{ fontFamily: 'var(--rh-font-sans)' }}
          >
            {artifact.value}
          </div>
        )}
      </Card>
    );
  }

  // Default: url_copy
  return (
    <Card className="p-2.5" data-testid={`exec-artifact-url-${artifact.id}`}>
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
          <Link2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
          <span className="truncate">{localizeWorkflowText(artifact.title, locale)}</span>
        </div>
        <Button type="button" size="xs" variant="primary" onClick={handleCopy}>
          {copied ? <CheckIcon className="h-3 w-3" /> : <CopyIcon className="h-3 w-3" />}
          <span>{copied ? t('core.agent.action.copied') : t('workflow.artifact.copyUrl')}</span>
        </Button>
      </div>
      <div
        className={cn(
          'mt-1.5 break-all rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-1 text-[11px] text-[var(--rh-text-primary)]',
          !hasCjk(artifact.value) && 'mono',
        )}
      >
        {hasCjk(artifact.value) ? artifact.value : stripCjkInMono(artifact.value)}
      </div>
    </Card>
  );
}

function ApprovalPauseBanner({
  approval,
  locale,
  hosts,
  isBatchGuard,
  remainingHostCount,
  firstHostName,
  busy,
  onApprove,
  onReject,
}: {
  approval: WorkflowApprovalRequest;
  locale: string;
  hosts: HostRecord[];
  isBatchGuard: boolean;
  remainingHostCount: number;
  firstHostName?: string;
  busy: boolean;
  onApprove: (tweakParams?: Record<string, unknown>) => Promise<void>;
  onReject: () => Promise<void>;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);
  const tweakFields: WorkflowInputField[] = approval.tweakFields ?? [];
  const [tweaks, setTweaks] = useState<Record<string, unknown>>(() => {
    const init: Record<string, unknown> = { ...(approval.currentValues ?? {}) };
    for (const f of tweakFields) {
      if (init[f.key] === undefined && f.defaultValue !== undefined) {
        init[f.key] = f.defaultValue;
      }
    }
    return init;
  });
  const [err, setErr] = useState('');

  useEffect(() => {
    const init: Record<string, unknown> = { ...(approval.currentValues ?? {}) };
    for (const f of approval.tweakFields ?? []) {
      if (init[f.key] === undefined && f.defaultValue !== undefined) {
        init[f.key] = f.defaultValue;
      }
    }
    setTweaks(init);
    setErr('');
  }, [approval.approvalId, approval.currentValues, approval.tweakFields]);

  const submit = async (approve: boolean) => {
    setErr('');
    try {
      if (approve) {
        await onApprove(tweakFields.length > 0 ? tweaks : undefined);
      } else {
        await onReject();
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const title = isBatchGuard
    ? firstHostName
      ? `${tFallback(locale, 'workflow.execModal.batchGuardTitle', '第 1 台验证通过，等待确认推送其余主机', 'First host verified, ready for remaining hosts')} (${firstHostName})`
      : tFallback(locale, 'workflow.execModal.batchGuardTitle', '第 1 台验证通过，等待确认推送其余主机', 'First host verified, ready for remaining hosts')
    : approval.nodeLabel ||
      tFallback(locale, 'workflow.execModal.manualPauseTitle', '已在显式人工停顿点暂停', 'Paused at manual checkpoint');

  const approveLabel = isBatchGuard
    ? remainingHostCount > 0
      ? isZh
        ? `放行并推送其余 ${remainingHostCount} 台`
        : `Proceed to remaining ${remainingHostCount} hosts`
      : tFallback(locale, 'workflow.execModal.batchGuardApproveBtn', '放行推送其余主机', 'Proceed to remaining hosts')
    : tFallback(locale, 'workflow.execModal.manualContinueBtn', '确认并继续执行', 'Approve & Continue');

  return (
    <div
      data-testid="exec-modal-approval-banner"
      data-approval-kind={isBatchGuard ? 'batch_first_guard' : approval.kind}
      className={cn(
        'flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border p-3 text-[12px]',
        isBatchGuard
          ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]/35'
          : 'border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/35',
      )}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 font-semibold text-[var(--rh-text-primary)]">
          <ShieldCheckIcon
            className={cn(
              'h-4 w-4 shrink-0',
              isBatchGuard ? 'text-[var(--rh-primary)]' : 'text-[var(--rh-warning)]',
            )}
          />
          <span>{title}</span>
        </div>
        <Badge variant={isBatchGuard ? 'primary' : 'warning'} className="text-[10px]">
          {isBatchGuard
            ? tFallback(locale, 'workflow.execModal.batchGuardBadge', '第 1 台护栏', '1st-Host Guard')
            : tFallback(locale, 'workflow.execModal.manualPauseBadge', '人工停顿', 'Paused')}
        </Badge>
      </div>

      {approval.summary && (
        <p className="m-0 leading-relaxed text-[var(--rh-text-secondary)]">
          {localizeWorkflowText(approval.summary, locale)}
        </p>
      )}

      {approval.command &&
        (isPureAscii(approval.command) ? (
          <CodeBlock code={approval.command} className="max-h-[110px] text-[11px]" />
        ) : (
          <div
            className="max-h-[110px] overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2 text-[11px] whitespace-pre-wrap break-words text-[var(--rh-text-primary)]"
            style={{ fontFamily: 'var(--rh-font-sans)' }}
          >
            {approval.command}
          </div>
        ))}

      {tweakFields.length > 0 && (
        <div className="grid grid-cols-1 gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5 sm:grid-cols-2">
          {tweakFields.map((f) => {
            const val = tweaks[f.key];
            const fLabel = localizeWorkflowText(f.label || f.key, locale);
            return (
              <label key={f.key} className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                <span>{fLabel}</span>
                {f.type === 'boolean' ? (
                  <Switch
                    checked={Boolean(val)}
                    aria-label={fLabel}
                    onCheckedChange={(checked) => setTweaks((p) => ({ ...p, [f.key]: checked }))}
                  />
                ) : f.type === 'number' ? (
                  <Input
                    type="number"
                    className="mono h-7 text-[11.5px]"
                    value={val === undefined || val === null ? '' : String(val)}
                    onChange={(e) =>
                      setTweaks((p) => ({
                        ...p,
                        [f.key]: e.target.value === '' ? '' : Number(e.target.value),
                      }))
                    }
                  />
                ) : f.type === 'host' ? (
                  <Select
                    value={typeof val === 'string' ? val : ''}
                    onValueChange={(v) => v && setTweaks((p) => ({ ...p, [f.key]: v }))}
                  >
                    <SelectTrigger className="h-7 text-[11.5px]">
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
                ) : f.type === 'textarea' ? (
                  <Textarea
                    rows={2}
                    value={val === undefined || val === null ? '' : String(val)}
                    onChange={(e) => setTweaks((p) => ({ ...p, [f.key]: e.target.value }))}
                  />
                ) : (
                  <Input
                    className="h-7 text-[11.5px]"
                    value={val === undefined || val === null ? '' : String(val)}
                    onChange={(e) => setTweaks((p) => ({ ...p, [f.key]: e.target.value }))}
                  />
                )}
              </label>
            );
          })}
        </div>
      )}

      {err && (
        <Alert variant="danger" className="py-1.5 text-[11px]">
          {err}
        </Alert>
      )}

      <div className="flex flex-wrap items-center justify-end gap-2">
        <Button
          type="button"
          size="xs"
          variant="outline"
          disabled={busy}
          data-testid="exec-modal-approval-reject-btn"
          onClick={() => void submit(false)}
        >
          <XCircleIcon className="h-3.5 w-3.5" />
          <span>{t('workflow.approval.rejectBtn')}</span>
        </Button>
        <Button
          type="button"
          size="xs"
          variant="primary"
          disabled={busy}
          data-testid="exec-modal-approval-approve-btn"
          onClick={() => void submit(true)}
        >
          {busy ? (
            <Loader2Icon className="h-3.5 w-3.5 animate-spin motion-reduce:animate-none" />
          ) : (
            <CheckCircle2Icon className="h-3.5 w-3.5" />
          )}
          <span>{approveLabel}</span>
        </Button>
      </div>
    </div>
  );
}

interface ParsedProbeOutcome {
  kind: 'hub_unready' | 'online' | 'pending_report' | 'skipped_pending_probe';
  cpuPct?: number;
  memPct?: number;
  reportLatencyMs?: number;
  reportedAt?: string;
  troubleshootHints: string[];
  probeFallbackEligible: boolean;
  probeFallbackHostId?: string;
  preFlightChecks: PreFlightCheckItem[];
  autoTag?: string;
}

function parseFiniteNum(v: unknown): number | undefined {
  if (typeof v === 'number' && Number.isFinite(v)) return v;
  if (typeof v === 'string' && v.trim() !== '') {
    const n = Number(v);
    if (Number.isFinite(n)) return n;
  }
  return undefined;
}

const DEFAULT_EN_PROBE_TROUBLESHOOT_HINTS: readonly string[] = [
  'Verify the target host can reach the Probe Hub URL (outbound HTTPS connectivity & DNS resolution).',
  'Confirm target host firewall / security group allows outbound port 443 connections.',
  'Confirm the Probe Hub write secret matches the host token and the Probe Hub service is running.',
  'Check the target host system clock for drift (NTP sync).',
];

const DEFAULT_ZH_PROBE_TROUBLESHOOT_HINTS: readonly string[] = [
  '确认目标主机可正常访问探针中枢上报地址（HTTPS 出站连通与 DNS 解析）',
  '确认目标主机防火墙 / 安全组未拦截 443 出站连接',
  '确认探针中枢写入密钥与当前主机令牌匹配，且中枢服务正常运行',
  '核对目标主机系统时间是否存在明显偏差（NTP 同步）',
];

function localizeProbeAutoTag(raw: unknown, isZh: boolean): string {
  const s = typeof raw === 'string' ? raw.trim() : '';
  if (isZh) {
    if (!s) return '待装探针';
    if (s === 'needs_probe' || s.toLowerCase() === 'needs probe') return '待装探针';
    if (s === 'online' || s.toLowerCase() === 'probe online') return '探针在线';
    if (s === 'pending_report' || s.toLowerCase() === 'awaiting heartbeat') return '探针待上报';
    if (s === 'offline' || s.toLowerCase() === 'probe offline') return '探针离线';
    return s;
  }
  if (!s || s === '待装探针' || s === 'needs_probe') return 'Needs Probe';
  if (s === '探针在线' || s === 'online') return 'Probe Online';
  if (s === '探针待上报' || s === 'pending_report') return 'Awaiting Heartbeat';
  if (s === '探针离线' || s === 'offline') return 'Probe Offline';
  return hasCjk(s) ? 'Needs Probe' : s;
}

function localizeProbeTroubleshootHints(raw: unknown, isZh: boolean): string[] {
  const rawHints = Array.isArray(raw)
    ? raw.map((item) => (typeof item === 'string' ? item.trim() : '')).filter(Boolean)
    : [];
  if (isZh) {
    return rawHints.length > 0 ? rawHints : [...DEFAULT_ZH_PROBE_TROUBLESHOOT_HINTS];
  }
  if (rawHints.length === 0) {
    return [...DEFAULT_EN_PROBE_TROUBLESHOOT_HINTS];
  }
  const translated: string[] = [];
  for (const h of rawHints) {
    if (!hasCjk(h)) {
      translated.push(h);
      continue;
    }
    if (/DNS|上报地址|HTTPS/i.test(h)) {
      translated.push(DEFAULT_EN_PROBE_TROUBLESHOOT_HINTS[0]);
    } else if (/防火墙|安全组|443/.test(h)) {
      translated.push(DEFAULT_EN_PROBE_TROUBLESHOOT_HINTS[1]);
    } else if (/密钥|令牌/.test(h)) {
      translated.push(DEFAULT_EN_PROBE_TROUBLESHOOT_HINTS[2]);
    } else if (/时间|NTP/i.test(h)) {
      translated.push(DEFAULT_EN_PROBE_TROUBLESHOOT_HINTS[3]);
    } else if (/自定义上报地址/.test(h)) {
      translated.push(
        'Probe is pointed at a custom reporting endpoint; awaiting first heartbeat confirmation.',
      );
    } else if (/进程已启动/.test(h)) {
      translated.push(
        'Probe service started; awaiting first live telemetry frame from Probe Hub.',
      );
    }
  }
  const deduped = Array.from(new Set(translated));
  return deduped.length > 0 ? deduped : [...DEFAULT_EN_PROBE_TROUBLESHOOT_HINTS];
}

function localizePreFlightCheckItem(
  item: PreFlightCheckItem,
  isZh: boolean,
): PreFlightCheckItem {
  if (isZh) return item;
  const key = (item.key || '').trim();
  const st = item.status;

  let title = item.title || '';
  if (!title || hasCjk(title)) {
    const titleMap: Record<string, { ready: string; warn: string; blocked: string }> = {
      hub_endpoint: {
        ready: 'Probe Hub Endpoint',
        warn: 'Probe Hub Not Configured (Skip Enabled)',
        blocked: 'Probe Hub Not Configured',
      },
      hub_credentials: {
        ready: 'Probe Write Credentials',
        warn: 'Probe Credentials Missing',
        blocked: 'Probe Credentials Missing',
      },
      hub_healthz: {
        ready: 'Probe Hub Health',
        warn: 'Probe Hub Health Warning',
        blocked: 'Probe Hub Health Warning',
      },
      probe_hub: {
        ready: 'Probe Hub Configuration & Reachability',
        warn: 'Probe Hub Configuration & Reachability',
        blocked: 'Probe Hub Configuration & Reachability',
      },
      target_host: {
        ready: 'Target Host Ready',
        warn: 'Target Host Unbound',
        blocked: 'Target Host Unbound',
      },
      target_facts: {
        ready: 'Target Profile Ready',
        warn: 'Target Profile Pending Step 1',
        blocked: 'Target Profile Pending Step 1',
      },
      target_arch: {
        ready: 'CPU Architecture Supported',
        warn: 'CPU Architecture Unknown',
        blocked: 'Unsupported CPU Architecture',
      },
      target_downloader: {
        ready: 'Downloader & TLS Tools',
        warn: 'Missing curl / wget',
        blocked: 'Missing curl / wget',
      },
      target_dns: {
        ready: 'Target DNS Healthy',
        warn: 'Abnormal DNS Detected',
        blocked: 'Abnormal DNS Detected',
      },
      target_service_mgr: {
        ready: 'Service Supervision',
        warn: 'No Standard Service Manager',
        blocked: 'No Standard Service Manager',
      },
      target_egress: {
        ready: 'Public Outbound Ready',
        warn: 'Outbound Egress Advisory',
        blocked: 'Outbound Egress Advisory',
      },
    };
    const hit = titleMap[key];
    title = hit
      ? hit[st === 'ready' ? 'ready' : st === 'blocked' ? 'blocked' : 'warn']
      : item.scope === 'server'
        ? 'Probe Hub Check'
        : 'Target Host Check';
  }

  let detail = item.detail || '';
  if (detail && hasCjk(detail)) {
    const detailMap: Record<string, { ready: string; warn: string; blocked: string }> = {
      hub_endpoint: {
        ready: 'Probe Hub reporting URL is configured and ready.',
        warn: 'Probe Hub unconfigured; set to skip this run and tag host "Needs Probe".',
        blocked: 'No Probe Hub URL configured; configure a hub, initialize a fallback hub, or skip explicitly.',
      },
      hub_credentials: {
        ready: 'Vault probe credentials present; per-host token derived in memory.',
        warn: 'Missing vault://probe/* write secret or explicit secret reference.',
        blocked: 'Missing vault://probe/* write secret or explicit secret reference.',
      },
      hub_healthz: {
        ready: 'Probe Hub /healthz reachable.',
        warn: 'Probe Hub /healthz is currently unreachable.',
        blocked: 'Probe Hub /healthz is currently unreachable.',
      },
      probe_hub: {
        ready: 'Probe Hub configured and reachable.',
        warn: 'Hub unconfigured; set to skip this run and tag host "Needs Probe".',
        blocked: 'No active Probe Hub configured; configure a hub, initialize a fallback hub, or explicitly skip.',
      },
      target_host: {
        ready: 'Target host bound.',
        warn: 'Bind a target host to run architecture and egress pre-flight checks.',
        blocked: 'Bind a target host to run architecture and egress pre-flight checks.',
      },
      target_facts: {
        ready: 'Target profile cached.',
        warn: 'No cached profile yet; Step 1 will inspect arch, downloader, and DNS automatically.',
        blocked: 'No cached profile yet; Step 1 will inspect arch, downloader, and DNS automatically.',
      },
      target_arch: {
        ready: 'Supported Linux architecture detected (amd64 / arm64).',
        warn: 'Run host inspection to confirm amd64 or arm64.',
        blocked: 'cfsm-agent only supports linux/amd64 and linux/arm64.',
      },
      target_downloader: {
        ready: 'Required downloader and TLS tools detected.',
        warn: 'Neither curl nor wget found on target host.',
        blocked: 'Neither curl nor wget found on target host.',
      },
      target_dns: {
        ready: 'No abnormal DNS resolvers detected.',
        warn: 'Unreliable local DNS may break Probe Hub domain resolution.',
        blocked: 'Unreliable local DNS may break Probe Hub domain resolution.',
      },
      target_service_mgr: {
        ready: 'Managed by host service manager with auto-restart.',
        warn: 'Neither systemd nor OpenRC detected; will fall back to background daemon.',
        blocked: 'Neither systemd nor OpenRC detected; will fall back to background daemon.',
      },
      target_egress: {
        ready: 'Public egress available for unidirectional HTTPS heartbeat reporting.',
        warn: 'Target uses NAT or IPv6-only egress; verify outbound HTTPS access to Probe Hub.',
        blocked: 'Target uses NAT or IPv6-only egress; verify outbound HTTPS access to Probe Hub.',
      },
    };
    const hit = detailMap[key];
    detail = hit
      ? hit[st === 'ready' ? 'ready' : st === 'blocked' ? 'blocked' : 'warn']
      : '';
  }

  let remediation = item.remediation;
  if (remediation && hasCjk(remediation)) {
    const remMap: Record<string, string> = {
      hub_endpoint: 'Open Settings -> Probe Hub or initialize a fallback hub on an eligible public host.',
      hub_credentials: 'Save or initialize credentials in Settings -> Probe Hub.',
      hub_healthz: 'Check Probe Hub DNS, TLS certificate, or network proxy settings.',
      probe_hub: 'Open Settings -> Probe Hub or initialize a fallback hub on this public host.',
      target_host: 'Select a target host in the playbook target bar.',
      target_arch: 'Use a custom probe script or skip probe installation on this host.',
      target_downloader: 'Install curl and ca-certificates on the target host.',
      target_dns: 'Repair /etc/resolv.conf (e.g. 1.1.1.1 / 8.8.8.8) before installing probe.',
      target_service_mgr: 'Probe daemon may need restarting after host reboot.',
      target_egress: 'Use a dual-stack or Cloudflare Probe Hub for IPv6-only hosts.',
    };
    remediation = remMap[key] ?? undefined;
  }

  return {
    ...item,
    title,
    detail,
    ...(remediation ? { remediation } : { remediation: undefined }),
  };
}

function sanitizeEnglishProbeText(text: string): string {
  return text
    .replaceAll('待装探针', 'Needs Probe')
    .replaceAll('探针在线', 'Probe Online')
    .replaceAll('探针待上报', 'Awaiting Heartbeat')
    .replaceAll('探针离线', 'Probe Offline');
}

function parseStepProbeOutcome(
  step: {
    nodeId: string;
    customNodeId?: string;
    status: string;
    error?: string;
    output?: Record<string, unknown>;
    hostId?: string;
  },
  hosts: HostRecord[],
  workflow: WorkflowDefinition,
  isZh: boolean,
): ParsedProbeOutcome | null {
  const out = step.output && typeof step.output === 'object' ? step.output : {};
  const isProbeStep =
    step.customNodeId === 'official.probe.cfsm' || step.nodeId === 'step5_cfsm';
  const probeStatus =
    typeof out.probeStatus === 'string' ? out.probeStatus.trim().toLowerCase() : '';
  const hasExplicitProbeOutput =
    Boolean(probeStatus) ||
    out.probeHubUnready !== undefined ||
    out.heartbeatVerified !== undefined ||
    (isProbeStep && out.skipped !== undefined);

  const stLow = step.status.toLowerCase();
  const isFailed = stLow === 'failed' || stLow === 'fail' || stLow === 'error';
  const errorMatchesHubUnready = Boolean(
    isProbeStep &&
      isFailed &&
      /probe_hub_unready|探针中枢尚未就绪|探针中枢未就绪|probe hub not ready|hub unready/i.test(
        step.error || '',
      ),
  );

  if (!hasExplicitProbeOutput && !errorMatchesHubUnready) {
    return null;
  }

  const candidateHostId =
    (typeof out.probeFallbackHostId === 'string' && out.probeFallbackHostId.trim()) ||
    step.hostId ||
    workflow.targetHostIds?.[0] ||
    '';
  const candidateHost = candidateHostId ? hosts.find((h) => h.id === candidateHostId) : undefined;
  const fallbackEligible =
    typeof out.probeFallbackEligible === 'boolean'
      ? Boolean(out.probeFallbackEligible && candidateHostId)
      : Boolean(
          candidateHost &&
            candidateHost.networkMode !== 'nat' &&
            candidateHost.status !== 'offline',
        );
  const preFlightChecks: PreFlightCheckItem[] = Array.isArray(out.preFlightChecks)
    ? (out.preFlightChecks as PreFlightCheckItem[]).map((item) =>
        localizePreFlightCheckItem(item, isZh),
      )
    : [];

  if (Boolean(out.probeHubUnready) || probeStatus === 'hub_unready' || errorMatchesHubUnready) {
    return {
      kind: 'hub_unready',
      troubleshootHints: [],
      probeFallbackEligible: fallbackEligible,
      probeFallbackHostId: candidateHostId || undefined,
      preFlightChecks,
    };
  }

  if (probeStatus === 'online' || out.heartbeatVerified === true) {
    return {
      kind: 'online',
      cpuPct: parseFiniteNum(out.cpuPct),
      memPct: parseFiniteNum(out.memPct),
      reportLatencyMs: parseFiniteNum(out.reportLatencyMs),
      reportedAt: typeof out.reportedAt === 'string' ? out.reportedAt : undefined,
      troubleshootHints: [],
      probeFallbackEligible: false,
      preFlightChecks,
    };
  }

  if (
    probeStatus === 'skipped_pending_probe' ||
    Boolean(out.skipped && out.skipProbeIfUnready) ||
    (isProbeStep && Boolean(out.skipped))
  ) {
    return {
      kind: 'skipped_pending_probe',
      troubleshootHints: [],
      probeFallbackEligible: false,
      preFlightChecks,
      autoTag: localizeProbeAutoTag(out.autoTag, isZh),
    };
  }

  if (
    probeStatus === 'pending_report' ||
    (isProbeStep && out.heartbeatVerified === false && !out.skipped)
  ) {
    return {
      kind: 'pending_report',
      troubleshootHints: localizeProbeTroubleshootHints(out.troubleshootHints, isZh),
      probeFallbackEligible: false,
      preFlightChecks,
    };
  }

  return null;
}

interface ExecStepViewItem {
  nodeId: string;
  customNodeId?: string;
  title: string;
  nodeType: string;
  status: string;
  durationMs?: number;
  summary: string;
  error?: string;
  output?: Record<string, unknown>;
  logsText: string;
  hostId?: string;
  probeOutcome?: ParsedProbeOutcome | null;
}

export function ExecutionModal({
  open,
  onOpenChange,
  locale,
  workflow,
  hosts,
  runDetail,
  recentRuns = [],
  testStepNode = null,
  testStepResult = null,
  testStepRunning = false,
  liveLogChunks = [],
  running = false,
  retryingFailedHosts = false,
  resolvingApproval = false,
  onSelectRun,
  onRerunAll,
  onRerunTestStep,
  onRejectTestStepApproval,
  onRetryFailedHosts,
  onRerunFromNode,
  onResolveApproval,
  onCancelRun,
  onAskAgentRescue,
  onOpenProbeHubSettings,
  onInitFallbackProbeHub,
  initFallbackHubBusy = false,
  onRunSkipProbeIfUnready,
}: ExecutionModalProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const t = (k: string) => translate(locale, k);
  const [activeTab, setActiveTab] = useState<'structured' | 'logs'>('structured');
  const [focusedStepId, setFocusedStepId] = useState<string>('');
  const [localRetryingHosts, setLocalRetryingHosts] = useState(false);
  const [copiedLogs, setCopiedLogs] = useState(false);
  const [fallbackConfirmOpen, setFallbackConfirmOpen] = useState(false);
  const [localFallbackBusy, setLocalFallbackBusy] = useState(false);
  const [fallbackError, setFallbackError] = useState('');
  const [fallbackReadyNotice, setFallbackReadyNotice] = useState(false);
  const [skipRerunning, setSkipRerunning] = useState(false);

  useEffect(() => {
    if (!open) return;
    setFallbackConfirmOpen(false);
    setFallbackError('');
    setFallbackReadyNotice(false);
    setSkipRerunning(false);
  }, [open, runDetail?.id, testStepNode?.id]);

  const isSingleStepMode = Boolean(testStepNode && !runDetail);
  const isRunning = running || testStepRunning || runDetail?.status === 'running';
  const effectiveStatus = isSingleStepMode
    ? testStepRunning
      ? 'running'
      : testStepResult?.status || 'pending'
    : runDetail?.status || 'idle';

  const snapshotNodes = useMemo(
    () =>
      (runDetail?.definitionSnapshot?.nodes?.length
        ? runDetail.definitionSnapshot.nodes
        : workflow.nodes
      ).filter((n) => n.type !== 'trigger.form' && n.type !== 'trigger.cron'),
    [runDetail?.definitionSnapshot?.nodes, workflow.nodes],
  );

  // Build unified step rows for either single-step test or full run
  const stepItems = useMemo<ExecStepViewItem[]>(() => {
    if (isSingleStepMode && testStepNode) {
      const title = localizeNodeTitle(testStepNode, locale, null, Boolean(workflow.templateId || workflow.isOfficial));
      const status = testStepRunning ? 'running' : testStepResult?.status || 'pending';
      const summary = testStepRunning
        ? isZh
          ? '正在试跑该步骤...'
          : 'Testing step...'
        : testStepResult?.error
          ? testStepResult.error
          : testStepResult?.status === 'waiting_approval'
            ? isZh
              ? '等待确认执行'
              : 'Waiting for approval'
            : testStepResult?.status === 'completed'
              ? isZh
                ? `单步试跑通过${testStepResult.outputKeys?.length ? ` · 输出 ${testStepResult.outputKeys.length} 项字段` : ''}`
                : `Step test passed${testStepResult.outputKeys?.length ? ` · ${testStepResult.outputKeys.length} output fields` : ''}`
              : isZh
                ? '等待试跑'
                : 'Ready to test';
      const customNodeId = testStepNode.inlineDef?.id || testStepNode.customNodeId;
      const probeOutcome = parseStepProbeOutcome(
        {
          nodeId: testStepNode.id,
          customNodeId,
          status,
          error: testStepResult?.error,
          output: testStepResult?.output,
          hostId: testStepNode.hostId || workflow.targetHostIds?.[0],
        },
        hosts,
        workflow,
        isZh,
      );
      const displaySummary =
        !isZh && probeOutcome?.kind === 'hub_unready' && hasCjk(summary)
          ? t('workflow.preflight.unreadyBannerTitle')
          : !isZh && probeOutcome?.kind === 'online' && hasCjk(summary)
            ? t('workflow.probeStatus.onlineDesc')
            : !isZh && probeOutcome?.kind === 'pending_report' && hasCjk(summary)
              ? t('workflow.probeStatus.pendingDesc')
              : !isZh && probeOutcome?.kind === 'skipped_pending_probe' && hasCjk(summary)
                ? t('workflow.probeStatus.skippedDesc')
                : summary;
      return [
        {
          nodeId: testStepNode.id,
          customNodeId,
          title,
          nodeType: testStepNode.type,
          status,
          durationMs: testStepResult?.durationMs,
          summary: displaySummary,
          error: testStepResult?.error,
          output: testStepResult?.output,
          logsText: testStepResult?.logsExcerpt || '',
          hostId: testStepNode.hostId || workflow.targetHostIds?.[0],
          probeOutcome,
        },
      ];
    }

    if (!runDetail) return [];

    const logsByNode = new Map<string, StepLogDTO[]>();
    for (const st of runDetail.steps ?? []) {
      const list = logsByNode.get(st.nodeId) ?? [];
      list.push(st);
      logsByNode.set(st.nodeId, list);
    }

    const nodeStates = runDetail.nodeStates ?? {};
    const orderedIds: string[] = [];
    const seen = new Set<string>();
    for (const n of snapshotNodes) {
      orderedIds.push(n.id);
      seen.add(n.id);
    }
    for (const nid of Object.keys(nodeStates)) {
      if (!seen.has(nid)) {
        orderedIds.push(nid);
        seen.add(nid);
      }
    }
    for (const st of runDetail.steps ?? []) {
      if (!seen.has(st.nodeId)) {
        orderedIds.push(st.nodeId);
        seen.add(st.nodeId);
      }
    }

    const nodeById = new Map(snapshotNodes.map((n) => [n.id, n]));

    return orderedIds.map((nid) => {
      const n = nodeById.get(nid);
      const ns = nodeStates[nid];
      const stepLogs = logsByNode.get(nid) ?? [];
      const latestLog = stepLogs[stepLogs.length - 1];
      const status = ns?.status || latestLog?.status || (runDetail.stoppedEarlyByAi ? 'skipped' : 'pending');
      const title = n
        ? localizeNodeTitle(n, locale, null, Boolean(workflow.templateId || workflow.isOfficial))
        : nid;
      const mergedLogs = stepLogs
        .map((sl) => {
          const prefix = sl.hostId ? `[${sl.hostId}] ` : '';
          return sl.logsText ? `${prefix}${sl.logsText}` : sl.errorText ? `${prefix}[error] ${sl.errorText}` : '';
        })
        .filter(Boolean)
        .join('\n');
      const error = ns?.error || latestLog?.errorText;
      const customNodeId = n?.inlineDef?.id || n?.customNodeId;
      const stepHostId = latestLog?.hostId || n?.hostId;
      const probeOutcome = parseStepProbeOutcome(
        {
          nodeId: nid,
          customNodeId,
          status,
          error,
          output: latestLog?.output,
          hostId: stepHostId,
        },
        hosts,
        workflow,
        isZh,
      );
      const probeSummaryFallback =
        probeOutcome?.kind === 'hub_unready'
          ? t('workflow.preflight.unreadyBannerTitle')
          : probeOutcome?.kind === 'online'
            ? t('workflow.probeStatus.onlineDesc')
            : probeOutcome?.kind === 'pending_report'
              ? t('workflow.probeStatus.pendingDesc')
              : probeOutcome?.kind === 'skipped_pending_probe'
                ? t('workflow.probeStatus.skippedDesc')
                : '';
      const localizedNsSummary =
        ns?.summary && !(!isZh && probeOutcome && hasCjk(ns.summary)) ? ns.summary : '';
      const localizedError =
        error && !(!isZh && probeOutcome && hasCjk(error)) ? error : '';
      const summary =
        localizedNsSummary ||
        localizedError ||
        probeSummaryFallback ||
        (status === 'skipped' && runDetail.stoppedEarlyByAi
          ? isZh
            ? '由 AI 判断无需执行，已安全跳过'
            : 'Skipped safely after AI early-stop decision'
          : status === 'running'
            ? isZh
              ? '正在执行...'
              : 'Running...'
            : status === 'passed' || status === 'completed' || status === 'success' || status === 'pass'
              ? isZh
                ? '执行完成'
                : 'Completed'
              : localizeRunStatus(locale, status));
      return {
        nodeId: nid,
        customNodeId,
        title,
        nodeType: n?.type || latestLog?.blockType || '',
        status,
        durationMs: ns?.durationMs ?? latestLog?.durationMs,
        summary,
        error,
        output: latestLog?.output,
        logsText: mergedLogs,
        hostId: stepHostId,
        probeOutcome,
      };
    });
  }, [isSingleStepMode, testStepNode, testStepRunning, testStepResult, runDetail, snapshotNodes, locale, workflow, isZh, hosts]);

  // Auto-focus failed, running, or first step when modal opens or active run changes
  useEffect(() => {
    if (!open) return;
    if (stepItems.length === 0) {
      setFocusedStepId('');
      return;
    }
    if (focusedStepId && stepItems.some((s) => s.nodeId === focusedStepId)) return;
    const priority =
      stepItems.find((s) => s.status === 'failed' || s.status === 'fail' || s.status === 'error') ??
      stepItems.find((s) => s.status === 'running') ??
      stepItems[stepItems.length - 1];
    setFocusedStepId(priority?.nodeId ?? stepItems[0].nodeId);
  }, [open, runDetail?.id, stepItems, focusedStepId]);

  const focusedStep = useMemo(
    () => stepItems.find((s) => s.nodeId === focusedStepId) ?? stepItems[0] ?? null,
    [stepItems, focusedStepId],
  );

  // Multi-host isolated status matrix
  const hostEntries = useMemo<HostRunState[]>(() => {
    if (!runDetail) return [];
    const byId = runDetail.hostStates ?? {};
    const ids = Array.from(new Set([...(runDetail.hostIds ?? []), ...Object.keys(byId)])).filter(Boolean);
    return ids.map((hid) => {
      const existing = byId[hid];
      if (existing) return existing;
      const hRec = hosts.find((h) => h.id === hid);
      return {
        hostId: hid,
        hostName: hRec?.name || hid,
        stage: '',
        status: runDetail.status === 'running' ? 'running' : 'pending',
        zeroWrite: true,
        zeroTokens: true,
        durationMs: 0,
      };
    });
  }, [runDetail, hosts]);

  const failedHostIds = useMemo(() => {
    if (!runDetail) return [];
    if (Array.isArray(runDetail.failedHostIds) && runDetail.failedHostIds.length > 0) {
      return runDetail.failedHostIds;
    }
    return hostEntries
      .filter((h) => h.status === 'failed' || h.status === 'fail' || h.status === 'error')
      .map((h) => h.hostId);
  }, [runDetail, hostEntries]);

  const passedHostCount = useMemo(
    () =>
      hostEntries.filter(
        (h) => h.status === 'passed' || h.status === 'pass' || h.status === 'completed' || h.status === 'success',
      ).length,
    [hostEntries],
  );

  const failedStep = useMemo(
    () =>
      stepItems.find(
        (s) => s.status === 'failed' || s.status === 'fail' || s.status === 'error',
      ) ?? null,
    [stepItems],
  );

  // Merge artifacts for the active run or single-step test
  const visibleArtifacts = useMemo<WorkflowArtifact[]>(() => {
    const all = isSingleStepMode ? (testStepResult?.artifacts ?? []) : (runDetail?.artifacts ?? []);
    if (!focusedStep) return all;
    const forStep = all.filter((a) => a.nodeId === focusedStep.nodeId);
    return forStep.length > 0 ? forStep : all;
  }, [isSingleStepMode, testStepResult?.artifacts, runDetail?.artifacts, focusedStep]);

  // Combined live + persisted logs for focused step
  const focusedLogsText = useMemo(() => {
    const liveLines = liveLogChunks
      .filter((c) => !focusedStep || !c.nodeId || c.nodeId === focusedStep.nodeId)
      .map((c) => `[${c.stream}] ${c.chunk}`)
      .join('\n');
    const persisted = focusedStep?.logsText || '';
    if (persisted && liveLines) return `${persisted}\n${liveLines}`;
    return liveLines || persisted;
  }, [liveLogChunks, focusedStep]);

  const structuredKvRows = useMemo(() => {
    if (!focusedStep?.output) return [];
    const isProbe = Boolean(focusedStep.probeOutcome);
    const keys = flattenOutputKeys(focusedStep.output, 2).filter((k) => {
      if (!isProbe) return true;
      return (
        k !== 'preFlightChecks' &&
        !k.startsWith('preFlightChecks.') &&
        k !== 'troubleshootHints' &&
        !k.startsWith('troubleshootHints.')
      );
    });
    return keys.slice(0, 16).map((k) => {
      const rawVal = extractOutputValueByPath(focusedStep.output, k);
      if (isProbe && k === 'autoTag') {
        return { key: k, val: localizeProbeAutoTag(rawVal, isZh) };
      }
      let formatted = formatOutputValue(rawVal);
      if (!isZh && isProbe && hasCjk(formatted)) {
        formatted = sanitizeEnglishProbeText(formatted);
      }
      return { key: k, val: formatted };
    });
  }, [focusedStep, isZh]);

  const statusDotClass = (() => {
    const st = effectiveStatus.toLowerCase();
    if (st === 'running') return 'bg-[var(--rh-primary)] animate-pulse motion-reduce:animate-none';
    if (st === 'passed' || st === 'completed' || st === 'success' || st === 'pass') return 'bg-[var(--rh-success)]';
    if (st === 'failed' || st === 'fail' || st === 'error' || st === 'aborted') return 'bg-[var(--rh-danger)]';
    if (st === 'partial' || st === 'waiting_hitl' || st === 'waiting_gate' || st === 'waiting_approval') {
      return 'bg-[var(--rh-warning)] animate-pulse motion-reduce:animate-none';
    }
    return 'bg-[var(--rh-text-muted)]';
  })();

  const statusBadgeText = runDetail?.stoppedEarlyByAi
    ? tFallback(locale, 'workflow.execModal.aiStoppedEarlyBadge', 'AI 判定提前结束', 'AI Stopped Early')
    : isSingleStepMode && effectiveStatus === 'completed'
      ? tFallback(locale, 'workflow.execModal.stepPassed', '试跑通过', 'Test Passed')
      : isSingleStepMode && effectiveStatus === 'waiting_approval'
        ? tFallback(locale, 'workflow.execModal.waitingApproval', '待确认', 'Approval Needed')
        : localizeRunStatus(locale, effectiveStatus);

  const pendingRunApproval = runDetail?.pendingApproval ?? null;
  const isBatchFirstGuardPause = Boolean(
    pendingRunApproval &&
      (pendingRunApproval.kind === 'logic.batch' ||
        Boolean(pendingRunApproval.canaryResult) ||
        (workflow.batchFirstGuard && hostEntries.length > 1)),
  );
  const firstHostForGuard =
    hostEntries.find((h) => h.hostId === runDetail?.canaryHostId)?.hostName || hostEntries[0]?.hostName;

  const handleRetryFailedHostsClick = async () => {
    if (!runDetail || localRetryingHosts || retryingFailedHosts) return;
    if (onRetryFailedHosts) {
      await onRetryFailedHosts(runDetail.id);
      return;
    }
    setLocalRetryingHosts(true);
    try {
      await WorkflowApi.retryFailedHosts(runDetail.id);
    } finally {
      setLocalRetryingHosts(false);
    }
  };

  const handleRescueAgent = () => {
    if (!onAskAgentRescue || !failedStep) return;
    const hRec = failedStep.hostId ? hosts.find((h) => h.id === failedStep.hostId) : undefined;
    onOpenChange(false);
    onAskAgentRescue({
      workflowId: workflow.id,
      workflowName: localizeWorkflowName(workflow, locale),
      runId: runDetail?.id || testStepResult?.runId,
      nodeId: failedStep.nodeId,
      nodeLabel: failedStep.title,
      nodeType: failedStep.nodeType,
      hostId: failedStep.hostId,
      hostName: hRec?.name,
      error: failedStep.error || failedStep.summary,
      logsExcerpt: failedStep.logsText?.slice(0, 1200),
    });
  };

  const hubUnreadyStep = useMemo(
    () => stepItems.find((s) => s.probeOutcome?.kind === 'hub_unready') ?? null,
    [stepItems],
  );

  const activeProbeStatusStep = useMemo(() => {
    if (focusedStep?.probeOutcome && focusedStep.probeOutcome.kind !== 'hub_unready') {
      return focusedStep;
    }
    return (
      stepItems.find(
        (s) => s.probeOutcome && s.probeOutcome.kind !== 'hub_unready',
      ) ?? null
    );
  }, [focusedStep, stepItems]);

  const execFallbackHostId = hubUnreadyStep?.probeOutcome?.probeFallbackHostId || '';
  const execFallbackHostRec = execFallbackHostId
    ? hosts.find((h) => h.id === execFallbackHostId)
    : undefined;
  const execFallbackHostName = execFallbackHostRec?.name || execFallbackHostId;
  const execFallbackEligible = Boolean(
    hubUnreadyStep?.probeOutcome?.probeFallbackEligible && execFallbackHostId,
  );

  const handleConfirmExecFallbackHub = async () => {
    if (!onInitFallbackProbeHub || !execFallbackHostId) return;
    setLocalFallbackBusy(true);
    setFallbackError('');
    try {
      await onInitFallbackProbeHub(execFallbackHostId);
      setFallbackConfirmOpen(false);
      setFallbackReadyNotice(true);
    } catch (e) {
      setFallbackError(e instanceof Error ? e.message : String(e));
    } finally {
      setLocalFallbackBusy(false);
    }
  };

  const handleRunSkipProbe = async () => {
    if (!onRunSkipProbeIfUnready || skipRerunning) return;
    setSkipRerunning(true);
    try {
      await onRunSkipProbeIfUnready();
    } finally {
      setSkipRerunning(false);
    }
  };

  const headerTitle =
    isSingleStepMode && testStepNode
      ? `${tFallback(locale, 'workflow.execModal.titleSingle', '单步试跑窗口', 'Step Test')} · ${localizeNodeTitle(testStepNode, locale, null, Boolean(workflow.templateId || workflow.isOfficial))}`
      : `${tFallback(locale, 'workflow.execModal.titleRun', '执行窗口', 'Execution')} · ${localizeWorkflowName(workflow, locale)}`;

  return (
    <>
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup
        className="max-w-[740px]"
        data-testid="execution-modal"
        closeLabel={t('core.agent.drawer.close')}
      >
        {/* Header: Live Dot + Title + Status Badge + History Run Switcher */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-4 py-3 pr-11">
          <div className="flex min-w-0 flex-1 items-center gap-2">
            <span className={cn('inline-block h-2.5 w-2.5 shrink-0 rounded-full', statusDotClass)} />
            <h2 className="m-0 min-w-0 truncate text-[14px] font-semibold text-[var(--rh-text-primary)]">
              {headerTitle}
            </h2>
            <Badge
              variant={runDetail?.stoppedEarlyByAi ? 'success' : runStatusBadgeVariant(effectiveStatus)}
              className="shrink-0 text-[10.5px]"
              data-testid="exec-modal-status-badge"
            >
              {statusBadgeText}
            </Badge>
          </div>

          {!isSingleStepMode && recentRuns.length > 0 && onSelectRun && (
            <div className="flex shrink-0 items-center gap-1.5">
              <HistoryIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
              <Select
                value={runDetail?.id || recentRuns[0].id}
                onValueChange={(v) => v && onSelectRun(v)}
              >
                <SelectTrigger
                  aria-label={tFallback(locale, 'workflow.execModal.historySwitcher', '切换历史运行记录', 'Switch execution history')}
                  data-testid="exec-modal-history-select"
                  className="h-7 w-auto min-w-[168px] max-w-[230px] text-[11px]"
                >
                  <SelectValue>
                    {(() => {
                      const cur = recentRuns.find((r) => r.id === runDetail?.id) ?? recentRuns[0];
                      return `${formatRunTimestamp(cur.startedAt)} · ${localizeRunStatus(locale, cur.status)}`;
                    })()}
                  </SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  {recentRuns.map((r) => (
                    <SelectItem key={r.id} value={r.id}>
                      {formatRunTimestamp(r.startedAt)} · {localizeRunStatus(locale, r.status)} ({r.id.slice(-6)})
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </div>
          )}
        </div>

        {/* Body */}
        <div className="flex max-h-[calc(100vh-196px)] flex-col gap-3 overflow-y-auto px-4 py-3.5">
          {stepItems.length === 0 && !isRunning ? (
            <div
              data-testid="exec-modal-empty"
              className="rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)]/40 py-10 text-center text-[12px] text-[var(--rh-text-muted)]"
            >
              {tFallback(
                locale,
                'workflow.execModal.emptyRuns',
                '尚无运行记录。点击顶部「运行」，或在右侧 AI 助手里直接说“帮我跑一下当前流程”。',
                'No runs yet. Click Run above, or ask the AI assistant to run this playbook.',
              )}
            </div>
          ) : (
            <>
              {/* 1A. Pending Full-Run Approval Banner (BatchFirstGuard or Explicit hitl.approve) */}
              {pendingRunApproval && pendingRunApproval.status === 'pending' && onResolveApproval && (
                <ApprovalPauseBanner
                  approval={pendingRunApproval}
                  locale={locale}
                  hosts={hosts}
                  isBatchGuard={isBatchFirstGuardPause}
                  remainingHostCount={Math.max(0, hostEntries.length - 1)}
                  firstHostName={firstHostForGuard}
                  busy={resolvingApproval}
                  onApprove={async (tweakParams) => {
                    await onResolveApproval({
                      runId: pendingRunApproval.runId || runDetail?.id || '',
                      approvalId: pendingRunApproval.approvalId,
                      approve: true,
                      tweakParams,
                    });
                  }}
                  onReject={async () => {
                    await onResolveApproval({
                      runId: pendingRunApproval.runId || runDetail?.id || '',
                      approvalId: pendingRunApproval.approvalId,
                      approve: false,
                    });
                  }}
                />
              )}

              {/* 1B. Pending Single-Step Test Approval Banner */}
              {isSingleStepMode &&
                testStepNode &&
                testStepResult?.status === 'waiting_approval' &&
                testStepResult.approval &&
                onRerunTestStep && (
                  <ApprovalPauseBanner
                    approval={testStepResult.approval}
                    locale={locale}
                    hosts={hosts}
                    isBatchGuard={false}
                    remainingHostCount={0}
                    busy={testStepRunning || resolvingApproval}
                    onApprove={async (tweakValues) => {
                      await onRerunTestStep(testStepNode, {
                        confirmed: true,
                        approvalId: testStepResult.approval?.approvalId,
                        tweakValues,
                      });
                    }}
                    onReject={async () => {
                      if (onRejectTestStepApproval && testStepResult.approval?.approvalId) {
                        await onRejectTestStepApproval(testStepResult.approval.approvalId);
                      }
                    }}
                  />
                )}

              {/* 1C. AI Early Stop Notice */}
              {runDetail?.stoppedEarlyByAi && (
                <Alert
                  variant="success"
                  className="text-[12px]"
                  data-testid="exec-modal-ai-early-stop-banner"
                >
                  <BotIcon className="h-4 w-4 shrink-0" />
                  <span>
                    {tFallback(
                      locale,
                      'workflow.execModal.aiStoppedEarly',
                      'AI 判断当前状态健康/无需继续，已提前安全结束后续步骤并输出巡检结论。',
                      'AI evaluated the upstream results and safely stopped remaining steps early.',
                    )}
                  </span>
                </Alert>
              )}

              {/* 1D. Failed Step Recovery Banner */}
              {failedStep && !isRunning && (
                <div
                  data-testid="exec-modal-failed-banner"
                  className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)]/35 p-3 text-[12px]"
                >
                  <div className="flex items-start gap-2 font-semibold text-[var(--rh-danger)]">
                    <AlertTriangleIcon className="mt-0.5 h-4 w-4 shrink-0" />
                    <span className="min-w-0 flex-1 break-words">
                      {failedStep.title} ·{' '}
                      {tFallback(
                        locale,
                        'workflow.execModal.failedBannerTitle',
                        '步骤执行失败（上游结果已保存，无需从头重跑）',
                        'Step failed (prior outputs preserved)',
                      )}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    {onAskAgentRescue && (
                      <Button
                        type="button"
                        size="xs"
                        variant="primary"
                        data-testid="exec-modal-rescue-agent-btn"
                        onClick={handleRescueAgent}
                      >
                        <BotIcon className="h-3.5 w-3.5" />
                        <span>
                          {tFallback(
                            locale,
                            'workflow.execModal.rescueAgentBtn',
                            '交给右侧 AI 助手现场诊断并修复',
                            'Ask AI Assistant to Diagnose & Fix',
                          )}
                        </span>
                      </Button>
                    )}
                    {!isSingleStepMode && runDetail && onRerunFromNode && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="exec-modal-rerun-from-node-btn"
                        onClick={() => void onRerunFromNode(runDetail.id, failedStep.nodeId)}
                      >
                        <RotateCcwIcon className="h-3.5 w-3.5" />
                        <span>
                          {tFallback(
                            locale,
                            'workflow.execModal.rerunFromStepBtn',
                            '从失败步骤原地重试',
                            'Retry from Failed Step',
                          )}
                        </span>
                      </Button>
                    )}
                  </div>
                </div>
              )}

              {/* 1D-Probe. Wave 26: Probe Hub Unready Blocked 3-Choice Banner */}
              {hubUnreadyStep?.probeOutcome && !isRunning && (
                <div
                  data-testid="exec-modal-probe-unready-banner"
                  className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/35 p-3 text-[12px]"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 font-semibold text-[var(--rh-text-primary)]">
                      <AlertTriangleIcon className="h-4 w-4 shrink-0 text-[var(--rh-warning)]" />
                      <span>{t('workflow.preflight.unreadyBannerTitle')}</span>
                    </div>
                    <Badge variant="danger" className="text-[10px]">
                      {t('workflow.preflight.blocked')}
                    </Badge>
                  </div>
                  <p className="m-0 leading-relaxed text-[11.5px] text-[var(--rh-text-secondary)]">
                    {t('workflow.preflight.unreadyBannerDesc')}
                  </p>
                  {hubUnreadyStep.probeOutcome.preFlightChecks.length > 0 && (
                    <div className="flex flex-col gap-1">
                      {hubUnreadyStep.probeOutcome.preFlightChecks.map((chk) => (
                        <div
                          key={`${chk.scope}-${chk.key}`}
                          className="flex items-start justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5 text-[11px]"
                        >
                          <div className="min-w-0 flex-1">
                            <span className="font-medium text-[var(--rh-text-primary)]">
                              {chk.title}
                            </span>
                            {chk.detail && (
                              <span className="ml-1.5 text-[var(--rh-text-secondary)]">
                                {chk.detail}
                              </span>
                            )}
                          </div>
                          <Badge
                            variant={
                              chk.status === 'ready'
                                ? 'success'
                                : chk.status === 'blocked'
                                  ? 'danger'
                                  : 'warning'
                            }
                            className="shrink-0 text-[10px]"
                          >
                            {chk.status === 'ready'
                              ? t('workflow.preflight.ready')
                              : chk.status === 'blocked'
                                ? t('workflow.preflight.blocked')
                                : t('workflow.preflight.warn')}
                          </Badge>
                        </div>
                      ))}
                    </div>
                  )}
                  {fallbackReadyNotice && (
                    <Alert
                      variant="success"
                      className="py-1.5 text-[11.5px]"
                      data-testid="exec-modal-fallback-ready-notice"
                    >
                      <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0" />
                      <span>{t('workflow.preflight.fallbackReadyNotice')}</span>
                    </Alert>
                  )}
                  <div className="flex flex-wrap items-center gap-2">
                    {onOpenProbeHubSettings && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="exec-modal-probe-goto-settings-btn"
                        onClick={() => {
                          onOpenChange(false);
                          onOpenProbeHubSettings();
                        }}
                      >
                        <SettingsIcon className="h-3.5 w-3.5" />
                        <span>{t('workflow.preflight.gotoHubSettingsBtn')}</span>
                      </Button>
                    )}
                    {execFallbackEligible && onInitFallbackProbeHub && (
                      <Button
                        type="button"
                        size="xs"
                        variant="primary"
                        disabled={Boolean(initFallbackHubBusy || localFallbackBusy)}
                        data-testid="exec-modal-probe-init-fallback-btn"
                        onClick={() => {
                          setFallbackError('');
                          setFallbackConfirmOpen(true);
                        }}
                      >
                        {initFallbackHubBusy || localFallbackBusy ? (
                          <Loader2Icon className="h-3.5 w-3.5 animate-spin motion-reduce:animate-none" />
                        ) : (
                          <ServerIcon className="h-3.5 w-3.5" />
                        )}
                        <span>{t('workflow.preflight.initFallbackHubBtn')}</span>
                      </Button>
                    )}
                    {onRunSkipProbeIfUnready && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        disabled={skipRerunning}
                        data-testid="exec-modal-probe-skip-rerun-btn"
                        onClick={() => void handleRunSkipProbe()}
                      >
                        {skipRerunning ? (
                          <Loader2Icon className="h-3.5 w-3.5 animate-spin motion-reduce:animate-none" />
                        ) : (
                          <SkipForwardIcon className="h-3.5 w-3.5" />
                        )}
                        <span>{t('workflow.preflight.skipAndTagBtn')}</span>
                      </Button>
                    )}
                  </div>
                </div>
              )}

              {/* 1E. Wave 26: Step 5 Probe Real Heartbeat & Explicit Skip Status Card */}
              {activeProbeStatusStep?.probeOutcome &&
                activeProbeStatusStep.probeOutcome.kind !== 'hub_unready' && (() => {
                  const po = activeProbeStatusStep.probeOutcome;
                  const isOnline = po.kind === 'online';
                  const isPending = po.kind === 'pending_report';
                  const isSkipped = po.kind === 'skipped_pending_probe';
                  const formattedReportedAt = po.reportedAt
                    ? formatRunTimestamp(po.reportedAt)
                    : '';
                  return (
                    <div
                      data-testid="exec-modal-probe-status-card"
                      data-probe-status={po.kind}
                      className={cn(
                        'flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border p-3 text-[12px]',
                        isOnline
                          ? 'border-[var(--rh-success-border)] bg-[var(--rh-success-soft)]/30'
                          : isPending
                            ? 'border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/30'
                            : 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]/25',
                      )}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex min-w-0 items-center gap-1.5 font-semibold text-[var(--rh-text-primary)]">
                          {isOnline ? (
                            <ActivityIcon className="h-4 w-4 shrink-0 text-[var(--rh-success)]" />
                          ) : isPending ? (
                            <AlertTriangleIcon className="h-4 w-4 shrink-0 text-[var(--rh-warning)]" />
                          ) : (
                            <SkipForwardIcon className="h-4 w-4 shrink-0 text-[var(--rh-primary)]" />
                          )}
                          <span className="truncate">{activeProbeStatusStep.title}</span>
                        </div>
                        <Badge
                          variant={isOnline ? 'success' : isPending ? 'warning' : 'primary'}
                          className="shrink-0 text-[10.5px]"
                          data-testid={
                            isOnline
                              ? 'exec-modal-probe-badge-online'
                              : isPending
                                ? 'exec-modal-probe-badge-pending'
                                : 'exec-modal-probe-badge-skipped'
                          }
                        >
                          {isOnline
                            ? t('workflow.probeStatus.onlineBadge')
                            : isPending
                              ? t('workflow.probeStatus.pendingBadge')
                              : t('workflow.probeStatus.skippedBadge')}
                        </Badge>
                      </div>

                      <p className="m-0 leading-relaxed text-[11.5px] text-[var(--rh-text-secondary)]">
                        {isOnline
                          ? t('workflow.probeStatus.onlineDesc')
                          : isPending
                            ? t('workflow.probeStatus.pendingDesc')
                            : t('workflow.probeStatus.skippedDesc')}
                      </p>

                      {isOnline &&
                        (po.cpuPct !== undefined ||
                          po.memPct !== undefined ||
                          po.reportLatencyMs !== undefined ||
                          formattedReportedAt) && (
                          <div
                            data-testid="exec-modal-probe-metrics"
                            className="grid grid-cols-2 gap-2 sm:grid-cols-4"
                          >
                            {po.cpuPct !== undefined && (
                              <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5">
                                <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                                  {t('workflow.probeStatus.cpuLabel')}
                                </div>
                                <div className="mono mt-0.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
                                  {po.cpuPct.toFixed(1)}%
                                </div>
                              </div>
                            )}
                            {po.memPct !== undefined && (
                              <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5">
                                <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                                  {t('workflow.probeStatus.memLabel')}
                                </div>
                                <div className="mono mt-0.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
                                  {po.memPct.toFixed(1)}%
                                </div>
                              </div>
                            )}
                            {po.reportLatencyMs !== undefined && (
                              <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5">
                                <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                                  {t('workflow.probeStatus.latencyLabel')}
                                </div>
                                <div className="mono mt-0.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
                                  {Math.round(po.reportLatencyMs)}ms
                                </div>
                              </div>
                            )}
                            {formattedReportedAt && isPureAscii(formattedReportedAt) && (
                              <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5">
                                <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                                  {isZh ? '首条心跳' : 'First Heartbeat'}
                                </div>
                                <div className="mono mt-0.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
                                  {formattedReportedAt}
                                </div>
                              </div>
                            )}
                          </div>
                        )}

                      {isPending && po.troubleshootHints.length > 0 && (
                        <div
                          data-testid="exec-modal-probe-troubleshoot-list"
                          className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2"
                        >
                          <div className="mb-1 text-[11px] font-semibold text-[var(--rh-text-primary)]">
                            {t('workflow.probeStatus.troubleshootTitle')}
                          </div>
                          <ul className="m-0 flex list-disc flex-col gap-1 pl-4 text-[11px] leading-relaxed text-[var(--rh-text-secondary)]">
                            {po.troubleshootHints.map((hint, idx) => (
                              <li key={idx}>{hint}</li>
                            ))}
                          </ul>
                        </div>
                      )}

                      {isSkipped && po.autoTag && (
                        <div className="flex items-center gap-1.5 text-[11px] text-[var(--rh-text-secondary)]">
                          <span>{isZh ? '已写入自动标签：' : 'Auto-tag applied:'}</span>
                          <Badge variant="primary" className="text-[10px]">
                            {po.autoTag}
                          </Badge>
                        </div>
                      )}
                    </div>
                  );
                })()}

              {/* 2. Multi-Host Isolated Status Matrix */}
              {!isSingleStepMode && hostEntries.length > 1 && (
                <div
                  data-testid="exec-modal-host-matrix"
                  className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3 text-[12px]"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 font-medium text-[var(--rh-text-primary)]">
                      <ServerIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                      <span>
                        {tFallback(
                          locale,
                          'workflow.execModal.hostMatrixTitle',
                          '多机隔离进度',
                          'Multi-Host Isolation',
                        )}
                      </span>
                      <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                        ({passedHostCount}/{hostEntries.length} OK{failedHostIds.length > 0 ? `, ${failedHostIds.length} ERR` : ''})
                      </span>
                    </div>
                    {failedHostIds.length > 0 && !isRunning && runDetail && (
                      <Button
                        type="button"
                        size="xs"
                        variant="primary"
                        disabled={retryingFailedHosts || localRetryingHosts}
                        data-testid="exec-modal-retry-failed-hosts-btn"
                        onClick={() => void handleRetryFailedHostsClick()}
                      >
                        {retryingFailedHosts || localRetryingHosts ? (
                          <Loader2Icon className="h-3 w-3 animate-spin motion-reduce:animate-none" />
                        ) : (
                          <RotateCcwIcon className="h-3 w-3" />
                        )}
                        <span>
                          {tFallback(
                            locale,
                            'workflow.execModal.retryFailedHostsBtn',
                            `仅重跑失败的 ${failedHostIds.length} 台`,
                            `Retry Failed ${failedHostIds.length} Host(s)`,
                            { count: failedHostIds.length },
                          )}
                        </span>
                      </Button>
                    )}
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {hostEntries.map((h) => {
                      const st = h.status.toLowerCase();
                      const isPass = st === 'passed' || st === 'pass' || st === 'completed' || st === 'success';
                      const isFail = st === 'failed' || st === 'fail' || st === 'error';
                      const dur = formatDurationShort(h.durationMs);
                      return (
                        <div
                          key={h.hostId}
                          title={h.error || h.summary || h.hostName}
                          data-testid={`exec-modal-host-chip-${h.hostId}`}
                          className={cn(
                            'inline-flex items-center gap-1.5 rounded-[var(--rh-radius-sm)] border bg-[var(--rh-bg-surface)] px-2 py-1 text-[11px]',
                            isPass
                              ? 'border-[var(--rh-success-border)] text-[var(--rh-success)]'
                              : isFail
                                ? 'border-[var(--rh-danger-border)] font-medium text-[var(--rh-danger)]'
                                : 'border-[var(--rh-border-subtle)] text-[var(--rh-text-secondary)]',
                          )}
                        >
                          <span className="truncate max-w-[140px]">{h.hostName}</span>
                          {dur && <span className="mono text-[10px] opacity-80">{dur}</span>}
                          <span className="mono text-[10px] font-semibold">
                            {isPass ? 'OK' : isFail ? 'ERR' : st === 'running' ? '...' : '-'}
                          </span>
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}

              {/* 3. Step Progress List */}
              <div
                data-testid="exec-modal-step-list"
                className="divide-y divide-[var(--rh-border-subtle)] overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]"
              >
                {stepItems.map((st, idx) => {
                  const sLow = st.status.toLowerCase();
                  const isPass = sLow === 'passed' || sLow === 'pass' || sLow === 'completed' || sLow === 'success';
                  const isFail = sLow === 'failed' || sLow === 'fail' || sLow === 'error';
                  const isRun = sLow === 'running';
                  const isSkip = sLow === 'skipped';
                  const isSelected = focusedStep?.nodeId === st.nodeId;
                  const dur = formatDurationShort(st.durationMs);
                  return (
                    <button
                      key={st.nodeId}
                      type="button"
                      data-testid={`exec-modal-step-${st.nodeId}`}
                      onClick={() => setFocusedStepId(st.nodeId)}
                      className={cn(
                        'flex w-full cursor-pointer items-center justify-between gap-3 px-3 py-2.5 text-left text-[12px] transition-colors hover:bg-[var(--rh-bg-subtle)]',
                        isSelected && 'bg-[var(--rh-bg-subtle)]/80',
                      )}
                    >
                      <div className="flex min-w-0 flex-1 items-center gap-2.5">
                        <span className="inline-flex h-5 w-5 shrink-0 items-center justify-center">
                          {isPass ? (
                            <CheckCircle2Icon className="h-4 w-4 text-[var(--rh-success)]" />
                          ) : isFail ? (
                            <XCircleIcon className="h-4 w-4 text-[var(--rh-danger)]" />
                          ) : isRun ? (
                            <Loader2Icon className="h-4 w-4 animate-spin text-[var(--rh-primary)] motion-reduce:animate-none" />
                          ) : isSkip ? (
                            <span className="mono text-[11px] text-[var(--rh-text-muted)]">-</span>
                          ) : (
                            <span className="mono text-[11px] text-[var(--rh-text-muted)]">{idx + 1}</span>
                          )}
                        </span>
                        <div className="min-w-0 flex-1">
                          <div className="truncate font-medium text-[var(--rh-text-primary)]">{st.title}</div>
                          <div
                            className={cn(
                              'truncate text-[11px]',
                              isFail ? 'text-[var(--rh-danger)]' : 'text-[var(--rh-text-muted)]',
                            )}
                          >
                            {st.summary}
                          </div>
                        </div>
                      </div>
                      <div className="flex shrink-0 items-center gap-2">
                        {st.probeOutcome && (
                          <Badge
                            variant={
                              st.probeOutcome.kind === 'online'
                                ? 'success'
                                : st.probeOutcome.kind === 'pending_report'
                                  ? 'warning'
                                  : st.probeOutcome.kind === 'hub_unready'
                                    ? 'danger'
                                    : 'primary'
                            }
                            className="text-[10px]"
                            data-testid={`exec-modal-step-probe-badge-${st.nodeId}`}
                          >
                            {st.probeOutcome.kind === 'online'
                              ? t('workflow.probeStatus.onlineBadge')
                              : st.probeOutcome.kind === 'pending_report'
                                ? t('workflow.probeStatus.pendingBadge')
                                : st.probeOutcome.kind === 'hub_unready'
                                  ? t('workflow.preflight.blocked')
                                  : t('workflow.probeStatus.skippedBadge')}
                          </Badge>
                        )}
                        {dur && <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">{dur}</span>}
                        <span className="text-[11px] text-[var(--rh-text-muted)]">›</span>
                      </div>
                    </button>
                  );
                })}
              </div>

              {/* 4. Focused Step Detail Panel (Structured Output + Inline Artifacts | Scrubbed Logs) */}
              {focusedStep && (
                <div
                  data-testid="exec-modal-step-detail"
                  className="overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/35"
                >
                  <div className="flex items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-1.5">
                    <div className="flex items-center gap-1">
                      <button
                        type="button"
                        data-testid="exec-modal-tab-structured"
                        onClick={() => setActiveTab('structured')}
                        className={cn(
                          'cursor-pointer rounded-[var(--rh-radius-sm)] px-2.5 py-1 text-[11.5px] font-medium transition-colors',
                          activeTab === 'structured'
                            ? 'border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)]'
                            : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]',
                        )}
                      >
                        {tFallback(locale, 'workflow.execModal.tabStructured', '结构化结果', 'Structured Output')}
                      </button>
                      <button
                        type="button"
                        data-testid="exec-modal-tab-logs"
                        onClick={() => setActiveTab('logs')}
                        className={cn(
                          'cursor-pointer rounded-[var(--rh-radius-sm)] px-2.5 py-1 text-[11.5px] font-medium transition-colors',
                          activeTab === 'logs'
                            ? 'border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)]'
                            : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]',
                        )}
                      >
                        {tFallback(locale, 'workflow.execModal.tabLogs', '实时日志（已脱敏）', 'Live Logs (Scrubbed)')}
                      </button>
                    </div>
                    {activeTab === 'logs' && focusedLogsText && (
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        onClick={() => {
                          void copyTextSafe(focusedLogsText);
                          setCopiedLogs(true);
                          window.setTimeout(() => setCopiedLogs(false), 1500);
                        }}
                      >
                        {copiedLogs ? (
                          <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
                        ) : (
                          <CopyIcon className="h-3 w-3" />
                        )}
                        <span>{copiedLogs ? t('core.agent.action.copied') : t('core.agent.action.copy')}</span>
                      </Button>
                    )}
                  </div>

                  <div className="p-3 text-[12px]">
                    {activeTab === 'structured' ? (
                      <div className="flex flex-col gap-3">
                        {structuredKvRows.length > 0 ? (
                          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                            {structuredKvRows.map((row) => {
                              const asciiVal = isPureAscii(row.val);
                              return (
                                <div
                                  key={row.key}
                                  className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5"
                                >
                                  <div className="mono truncate text-[10.5px] text-[var(--rh-text-muted)]">
                                    {stripCjkInMono(row.key)}
                                  </div>
                                  <div
                                    className={cn(
                                      'mt-0.5 break-words text-[11.5px] font-medium text-[var(--rh-text-primary)]',
                                      asciiVal && 'mono',
                                    )}
                                  >
                                    {row.val}
                                  </div>
                                </div>
                              );
                            })}
                          </div>
                        ) : (
                          <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                            {focusedStep.summary || (isZh ? '暂无结构化输出' : 'No structured outputs yet')}
                          </div>
                        )}

                        {visibleArtifacts.length > 0 && (
                          <div className="flex flex-col gap-2" data-testid="exec-modal-artifacts">
                            {visibleArtifacts.map((art) => (
                              <ArtifactRenderer key={art.id} artifact={art} locale={locale} />
                            ))}
                          </div>
                        )}
                      </div>
                    ) : focusedLogsText ? (
                      isPureAscii(focusedLogsText) ? (
                        <CodeBlock
                          code={focusedLogsText}
                          className="max-h-[220px] overflow-auto text-[11px]"
                          data-testid="exec-modal-logs-content"
                        />
                      ) : (
                        <div
                          data-testid="exec-modal-logs-content"
                          className="max-h-[220px] overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] px-3 py-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words text-[var(--rh-term-fg)]"
                          style={{ fontFamily: 'var(--rh-font-sans)' }}
                        >
                          {focusedLogsText}
                        </div>
                      )
                    ) : (
                      <div className="py-3 text-center text-[11.5px] text-[var(--rh-text-muted)]">
                        {isZh ? '暂无日志输出' : 'No log output yet'}
                      </div>
                    )}
                  </div>
                </div>
              )}
            </>
          )}
        </div>

        {/* Footer */}
        <DialogFooter className="justify-between">
          <div className="flex min-w-0 items-center gap-1.5 text-[11px] text-[var(--rh-text-muted)]">
            <TerminalIcon className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">
              {runDetail?.zeroTokens !== false
                ? isZh
                  ? 'Go 本地引擎直跑 · 0 AI Token 费用'
                  : 'Local Go Engine · 0 AI Tokens'
                : isZh
                  ? 'Go 本地引擎直跑 · 含按需 AI 步骤'
                  : 'Local Go Engine · With On-Demand AI Step'}
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {isRunning && runDetail && onCancelRun && (
              <Button
                type="button"
                size="sm"
                variant="danger"
                data-testid="exec-modal-cancel-btn"
                onClick={() => void onCancelRun(runDetail.id)}
              >
                <SquareIcon className="h-3 w-3" />
                <span>{tFallback(locale, 'workflow.execModal.cancelBtn', '终止运行', 'Cancel')}</span>
              </Button>
            )}
            {!isRunning && isSingleStepMode && testStepNode && onRerunTestStep && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                data-testid="exec-modal-rerun-btn"
                onClick={() => void onRerunTestStep(testStepNode)}
              >
                <PlayIcon className="h-3.5 w-3.5" />
                <span>{tFallback(locale, 'workflow.execModal.rerunBtn', '再次试跑', 'Test Again')}</span>
              </Button>
            )}
            {!isRunning && !isSingleStepMode && onRerunAll && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                data-testid="exec-modal-rerun-btn"
                onClick={() => void onRerunAll()}
              >
                <PlayIcon className="h-3.5 w-3.5" />
                <span>{tFallback(locale, 'workflow.execModal.rerunBtn', '重新运行', 'Run Again')}</span>
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              variant="primary"
              data-testid="exec-modal-close-btn"
              onClick={() => onOpenChange(false)}
            >
              {tFallback(locale, 'workflow.execModal.closeBtn', '关闭', 'Close')}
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
        host: execFallbackHostName,
      })}
      confirmLabel={t('workflow.preflight.initFallbackConfirmBtn')}
      cancelLabel={t('core.confirm.cancel')}
      confirmVariant="primary"
      busy={Boolean(initFallbackHubBusy || localFallbackBusy)}
      error={fallbackError || null}
      testId="exec-modal-fallback-hub-confirm"
      onConfirm={handleConfirmExecFallbackHub}
    />
    </>
  );
}
