import {
  ArrowDownIcon,
  ArrowUpIcon,
  BotIcon,
  CheckCircle2Icon,
  CheckIcon,
  CopyIcon,
  DownloadIcon,
  FileCode2Icon,
  FileTextIcon,
  Link2Icon,
  Loader2,
  QrCodeIcon,
  RotateCcwIcon,
  ShieldCheckIcon,
  TableIcon,
  TerminalIcon,
  XCircleIcon,
} from 'lucide-react';
import QRCode from 'qrcode';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  CodeBlock,
  Input,
  ScrollArea,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
  Textarea,
} from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import type {
  ResolveApprovalRequest,
  RunDetail,
  StepLogStreamChunk,
  WorkflowAgentHandoffPayload,
  WorkflowApprovalRequest,
  WorkflowArtifact,
  WorkflowInputField,
} from '@/lib/workflow-types';
import {
  isZhLocale,
  localizeRunStatus,
  localizeWorkflowText,
  runStatusBadgeVariant,
} from './workflowLocalization';

async function copyTextSafe(text: string): Promise<void> {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {
      // fall through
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

/** Pure-JS offline SVG QR renderer with white quiet zone (0 external CDN, works in Light/Dark & jsdom). */
function OfflineQrCard({
  artifact,
  locale,
}: {
  artifact: WorkflowArtifact;
  locale: string;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [svgDataUri, setSvgDataUri] = useState<string>('');
  const [qrErr, setQrErr] = useState('');
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    let cancelled = false;
    if (!artifact.value) {
      setSvgDataUri('');
      return;
    }
    void QRCode.toString(artifact.value, {
      type: 'svg',
      margin: 2,
      width: 176,
      errorCorrectionLevel: 'M',
      color: { dark: '#111827', light: '#ffffff' },
    })
      .then((svg) => {
        if (!cancelled) {
          setSvgDataUri(`data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`);
          setQrErr('');
        }
      })
      .catch((e) => {
        if (!cancelled) {
          setQrErr(e instanceof Error ? e.message : String(e));
        }
      });
    return () => {
      cancelled = true;
    };
  }, [artifact.value]);

  const handleCopy = () => {
    void copyTextSafe(artifact.value);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  return (
    <Card className="p-3" data-testid={`artifact-qr-${artifact.id}`}>
      <div className="mb-2 flex items-start justify-between gap-2">
        <div className="min-w-0">
          <div className="flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
            <QrCodeIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
            <span className="truncate">{artifact.title}</span>
          </div>
          {artifact.subtitle && (
            <div className="mt-0.5 text-[11px] text-[var(--rh-text-muted)]">{artifact.subtitle}</div>
          )}
        </div>
        <Button
          type="button"
          size="xs"
          variant="outline"
          data-testid={`artifact-copy-${artifact.id}`}
          onClick={handleCopy}
        >
          {copied ? <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" /> : <CopyIcon className="h-3 w-3" />}
          {copied ? t('core.agent.action.copied') : t('workflow.artifact.copyPayload')}
        </Button>
      </div>
      <div className="flex flex-col items-center gap-2">
        {qrErr ? (
          <Alert variant="danger" className="w-full text-[11px]">
            {qrErr}
          </Alert>
        ) : svgDataUri ? (
          <div
            className="inline-flex rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-white p-2 shadow-xs"
            data-testid={`artifact-qr-frame-${artifact.id}`}
          >
            <img
              src={svgDataUri}
              alt={artifact.title}
              width={176}
              height={176}
              className="block h-[176px] w-[176px]"
              data-testid={`artifact-qr-img-${artifact.id}`}
            />
          </div>
        ) : (
          <div className="flex h-[176px] w-[176px] items-center justify-center rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[11px] text-[var(--rh-text-muted)]">
            <Loader2 className="h-4 w-4 animate-spin" />
          </div>
        )}
        <div
          className={`${hasCjk(artifact.value) ? '' : 'mono '}w-full truncate rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)] px-2 py-1 text-center text-[10.5px] text-[var(--rh-text-secondary)]`}
        >
          {hasCjk(artifact.value) ? artifact.value : stripCjkInMono(artifact.value)}
        </div>
      </div>
    </Card>
  );
}

function UrlCopyCard({
  artifact,
  locale,
}: {
  artifact: WorkflowArtifact;
  locale: string;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [copied, setCopied] = useState(false);

  const handleCopy = () => {
    void copyTextSafe(artifact.value);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  return (
    <Card className="p-3" data-testid={`artifact-url-${artifact.id}`}>
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0">
          <div className="flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
            <Link2Icon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
            <span className="truncate">{artifact.title}</span>
          </div>
          {artifact.subtitle && (
            <div className="mt-0.5 text-[11px] text-[var(--rh-text-muted)]">{artifact.subtitle}</div>
          )}
        </div>
        <Button
          type="button"
          size="xs"
          variant="primary"
          data-testid={`artifact-copy-${artifact.id}`}
          onClick={handleCopy}
        >
          {copied ? <CheckIcon className="h-3 w-3" /> : <CopyIcon className="h-3 w-3" />}
          {copied ? t('core.agent.action.copied') : t('workflow.artifact.copyUrl')}
        </Button>
      </div>
      <div
        className={`${hasCjk(artifact.value) ? '' : 'mono '}mt-2 break-all rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11px] text-[var(--rh-text-primary)]`}
      >
        {hasCjk(artifact.value) ? artifact.value : stripCjkInMono(artifact.value)}
      </div>
    </Card>
  );
}

function MetricsTableCard({
  artifact,
  locale,
}: {
  artifact: WorkflowArtifact;
  locale: string;
}): React.ReactElement {
  const rows = Array.isArray(artifact.rows) ? artifact.rows : [];
  const columns = useMemo(() => {
    if (Array.isArray(artifact.columns) && artifact.columns.length > 0) {
      return artifact.columns;
    }
    const keys = new Set<string>();
    for (const r of rows) {
      for (const k of Object.keys(r)) keys.add(k);
    }
    return Array.from(keys);
  }, [artifact.columns, rows]);

  const [sortCol, setSortCol] = useState<string>('');
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('asc');

  const sortedRows = useMemo(() => {
    if (!sortCol) return rows;
    return [...rows].sort((a, b) => {
      const av = a[sortCol];
      const bv = b[sortCol];
      const an = typeof av === 'number' ? av : Number(String(av ?? '').replace(/[^0-9.-]/g, ''));
      const bn = typeof bv === 'number' ? bv : Number(String(bv ?? '').replace(/[^0-9.-]/g, ''));
      let cmp = 0;
      if (Number.isFinite(an) && Number.isFinite(bn) && String(av ?? '').trim() !== '' && String(bv ?? '').trim() !== '') {
        cmp = an - bn;
      } else {
        cmp = String(av ?? '').localeCompare(String(bv ?? ''));
      }
      return sortDir === 'asc' ? cmp : -cmp;
    });
  }, [rows, sortCol, sortDir]);

  const toggleSort = (col: string) => {
    if (sortCol === col) {
      setSortDir((d) => (d === 'asc' ? 'desc' : 'asc'));
    } else {
      setSortCol(col);
      setSortDir('asc');
    }
  };

  return (
    <Card className="p-3" data-testid={`artifact-table-${artifact.id}`}>
      <div className="mb-2 flex items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
          <TableIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
          <span>{localizeWorkflowText(artifact.title, locale)}</span>
        </div>
        <Badge variant="neutral" className="mono">
          {rows.length} rows
        </Badge>
      </div>
      {artifact.subtitle && (
        <div className="mb-2 text-[11px] text-[var(--rh-text-muted)]">
          {localizeWorkflowText(artifact.subtitle, locale)}
        </div>
      )}
      <div className="max-w-full overflow-x-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]">
        <table className="w-full border-collapse text-left text-[11.5px]">
          <thead className="bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)]">
            <tr>
              {columns.map((col) => (
                <th key={col} className="border-b border-[var(--rh-border-subtle)] px-2.5 py-1.5 font-semibold">
                  <button
                    type="button"
                    data-testid={`artifact-sort-${artifact.id}-${col}`}
                    onClick={() => toggleSort(col)}
                    className="inline-flex cursor-pointer items-center gap-1 hover:text-[var(--rh-text-primary)]"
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
            {sortedRows.map((r, rIdx) => (
              <tr
                key={rIdx}
                className="border-b border-[var(--rh-border-subtle)]/70 last:border-b-0 hover:bg-[var(--rh-bg-subtle)]/40"
              >
                {columns.map((col) => {
                  const raw = r[col];
                  const txt = raw === undefined || raw === null ? '-' : String(raw);
                  const useMono = !hasCjk(txt);
                  return (
                    <td
                      key={col}
                      className={`px-2.5 py-1.5 text-[var(--rh-text-primary)] ${useMono ? 'mono' : ''}`}
                    >
                      {useMono ? stripCjkInMono(txt) : txt}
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

function TextFileCard({
  artifact,
  locale,
}: {
  artifact: WorkflowArtifact;
  locale: string;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [copied, setCopied] = useState(false);

  const handleCopy = () => {
    void copyTextSafe(artifact.value);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  return (
    <Card className="p-3" data-testid={`artifact-file-${artifact.id}`}>
      <div className="mb-2 flex items-center justify-between gap-2">
        <div className="min-w-0">
          <div className="flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
            <FileTextIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
            <span className="truncate">{artifact.title}</span>
          </div>
          {artifact.filename && (
            <div className="mono text-[10.5px] text-[var(--rh-text-muted)]">
              {stripCjkInMono(artifact.filename)}
            </div>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid={`artifact-copy-${artifact.id}`}
            onClick={handleCopy}
          >
            {copied ? <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" /> : <CopyIcon className="h-3 w-3" />}
            {copied ? t('core.agent.action.copied') : t('core.agent.action.copy')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid={`artifact-download-${artifact.id}`}
            onClick={() => downloadTextFile(artifact.filename || `${artifact.id}.txt`, artifact.value)}
          >
            <DownloadIcon className="h-3 w-3" />
            {t('workflow.artifact.download')}
          </Button>
        </div>
      </div>
      {hasCjk(artifact.value) ? (
        <div
          className="max-h-[180px] overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2.5 text-[11.5px] leading-relaxed whitespace-pre-wrap break-words text-[var(--rh-text-primary)]"
          style={{ fontFamily: 'var(--rh-font-sans)' }}
        >
          {artifact.value}
        </div>
      ) : (
        <CodeBlock code={stripCjkInMono(artifact.value)} className="max-h-[180px]" />
      )}
    </Card>
  );
}

function ResumableApprovalCard({
  approval,
  resumable,
  locale,
  hosts,
  busy,
  onResolve,
}: {
  approval: WorkflowApprovalRequest;
  resumable: boolean;
  locale: string;
  hosts: HostRecord[];
  busy: boolean;
  onResolve: (req: ResolveApprovalRequest) => Promise<void> | void;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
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
    const next: Record<string, unknown> = { ...(approval.currentValues ?? {}) };
    for (const f of approval.tweakFields ?? []) {
      if (next[f.key] === undefined && f.defaultValue !== undefined) {
        next[f.key] = f.defaultValue;
      }
    }
    setTweaks(next);
    setErr('');
  }, [approval.approvalId, approval.currentValues, approval.tweakFields]);

  const submit = async (approve: boolean) => {
    setErr('');
    try {
      await onResolve({
        runId: approval.runId,
        approvalId: approval.approvalId,
        approve,
        tweakParams: tweakFields.length > 0 ? tweaks : undefined,
      });
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <Card
      className="border-[var(--rh-agent-border)] bg-[var(--rh-agent-soft)]/50 p-3"
      data-testid={`workflow-approval-card-${approval.approvalId}`}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
          <ShieldCheckIcon className="h-4 w-4 text-[var(--rh-agent)]" />
          <span>{approval.nodeLabel || t('workflow.approval.title')}</span>
        </div>
        {resumable && (
          <Badge variant="agent" data-testid="workflow-approval-resumable-badge">
            {t('workflow.approval.resumableBadge')}
          </Badge>
        )}
      </div>

      <p className="mt-1.5 mb-2 text-[12px] leading-relaxed text-[var(--rh-text-secondary)]">
        {localizeWorkflowText(approval.summary, locale)}
      </p>

      {(approval.scriptPath || approval.scriptSha256 || approval.interpreter) && (
        <div
          className="mb-2 flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2 text-[11px]"
          data-testid="workflow-approval-script-meta"
        >
          <div className="flex flex-wrap items-center justify-between gap-1.5">
            <span className="flex items-center gap-1 font-semibold text-[var(--rh-text-primary)]">
              <FileCode2Icon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span>
                {isZhLocale(locale) ? '脚本来源与完整性校验' : 'Script Source & Integrity'}
              </span>
            </span>
            {approval.interpreter && (
              <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                {stripCjkInMono(approval.interpreter)}
              </Badge>
            )}
          </div>
          {approval.scriptPath && (
            <div className="flex items-start gap-1.5 text-[var(--rh-text-secondary)]">
              <span className="shrink-0 text-[var(--rh-text-muted)]">
                {isZhLocale(locale) ? '路径:' : 'Path:'}
              </span>
              <span
                className={`${hasCjk(approval.scriptPath) ? '' : 'mono '}break-all text-[var(--rh-text-primary)]`}
                data-testid="workflow-approval-script-path"
              >
                {hasCjk(approval.scriptPath)
                  ? approval.scriptPath
                  : stripCjkInMono(approval.scriptPath)}
              </span>
            </div>
          )}
          {approval.scriptSha256 && (
            <div className="flex items-start gap-1.5 text-[var(--rh-text-secondary)]">
              <span className="shrink-0 text-[var(--rh-text-muted)]">SHA-256:</span>
              <span
                className="mono break-all text-[10.5px] text-[var(--rh-brand-text)]"
                data-testid="workflow-approval-sha256"
              >
                {stripCjkInMono(approval.scriptSha256)}
              </span>
            </div>
          )}
          {Array.isArray(approval.envKeys) && approval.envKeys.length > 0 && (
            <div className="flex flex-wrap items-center gap-1 pt-0.5">
              <span className="text-[10.5px] text-[var(--rh-text-muted)]">ENV:</span>
              {approval.envKeys.map((ek) => (
                <Badge key={ek} variant="neutral" className="mono px-1 py-0 text-[9.5px]">
                  {stripCjkInMono(ek)}
                </Badge>
              ))}
            </div>
          )}
        </div>
      )}

      {approval.command &&
        (hasCjk(approval.command) ? (
          <div
            className="mb-2 max-h-[120px] overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2 text-[11px] whitespace-pre-wrap break-all text-[var(--rh-text-primary)]"
            style={{ fontFamily: 'var(--rh-font-sans)' }}
            data-testid="workflow-approval-command"
          >
            {approval.command}
          </div>
        ) : (
          <CodeBlock
            code={stripCjkInMono(approval.command)}
            className="mb-2 max-h-[120px]"
            data-testid="workflow-approval-command"
          />
        ))}

      {approval.canaryResult && (
        <div className="mb-2">
          <div className="mb-1 text-[11px] font-medium text-[var(--rh-text-secondary)]">
            {t('workflow.approval.canaryPreview')}
          </div>
          <CodeBlock
            code={stripCjkInMono(JSON.stringify(approval.canaryResult, null, 2))}
            className="max-h-[120px]"
          />
        </div>
      )}

      {tweakFields.length > 0 && (
        <div className="mb-2.5 flex flex-col gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5">
          <div className="text-[11px] font-semibold text-[var(--rh-text-primary)]">
            {t('workflow.approval.tweakParamsTitle')}
          </div>
          {tweakFields.map((f) => {
            const val = tweaks[f.key];
            const tid = `approval-tweak-${f.key}`;
            const fLabel = localizeWorkflowText(f.label || f.key, locale);
            return (
              <label key={f.key} className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                <span>{fLabel}</span>
                {f.type === 'boolean' ? (
                  <Switch
                    checked={Boolean(val)}
                    aria-label={fLabel}
                    data-testid={tid}
                    onCheckedChange={(checked) => setTweaks((p) => ({ ...p, [f.key]: checked }))}
                  />
                ) : f.type === 'number' ? (
                  <Input
                    type="number"
                    aria-label={fLabel}
                    data-testid={tid}
                    className="mono h-7 text-[11.5px]"
                    value={val === undefined || val === null ? '' : String(val)}
                    onChange={(e) =>
                      setTweaks((p) => ({
                        ...p,
                        [f.key]: e.target.value === '' ? '' : Number(e.target.value),
                      }))
                    }
                  />
                ) : f.type === 'select' && Array.isArray(f.options) && f.options.length > 0 ? (
                  <Select
                    value={typeof val === 'string' ? val : f.options[0]?.value ?? ''}
                    onValueChange={(v) => v && setTweaks((p) => ({ ...p, [f.key]: v }))}
                  >
                    <SelectTrigger aria-label={fLabel} data-testid={tid}>
                      <SelectValue>
                        {f.options.find((o) => o.value === val)?.label || String(val || '-')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      {f.options.map((o) => (
                        <SelectItem key={o.value} value={o.value}>
                          {o.label}
                        </SelectItem>
                      ))}
                    </SelectPopup>
                  </Select>
                ) : f.type === 'host' ? (
                  <Select
                    value={typeof val === 'string' ? val : ''}
                    onValueChange={(v) => v && setTweaks((p) => ({ ...p, [f.key]: v }))}
                  >
                    <SelectTrigger aria-label={fLabel} data-testid={tid}>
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
                    aria-label={fLabel}
                    data-testid={tid}
                    rows={2}
                    value={val === undefined || val === null ? '' : String(val)}
                    onChange={(e) => setTweaks((p) => ({ ...p, [f.key]: e.target.value }))}
                  />
                ) : (
                  <Input
                    aria-label={fLabel}
                    data-testid={tid}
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
        <Alert variant="danger" className="mb-2 text-[11px]">
          {err}
        </Alert>
      )}

      <div className="flex flex-wrap items-center justify-end gap-1.5">
        <Button
          type="button"
          size="xs"
          variant="outline"
          disabled={busy}
          data-testid="workflow-approval-reject-btn"
          onClick={() => void submit(false)}
        >
          <XCircleIcon className="h-3.5 w-3.5" />
          {t('workflow.approval.rejectBtn')}
        </Button>
        <Button
          type="button"
          size="xs"
          variant="primary"
          disabled={busy}
          data-testid="workflow-approval-approve-btn"
          onClick={() => void submit(true)}
        >
          {busy ? (
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <CheckCircle2Icon className="h-3.5 w-3.5" />
          )}
          {t('workflow.approval.approveBtn')}
        </Button>
      </div>
    </Card>
  );
}

function LiveStepLogCard({
  chunks,
  isRunning,
  locale,
}: {
  chunks: StepLogStreamChunk[];
  isRunning: boolean;
  locale: string;
}): React.ReactElement {
  const isZh = isZhLocale(locale);
  const t = (k: string) => translate(locale, k);
  const [copied, setCopied] = useState(false);
  const viewportRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const el = viewportRef.current;
    if (!el) return;
    el.scrollTop = el.scrollHeight;
  }, [chunks.length]);

  const fullText = useMemo(
    () => chunks.map((c) => `[${c.nodeId}] ${c.chunk}`).join('\n'),
    [chunks],
  );

  const handleCopy = () => {
    void copyTextSafe(fullText);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  const titleText = (() => {
    const k = 'workflow.liveLog.title';
    const val = t(k);
    return val !== k ? val : isZh ? '实时步骤输出流' : 'Live Step Output';
  })();

  const waitingText = (() => {
    const k = 'workflow.liveLog.waiting';
    const val = t(k);
    return val !== k ? val : isZh ? '等待步骤实时输出...' : 'Waiting for live step output...';
  })();

  return (
    <Card className="overflow-hidden p-0" data-testid="workflow-live-step-log">
      <div className="flex items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2">
        <div className="flex min-w-0 items-center gap-1.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
          <TerminalIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
          <span className="truncate">{titleText}</span>
          {isRunning && (
            <span
              className="inline-flex h-2 w-2 animate-pulse rounded-full bg-[var(--rh-success)]"
              aria-hidden="true"
            />
          )}
          <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
            {chunks.length}
          </Badge>
        </div>
        {chunks.length > 0 && (
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="workflow-live-log-copy-btn"
            onClick={handleCopy}
          >
            {copied ? (
              <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
            ) : (
              <CopyIcon className="h-3 w-3" />
            )}
            {copied ? t('core.agent.action.copied') : t('core.agent.action.copy')}
          </Button>
        )}
      </div>
      <div
        ref={viewportRef}
        className="max-h-[210px] overflow-y-auto bg-[var(--rh-bg-terminal)] px-3 py-2 text-[11px] leading-[1.45] text-[var(--rh-term-fg)]"
      >
        {chunks.length === 0 ? (
          <div className="py-2 text-[var(--rh-term-muted)]">{waitingText}</div>
        ) : (
          <div className="flex flex-col gap-0.5">
            {chunks.map((c, idx) => {
              const streamColor =
                c.stream === 'stderr'
                  ? 'text-[var(--rh-term-red)]'
                  : c.stream === 'system'
                    ? 'text-[var(--rh-term-cyan)]'
                    : 'text-[var(--rh-term-fg)]';
              const chunkHasCjk = hasCjk(c.chunk);
              return (
                <div
                  key={`${c.ts}-${idx}`}
                  data-testid="workflow-live-log-line"
                  className={`break-words whitespace-pre-wrap ${streamColor}`}
                >
                  <span className="mono mr-1.5 text-[10px] text-[var(--rh-term-muted)]">
                    [{stripCjkInMono(c.nodeId || 'step')}]
                  </span>
                  <span
                    className={chunkHasCjk ? '' : 'mono'}
                    style={chunkHasCjk ? { fontFamily: 'var(--rh-font-sans)' } : undefined}
                  >
                    {chunkHasCjk ? c.chunk : stripCjkInMono(c.chunk)}
                  </span>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </Card>
  );
}

export interface WorkflowArtifactsPanelProps {
  locale: string;
  run: RunDetail | null;
  liveLogChunks?: StepLogStreamChunk[];
  batchRuns?: RunDetail[];
  hosts?: HostRecord[];
  resolvingApproval?: boolean;
  rerunningNodeId?: string | null;
  onSelectRun?: (run: RunDetail) => void;
  onSelectNode?: (nodeId: string) => void;
  onResolveApproval?: (req: ResolveApprovalRequest) => Promise<void> | void;
  onRerunFromNode?: (run: RunDetail, nodeId: string) => void;
  onOpenAgentRescue?: (payload: WorkflowAgentHandoffPayload) => void;
}

export function WorkflowArtifactsPanel({
  locale,
  run,
  liveLogChunks = [],
  batchRuns = [],
  hosts = [],
  resolvingApproval = false,
  rerunningNodeId = null,
  onSelectRun,
  onSelectNode,
  onResolveApproval,
  onRerunFromNode,
  onOpenAgentRescue,
}: WorkflowArtifactsPanelProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [expandedStepId, setExpandedStepId] = useState<string>('');

  if (!run) {
    return (
      <div
        className="flex h-full items-center justify-center p-4 text-[12px] text-[var(--rh-text-muted)]"
        data-testid="workflow-artifacts-empty"
      >
        {t('workflow.artifacts.emptyRun')}
      </div>
    );
  }

  const artifacts = run.artifacts ?? [];
  const pendingApproval: WorkflowApprovalRequest | null =
    run.pendingApproval && run.pendingApproval.status === 'pending'
      ? run.pendingApproval
      : (run.status === 'waiting_hitl' || run.status === 'waiting_gate') && run.pendingHitlId
        ? {
            approvalId: run.pendingHitlId,
            runId: run.id,
            workflowId: run.workflowId,
            nodeId: run.pendingNodeId || 'approval',
            kind: 'hitl.approve',
            summary: run.summary || t('workflow.approval.defaultSummary'),
            status: 'pending',
          }
        : null;

  const buildHandoff = (nodeId: string, error?: string, logs?: string): WorkflowAgentHandoffPayload => {
    const node = run.definitionSnapshot?.nodes?.find((n) => n.id === nodeId);
    const firstHostId = run.hostIds?.[0];
    const hs = firstHostId ? run.hostStates?.[firstHostId] : undefined;
    return {
      workflowId: run.workflowId,
      workflowName: run.workflowName,
      runId: run.id,
      nodeId,
      nodeLabel: node?.label || node?.title || nodeId,
      nodeType: node?.type || node?.blockType || '',
      hostId: firstHostId,
      hostName: hs?.hostName,
      error: error || hs?.error || run.summary,
      logsExcerpt: logs?.slice(-1200),
    };
  };

  return (
    <div
      className="flex min-h-0 flex-1 flex-col bg-[var(--rh-bg-canvas)]"
      data-testid="workflow-artifacts-panel"
    >
      {/* Batch Run Switcher Tabs */}
      {batchRuns.length > 1 && onSelectRun && (
        <div
          className="flex items-center gap-1.5 overflow-x-auto border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2"
          data-testid="workflow-batch-tabs"
        >
          <span className="shrink-0 text-[11px] font-medium text-[var(--rh-text-muted)]">
            {t('workflow.artifacts.batchRuns')}
          </span>
          {batchRuns.map((br, idx) => {
            const active = br.id === run.id;
            return (
              <Button
                key={br.id}
                type="button"
                size="xs"
                variant={active ? 'primary' : 'outline'}
                data-testid={`workflow-batch-tab-${idx}`}
                onClick={() => onSelectRun(br)}
                className="shrink-0 gap-1"
              >
                <span className="mono">#{idx + 1}</span>
                <Badge
                  variant={active ? 'neutral' : runStatusBadgeVariant(br.status)}
                  className={
                    active
                      ? 'border-white/25 bg-white/20 px-1 py-0 text-[10px] text-white'
                      : 'px-1 py-0 text-[10px]'
                  }
                >
                  {localizeRunStatus(locale, br.status)}
                </Badge>
              </Button>
            );
          })}
        </div>
      )}

      {/* Run Header Summary */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2">
        <div className="flex min-w-0 items-center gap-2">
          <Badge variant={runStatusBadgeVariant(run.status)} data-testid="artifacts-run-status">
            {localizeRunStatus(locale, run.status)}
          </Badge>
          <span className="mono truncate text-[11px] text-[var(--rh-text-muted)]">
            {stripCjkInMono(run.id)}
          </span>
          {run.summary && (
            <span className="truncate text-[11.5px] text-[var(--rh-text-secondary)]">
              · {run.summary}
            </span>
          )}
        </div>
        {onOpenAgentRescue && (
          <Button
            type="button"
            size="xs"
            variant="agent"
            data-testid="artifacts-ask-agent-btn"
            onClick={() =>
              onOpenAgentRescue(
                buildHandoff(
                  run.pendingNodeId || run.steps[run.steps.length - 1]?.nodeId || 'workflow',
                  run.steps.find((s) => s.errorText)?.errorText,
                  run.steps.find((s) => s.errorText)?.logsText,
                ),
              )
            }
          >
            <BotIcon className="h-3 w-3" />
            {t('workflow.inspector.openAgentRescue')}
          </Button>
        )}
      </div>

      <ScrollArea className="min-h-0 flex-1 p-3">
        <div className="flex flex-col gap-3">
          {/* Resumable HITL / Canary Approval Card */}
          {pendingApproval && onResolveApproval && (
            <ResumableApprovalCard
              approval={pendingApproval}
              resumable={run.resumable !== false}
              locale={locale}
              hosts={hosts}
              busy={resolvingApproval}
              onResolve={onResolveApproval}
            />
          )}

          {/* Real-Time Streaming Step Log Output */}
          {(liveLogChunks.length > 0 || run.status === 'running') && (
            <LiveStepLogCard
              chunks={liveLogChunks}
              isRunning={run.status === 'running'}
              locale={locale}
            />
          )}

          {/* Structured Delivery Artifacts */}
          {artifacts.length > 0 && (
            <div className="flex flex-col gap-2.5" data-testid="workflow-artifacts-list">
              <div className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                {t('workflow.artifacts.deliverablesTitle')} ({artifacts.length})
              </div>
              {artifacts.map((art) => {
                if (art.kind === 'qr') {
                  return <OfflineQrCard key={art.id} artifact={art} locale={locale} />;
                }
                if (art.kind === 'metrics_table') {
                  return <MetricsTableCard key={art.id} artifact={art} locale={locale} />;
                }
                if (art.kind === 'text_file') {
                  return <TextFileCard key={art.id} artifact={art} locale={locale} />;
                }
                return <UrlCopyCard key={art.id} artifact={art} locale={locale} />;
              })}
            </div>
          )}

          {/* Step Execution Timeline & Logs */}
          <Card>
            <CardHeader>
              <CardTitle>
                {t('workflow.artifacts.stepsTitle')} ({run.steps.length})
              </CardTitle>
            </CardHeader>
            <CardContent className="flex flex-col gap-1.5">
              {run.steps.length === 0 ? (
                <div className="py-3 text-center text-[11.5px] text-[var(--rh-text-muted)]">
                  {t('workflow.artifacts.noSteps')}
                </div>
              ) : (
                run.steps.map((step) => {
                  const expanded = expandedStepId === step.id;
                  const isFailed =
                    step.status === 'failed' ||
                    step.status === 'fail' ||
                    step.status === 'error' ||
                    Boolean(step.errorText);
                  return (
                    <div
                      key={step.id}
                      data-testid={`artifacts-step-${step.nodeId}`}
                      className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-2"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-1.5">
                        <button
                          type="button"
                          onClick={() => {
                            setExpandedStepId(expanded ? '' : step.id);
                            onSelectNode?.(step.nodeId);
                          }}
                          className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left"
                        >
                          <Badge variant={runStatusBadgeVariant(step.status)}>
                            {localizeRunStatus(locale, step.status)}
                          </Badge>
                          <span className="mono truncate text-[11.5px] font-medium text-[var(--rh-text-primary)]">
                            {stripCjkInMono(step.nodeId)}
                          </span>
                          <span className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(step.blockType)} · {step.durationMs}ms
                          </span>
                        </button>
                        <div className="flex shrink-0 items-center gap-1">
                          {onRerunFromNode && (
                            <Button
                              type="button"
                              size="xs"
                              variant="outline"
                              disabled={Boolean(rerunningNodeId)}
                              data-testid={`artifacts-rerun-${step.nodeId}`}
                              onClick={() => onRerunFromNode(run, step.nodeId)}
                            >
                              {rerunningNodeId === step.nodeId ? (
                                <Loader2 className="h-3 w-3 animate-spin" />
                              ) : (
                                <RotateCcwIcon className="h-3 w-3" />
                              )}
                              {t('workflow.canvas.rerunFromNode')}
                            </Button>
                          )}
                          {isFailed && onOpenAgentRescue && (
                            <Button
                              type="button"
                              size="xs"
                              variant="agent"
                              data-testid={`artifacts-rescue-${step.nodeId}`}
                              onClick={() =>
                                onOpenAgentRescue(
                                  buildHandoff(step.nodeId, step.errorText, step.logsText),
                                )
                              }
                            >
                              <BotIcon className="h-3 w-3" />
                              {t('workflow.canvas.askAgentRescue')}
                            </Button>
                          )}
                        </div>
                      </div>
                      {expanded && (
                        <div className="mt-2">
                          <CodeBlock
                            code={stripCjkInMono(
                              step.logsText || step.errorText || JSON.stringify(step.output ?? {}, null, 2),
                            )}
                            className="max-h-[160px]"
                          />
                        </div>
                      )}
                    </div>
                  );
                })
              )}
            </CardContent>
          </Card>
        </div>
      </ScrollArea>
    </div>
  );
}
