import {
  AlertTriangleIcon,
  CheckIcon,
  PlayIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { Badge, Button, Checkbox } from '@/components/ui';
import { hasCjk, translate, translateWithFallback } from '@/lib/i18n';
import { toStrictAsciiMono } from '@/lib/runbook-utils';
import type { ExtendedHitlPart } from './agentDrawerHelpers';

export interface AgentBatchHitlCardProps {
  isWorkspace: boolean;
  locale: string;
  isZhLocaleFlag: boolean;
  pendingBatchApprovals: ExtendedHitlPart[];
  batchExcludedIds: Set<string>;
  batchBusy: boolean;
  showTruncatedBanner: boolean;
  truncatedNotice: { sessionId: string; stopReason: string } | null;
  onToggleBatchItem: (approvalId: string, included: boolean) => void;
  onBatchReject: (approvalIds: string[]) => void;
  onBatchApprove: (approvalIds: string[], grantSessionHost: boolean) => void;
  onContinueTruncated: (prompt: string) => void;
  onDismissTruncated: () => void;
}

export function AgentBatchHitlCard({
  isWorkspace,
  locale,
  isZhLocaleFlag,
  pendingBatchApprovals,
  batchExcludedIds,
  batchBusy,
  showTruncatedBanner,
  truncatedNotice,
  onToggleBatchItem,
  onBatchReject,
  onBatchApprove,
  onContinueTruncated,
  onDismissTruncated,
}: AgentBatchHitlCardProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  const selectedItems = pendingBatchApprovals.filter(
    (p) => p.approvalId && !batchExcludedIds.has(p.approvalId),
  );
  const selectedIds = selectedItems
    .map((p) => p.approvalId)
    .filter((id): id is string => Boolean(id));
  const allSelectedAreL1SessionGrantable =
    selectedItems.length > 0 &&
    selectedItems.every((p) => p.riskTier === 'L1' && Boolean(p.canGrantSessionHost));
  const hasAnyL2 = pendingBatchApprovals.some((p) => p.riskTier === 'L2');

  return (
    <>
      {pendingBatchApprovals.length >= 2 && (
        <div
          data-testid="agent-batch-hitl-card"
          className={
            isWorkspace
              ? 'mx-auto mb-2 flex w-full max-w-[680px] shrink-0 flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-agent-border)] bg-[var(--rh-bg-surface)] p-2.5 text-[12px] shadow-[var(--rh-shadow-card)]'
              : 'mx-2.5 mb-1.5 flex shrink-0 flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-agent-border)] bg-[var(--rh-bg-surface)] p-2.5 text-[12px] shadow-[var(--rh-shadow-card)]'
          }
        >
          <div className="flex min-w-0 items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-1.5 font-medium text-[var(--rh-text-primary)]">
              <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-agent)]" />
              <span className="truncate">
                {translateWithFallback(
                  locale,
                  'core.agent.hitl.batchTitle',
                  '本轮待执行清单（{count} 项）',
                  'Pending Action Queue ({count})',
                  { count: pendingBatchApprovals.length },
                )}
              </span>
            </div>
            <Badge variant={hasAnyL2 ? 'danger' : 'warning'} className="mono shrink-0 text-[10px]">
              {selectedIds.length}/{pendingBatchApprovals.length}
            </Badge>
          </div>

          <div className="flex max-h-[156px] flex-col gap-1 overflow-y-auto pr-0.5">
            {pendingBatchApprovals.map((item) => {
              const aid = item.approvalId ?? '';
              const checked = !batchExcludedIds.has(aid);
              const tier = item.riskTier;
              const cmdPreview = (item.editedCommand || item.command || item.remotePath || '').trim();
              const cmdHasCjk = hasCjk(cmdPreview);
              return (
                <label
                  key={aid}
                  data-testid={`agent-batch-hitl-item-${aid}`}
                  className="flex min-w-0 cursor-pointer items-start gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 px-2 py-1.5"
                >
                  <Checkbox
                    checked={checked}
                    disabled={batchBusy}
                    aria-label={item.summary || aid}
                    data-testid={`agent-batch-hitl-check-${aid}`}
                    onCheckedChange={(next) => onToggleBatchItem(aid, Boolean(next))}
                    className="mt-0.5 shrink-0"
                  />
                  <div className="min-w-0 flex-1">
                    <div className="flex min-w-0 items-center justify-between gap-1.5">
                      <span className="min-w-0 flex-1 truncate font-medium text-[var(--rh-text-primary)]">
                        {item.summary || String(item.approvalKind || aid)}
                      </span>
                      {(tier === 'L1' || tier === 'L2') && (
                        <Badge
                          variant={tier === 'L2' ? 'danger' : 'warning'}
                          className="mono shrink-0 px-1 py-0 text-[10px]"
                        >
                          {tier}
                        </Badge>
                      )}
                    </div>
                    {cmdPreview && (
                      <div
                        className={
                          cmdHasCjk
                            ? 'mt-0.5 truncate text-[11px] text-[var(--rh-text-muted)]'
                            : 'mono mt-0.5 truncate text-[11px] text-[var(--rh-text-muted)]'
                        }
                      >
                        {cmdHasCjk ? cmdPreview : toStrictAsciiMono(cmdPreview)}
                      </div>
                    )}
                  </div>
                </label>
              );
            })}
          </div>

          <div className="flex flex-wrap items-center justify-end gap-1.5 border-t border-[var(--rh-border-subtle)] pt-2">
            <Button
              type="button"
              size="xs"
              variant="danger"
              disabled={batchBusy || selectedIds.length === 0}
              data-testid="agent-batch-hitl-reject-btn"
              onClick={() => onBatchReject(selectedIds)}
            >
              <XIcon className="h-3 w-3" />
              <span>
                {translateWithFallback(locale, 'core.agent.hitl.rejectAll', '全部拒绝', 'Reject All')}
              </span>
            </Button>
            {allSelectedAreL1SessionGrantable ? (
              <>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  disabled={batchBusy || selectedIds.length === 0}
                  data-testid="agent-batch-hitl-approve-btn"
                  data-cta-tier="secondary"
                  onClick={() => onBatchApprove(selectedIds, false)}
                >
                  <CheckIcon className="h-3 w-3" />
                  <span>{t('core.agent.hitl.approveOnceSecondary')}</span>
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant="primary"
                  disabled={batchBusy || selectedIds.length === 0}
                  data-testid="agent-batch-hitl-grant-session-btn"
                  data-cta-tier="primary"
                  onClick={() => onBatchApprove(selectedIds, true)}
                >
                  <ShieldCheckIcon className="h-3 w-3" />
                  <span>{t('core.agent.hitl.grantSessionHostPrimary')}</span>
                </Button>
              </>
            ) : (
              <Button
                type="button"
                size="xs"
                variant="agent"
                disabled={batchBusy || selectedIds.length === 0}
                data-testid="agent-batch-hitl-approve-btn"
                data-cta-tier="primary"
                onClick={() => onBatchApprove(selectedIds, false)}
              >
                <CheckIcon className="h-3 w-3" />
                <span>
                  {translateWithFallback(locale, 'core.agent.hitl.approveAll', '全部批准', 'Approve All')}
                </span>
              </Button>
            )}
          </div>
        </div>
      )}

      {showTruncatedBanner && truncatedNotice && (
        <div
          data-testid="agent-truncated-banner"
          className={
            isWorkspace
              ? 'mx-auto mb-2 flex w-full max-w-[680px] shrink-0 items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/55 px-2.5 py-1.5 text-[11px] text-[var(--rh-text-primary)]'
              : 'mx-2.5 mb-1.5 flex shrink-0 items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/55 px-2.5 py-1.5 text-[11px] text-[var(--rh-text-primary)]'
          }
        >
          <div className="flex min-w-0 flex-1 items-center gap-1.5">
            <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
            <span className="min-w-0 flex-1 leading-snug">
              {truncatedNotice.stopReason === 'max_tool_rounds'
                ? t('agent.truncated.maxRoundsTitle')
                : t('agent.truncated.lengthTitle')}
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-1">
            <Button
              type="button"
              size="xs"
              variant="primary"
              data-testid="agent-continue-truncated-btn"
              onClick={() =>
                onContinueTruncated(
                  isZhLocaleFlag
                    ? '请继续刚才未完成的内容。'
                    : 'Please continue from where you left off.',
                )
              }
            >
              <PlayIcon className="h-2.5 w-2.5" />
              <span>{t('agent.truncated.continueBtn')}</span>
            </Button>
            <Button
              type="button"
              size="icon"
              variant="ghost"
              aria-label={t('core.agent.drawer.close')}
              onClick={onDismissTruncated}
              className="h-5 w-5"
            >
              <XIcon className="h-3 w-3" />
            </Button>
          </div>
        </div>
      )}
    </>
  );
}
