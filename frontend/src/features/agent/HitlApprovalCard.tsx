import { CheckIcon, Edit3Icon, RotateCcwIcon, ShieldAlertIcon, XIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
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
import type { MultiHostExecMode, MultiHostFailPolicy, UIMessagePart } from '@/lib/agent-types';
import { translate } from '@/lib/i18n';

export interface HitlApprovalCardProps {
  part: UIMessagePart;
  locale: string;
  onApprove: (
    approvalId: string,
    editedCommand?: string,
    mode?: MultiHostExecMode,
    failPolicy?: MultiHostFailPolicy,
  ) => Promise<void>;
  onReject: (approvalId: string) => Promise<void>;
  onRetryHost: (approvalId: string, hostId: string) => Promise<void>;
}

export function HitlApprovalCard({
  part,
  locale,
  onApprove,
  onReject,
  onRetryHost,
}: HitlApprovalCardProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const approvalId = part.approvalId ?? '';
  const initialCmd = part.editedCommand || part.command || '';

  const [editing, setEditing] = useState(false);
  const [cmdDraft, setCmdDraft] = useState(initialCmd);
  const [mode, setMode] = useState<MultiHostExecMode>(part.mode ?? 'canary');
  const [failPolicy, setFailPolicy] = useState<MultiHostFailPolicy>(part.failPolicy ?? 'stop_on_error');
  const [expandedHosts, setExpandedHosts] = useState<Set<string>>(() => new Set());
  const [validationErr, setValidationErr] = useState('');
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setCmdDraft(part.editedCommand || part.command || '');
  }, [part.command, part.editedCommand]);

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
  const isSsh =
    part.approvalKind === 'ssh_exec' ||
    part.approvalKind === 'workflow_multihost' ||
    part.approvalKind === 'workflow_rescue';
  const isMultihost = (part.matrix?.length ?? 0) > 1 || part.approvalKind === 'workflow_multihost';
  const hasWaitingCanary = Boolean(part.matrix?.some((r) => r.status === 'waiting_confirm'));
  const isActionable = status === 'pending' || hasWaitingCanary;

  const handleApproveClick = async () => {
    setValidationErr('');
    if (isSsh && !cmdDraft.trim()) {
      setValidationErr(t('core.agent.hitl.emptyCommandErr'));
      return;
    }
    setBusy(true);
    try {
      await onApprove(approvalId, isSsh ? cmdDraft.trim() : undefined, isMultihost ? mode : undefined, isMultihost ? failPolicy : undefined);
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

  return (
    <HitlCard
      tone="agent"
      className="text-[12px]"
      data-testid={`agent-hitl-card-${approvalId}`}
      data-hitl-status={status}
    >
      <div className="flex flex-wrap items-center justify-between gap-1.5">
        <div className="flex min-w-0 items-center gap-1.5">
          <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-agent-text)]" />
          <span className="truncate font-semibold text-[var(--rh-text-primary)]">
            {part.summary || approvalId}
          </span>
        </div>
        <Badge
          variant={
            status === 'rejected'
              ? 'danger'
              : status === 'completed' || status === 'approved'
                ? 'success'
                : 'warning'
          }
        >
          {status === 'rejected'
            ? t('core.agent.hitl.rejected')
            : status === 'completed'
              ? t('core.agent.hitl.completed')
              : status === 'approved'
                ? t('core.agent.hitl.approved')
                : t('core.agent.hitl.highRiskWrite')}
        </Badge>
      </div>

      {isMultihost && (
        <div className="flex flex-wrap items-center gap-2 text-[11px] text-[var(--rh-text-secondary)]">
          <div className="flex items-center gap-1">
            <span>{t('core.agent.hitl.strategyLabel')}:</span>
            {isActionable && !hasWaitingCanary ? (
              <Select value={mode} disabled={busy} onValueChange={(v) => v && setMode(v as MultiHostExecMode)}>
                <SelectTrigger disabled={busy} aria-label={t('core.agent.hitl.strategyLabel')} className="h-6 min-w-[96px] text-[11px]">
                  <SelectValue>{modeLabel(mode)}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="canary">{t('core.agent.hitl.mode.canary')}</SelectItem>
                  <SelectItem value="serial">{t('core.agent.hitl.mode.serial')}</SelectItem>
                  <SelectItem value="parallel">{t('core.agent.hitl.mode.parallel')}</SelectItem>
                </SelectPopup>
              </Select>
            ) : (
              <Badge variant="agent">{modeLabel(mode)}</Badge>
            )}
          </div>
          <div className="flex items-center gap-1">
            <span>{t('core.agent.hitl.failPolicyLabel')}:</span>
            {isActionable && !hasWaitingCanary ? (
              <Select value={failPolicy} disabled={busy} onValueChange={(v) => v && setFailPolicy(v as MultiHostFailPolicy)}>
                <SelectTrigger disabled={busy} aria-label={t('core.agent.hitl.failPolicyLabel')} className="h-6 min-w-[120px] text-[11px]">
                  <SelectValue>{failPolicyLabel(failPolicy)}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="stop_on_error">{t('core.agent.hitl.failPolicy.stopOnError')}</SelectItem>
                  <SelectItem value="continue_on_error">{t('core.agent.hitl.failPolicy.continueOnError')}</SelectItem>
                </SelectPopup>
              </Select>
            ) : (
              <Badge variant="neutral">{failPolicyLabel(failPolicy)}</Badge>
            )}
          </div>
          {part.matrix && part.matrix.length > 0 && (() => {
            const passed = part.matrix.filter((r) => r.status === 'pass').length;
            const failed = part.matrix.some((r) => r.status === 'fail');
            const total = part.matrix.length;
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
                className="mono ml-auto"
                data-testid={`agent-hitl-progress-${approvalId}`}
              >
                {activeMode} ({passed}/{total})
              </Badge>
            );
          })()}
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
              className="mono min-h-[54px] text-[11.5px]"
              value={cmdDraft}
              onChange={(e) => setCmdDraft(e.target.value)}
            />
          ) : (
            <CodeBlock code={`$ ${cmdDraft}`} />
          )}
        </div>
      )}

      {part.remotePath && !isSsh && (
        <CodeBlock code={`SFTP write -> ${part.remotePath} (.bak)`} />
      )}

      {part.matrix && part.matrix.length > 0 && (
        <div
          className="flex flex-col gap-1 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-1.5"
          data-testid={`agent-hitl-matrix-${approvalId}`}
        >
          {part.matrix.map((row, idx) => {
            const isExp = expandedHosts.has(row.hostId);
            return (
              <div key={row.hostId} className="flex flex-col gap-1 rounded bg-[var(--rh-bg-surface)] px-2 py-1">
                <div className="flex items-center justify-between gap-2">
                  <button
                    type="button"
                    aria-label={`${t('core.agent.hitl.toggleHostLog')} ${row.hostName}`}
                    className="min-w-0 truncate text-left text-[11.5px] font-medium text-[var(--rh-text-primary)]"
                    onClick={() => {
                      setExpandedHosts((prev) => {
                        const next = new Set(prev);
                        if (next.has(row.hostId)) next.delete(row.hostId);
                        else next.add(row.hostId);
                        return next;
                      });
                    }}
                  >
                    {idx + 1}. {row.hostName}
                  </button>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <Badge
                      variant={
                        row.status === 'pass'
                          ? 'success'
                          : row.status === 'fail'
                            ? 'danger'
                            : row.status === 'waiting_confirm' || row.status === 'running'
                              ? 'warning'
                              : 'neutral'
                      }
                      className="mono"
                    >
                      {row.status.toUpperCase()}
                      {row.durationMs > 0 ? ` ${(row.durationMs / 1000).toFixed(1)}s` : ''}
                    </Badge>
                    {row.status === 'fail' && (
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
                {isExp && ((row.logExcerpt ?? '').trim() || (row.error ?? '').trim()) && (
                  <CodeBlock
                    code={(row.logExcerpt ?? '').trim() || (row.error ?? '').trim()}
                    className="text-[10.5px]"
                  />
                )}
              </div>
            );
          })}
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
        <div className="flex flex-wrap items-center justify-end gap-1.5 pt-0.5">
          {isSsh && (
            <Button
              size="xs"
              variant="ghost"
              disabled={busy}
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
          <Button
            size="xs"
            variant="agent"
            disabled={busy}
            aria-label={
              hasWaitingCanary
                ? t('core.agent.hitl.approveCanaryNext')
                : `${t('core.agent.hitl.approve')} ${approvalId}`
            }
            data-testid={`agent-hitl-approve-btn-${approvalId}`}
            onClick={() => void handleApproveClick()}
          >
            <CheckIcon className="h-3 w-3" />
            {hasWaitingCanary ? t('core.agent.hitl.approveCanaryNext') : t('core.agent.hitl.approve')}
          </Button>
        </div>
      )}
    </HitlCard>
  );
}
