import {
  AlertTriangleIcon,
  CheckIcon,
  ChevronDownIcon,
  ChevronUpIcon,
  PlayIcon,
  ServerIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useState } from 'react';
import { Badge, Button, Checkbox } from '@/components/ui';
import { isAsciiOnly, translate, translateWithFallback } from '@/lib/i18n';
import { toStrictAsciiMono } from '@/lib/runbook-utils';
import type { ExtendedHitlPart } from './agentDrawerHelpers';
import {
  formatCommandPreview,
  normalizeHitlTitle,
  resolveHitlHostLabels,
} from './HitlApprovalCard';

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
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [expandedIds, setExpandedIds] = useState<Set<string>>(() => new Set());

  const selectedItems = pendingBatchApprovals.filter(
    (p) => p.approvalId && !batchExcludedIds.has(p.approvalId),
  );
  const selectedIds = selectedItems
    .map((p) => p.approvalId)
    .filter((id): id is string => Boolean(id));
  const totalCount = pendingBatchApprovals.length;
  const isSubset = selectedIds.length > 0 && selectedIds.length < totalCount;
  const allSelectedAreL1SessionGrantable =
    selectedItems.length > 0 &&
    selectedItems.every((p) => p.riskTier === 'L1' && Boolean(p.canGrantSessionHost));
  const hasAnyL2 = pendingBatchApprovals.some((p) => p.riskTier === 'L2');

  const toggleExpand = (aid: string) => {
    setExpandedIds((prev) => {
      const next = new Set(prev);
      if (next.has(aid)) next.delete(aid);
      else next.add(aid);
      return next;
    });
  };

  const renderDetailBlock = (item: ExtendedHitlPart) => {
    const codeLines: string[] = [];
    const cmd = (item.editedCommand || item.command || '').trim();
    if (cmd) codeLines.push(formatCommandPreview(cmd));
    if (item.remotePath) codeLines.push(`path: ${item.remotePath}`);
    if (item.connectorPreview?.url) {
      const method = (item.connectorPreview.method || 'GET').toUpperCase();
      codeLines.push(`${method} ${item.connectorPreview.url}`);
    }
    if (item.connectorPreview?.bodyPreview) {
      codeLines.push(item.connectorPreview.bodyPreview);
    }
    if (item.diffCard?.diffs && item.diffCard.diffs.length > 0) {
      for (const ch of item.diffCard.diffs.slice(0, 6)) {
        codeLines.push(`${ch.path}: ${String(ch.oldValue ?? '')} -> ${String(ch.newValue ?? '')}`);
      }
    } else if (item.diffCard?.unifiedDiff) {
      codeLines.push(item.diffCard.unifiedDiff);
    }
    const hostLabels = resolveHitlHostLabels(item);
    if (codeLines.length === 0 && hostLabels.length === 0) return null;
    const codeText = codeLines.join('\n');
    const codeAscii = codeText ? isAsciiOnly(codeText) : true;
    return (
      <div
        data-testid={`agent-batch-hitl-detail-${item.approvalId}`}
        className="mt-1.5 flex max-h-[160px] flex-col gap-1.5 overflow-auto rounded border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] px-2.5 py-2 text-[10.5px] leading-[1.5] text-[var(--rh-text-secondary)] [scrollbar-width:thin]"
      >
        {codeText &&
          (codeAscii ? (
            <pre
              className="mono m-0 p-0 whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-inherit"
              style={{
                background: 'transparent',
                border: 'none',
                fontFamily: 'var(--rh-font-mono)',
              }}
            >
              <code
                className="mono block bg-transparent p-0 text-inherit"
                style={{ fontFamily: 'var(--rh-font-mono)' }}
              >
                {toStrictAsciiMono(codeText)}
              </code>
            </pre>
          ) : (
            <div
              className="whitespace-pre-wrap break-words [overflow-wrap:anywhere]"
              style={{ fontFamily: 'var(--rh-font-sans)' }}
            >
              {codeText}
            </div>
          ))}
        {hostLabels.length > 0 && (
          <div
            className={`flex min-w-0 items-center gap-1 text-[10.5px] text-[var(--rh-text-muted)] ${
              codeText ? 'border-t border-[var(--rh-border-subtle)]/70 pt-1' : ''
            }`}
            style={{ fontFamily: 'var(--rh-font-sans)' }}
          >
            <ServerIcon className="h-2.5 w-2.5 shrink-0" aria-hidden="true" />
            <span className="min-w-0 break-words">hosts: {hostLabels.join(', ')}</span>
          </div>
        )}
      </div>
    );
  };

  const hasDetailContent = (item: ExtendedHitlPart): boolean =>
    Boolean(
      (item.editedCommand || item.command || '').trim() ||
        item.remotePath ||
        resolveHitlHostLabels(item).length > 0 ||
        item.connectorPreview?.url ||
        item.connectorPreview?.bodyPreview ||
        (item.diffCard?.diffs && item.diffCard.diffs.length > 0) ||
        Boolean(item.diffCard?.unifiedDiff),
    );

  return (
    <>
      {pendingBatchApprovals.length >= 2 && (
        <div className={isWorkspace ? 'mx-auto w-full max-w-[780px] shrink-0 px-5 pb-2' : 'shrink-0 px-2.5 pb-1.5'}>
          <div
            data-testid="agent-batch-hitl-card"
            className={`flex flex-col gap-2 rounded-[var(--rh-radius-md)] border bg-[var(--rh-bg-surface)] p-2.5 text-[12px] shadow-[var(--rh-shadow-card)] ${
              hasAnyL2 ? 'border-[var(--rh-danger-border)]' : 'border-[var(--rh-agent-border)]'
            }`}
          >
            <div className="flex min-w-0 items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-1.5 font-medium text-[var(--rh-text-primary)]">
                <ShieldAlertIcon
                  className={`h-3.5 w-3.5 shrink-0 ${
                    hasAnyL2 ? 'text-[var(--rh-danger)]' : 'text-[var(--rh-agent)]'
                  }`}
                />
                <span className="truncate">
                  {translateWithFallback(
                    locale,
                    'core.agent.hitl.batchTitle',
                    '本轮待执行清单（{count} 项）',
                    'Pending Action Queue ({count})',
                    { count: totalCount },
                  )}
                </span>
              </div>
              <Badge variant={hasAnyL2 ? 'danger' : 'warning'} className="mono shrink-0 text-[10px]">
                {selectedIds.length}/{totalCount}
              </Badge>
            </div>

            <div className="flex max-h-[220px] flex-col gap-1 overflow-y-auto pr-0.5">
              {pendingBatchApprovals.map((item) => {
                const aid = item.approvalId ?? '';
                const checked = !batchExcludedIds.has(aid);
                const tier = item.riskTier;
                const rowTitle = normalizeHitlTitle(item, locale) || String(item.approvalKind || aid);
                const hostLabels = resolveHitlHostLabels(item);
                const cmdPreview = (item.editedCommand || item.command || item.remotePath || '').trim();
                const showPreviewLine = Boolean(cmdPreview) && cmdPreview !== rowTitle;
                const cmdAscii = isAsciiOnly(cmdPreview);
                const canExpand = hasDetailContent(item);
                const isExpanded = expandedIds.has(aid);
                return (
                  <div
                    key={aid}
                    data-testid={`agent-batch-hitl-item-${aid}`}
                    className="flex min-w-0 flex-col rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 px-2 py-1.5"
                  >
                    <div className="flex min-w-0 items-start gap-2">
                      <Checkbox
                        checked={checked}
                        disabled={batchBusy}
                        aria-label={rowTitle}
                        data-testid={`agent-batch-hitl-check-${aid}`}
                        onCheckedChange={(next) => onToggleBatchItem(aid, Boolean(next))}
                        className="mt-0.5 shrink-0"
                      />
                      <div className="min-w-0 flex-1">
                        <div className="flex min-w-0 items-center justify-between gap-1.5">
                          <div className="flex min-w-0 flex-1 items-center gap-1.5">
                            <span className="min-w-0 truncate font-medium text-[var(--rh-text-primary)]">
                              {rowTitle}
                            </span>
                            {hostLabels.length > 0 && (
                              <span
                                data-testid={`agent-batch-hitl-host-${aid}`}
                                className="inline-flex max-w-[140px] shrink-0 items-center gap-1 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-1.5 py-0 text-[10px] text-[var(--rh-text-secondary)]"
                                title={hostLabels.join(', ')}
                              >
                                <ServerIcon className="h-2.5 w-2.5 shrink-0 text-[var(--rh-text-muted)]" aria-hidden="true" />
                                <span className="truncate">
                                  {hostLabels.length === 1
                                    ? hostLabels[0]
                                    : `${hostLabels[0]} +${hostLabels.length - 1}`}
                                </span>
                              </span>
                            )}
                          </div>
                          <div className="flex shrink-0 items-center gap-1">
                            {(tier === 'L1' || tier === 'L2') && (
                              <Badge
                                variant={tier === 'L2' ? 'danger' : 'warning'}
                                className="mono shrink-0 px-1 py-0 text-[10px]"
                              >
                                {tier}
                              </Badge>
                            )}
                            {canExpand && (
                              <button
                                type="button"
                                data-testid={`agent-batch-hitl-expand-${aid}`}
                                onClick={() => toggleExpand(aid)}
                                className="inline-flex h-5 cursor-pointer items-center gap-0.5 rounded px-1 text-[10.5px] text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]"
                              >
                                <span>
                                  {isExpanded
                                    ? t('agent.hitl.batchCollapseDetail')
                                    : t('agent.hitl.batchExpandDetail')}
                                </span>
                                {isExpanded ? (
                                  <ChevronUpIcon className="h-3 w-3" aria-hidden="true" />
                                ) : (
                                  <ChevronDownIcon className="h-3 w-3" aria-hidden="true" />
                                )}
                              </button>
                            )}
                          </div>
                        </div>
                        {!isExpanded && showPreviewLine && (
                          <div
                            className={
                              cmdAscii
                                ? 'mono mt-0.5 truncate text-[11px] text-[var(--rh-text-muted)]'
                                : 'mt-0.5 truncate text-[11px] text-[var(--rh-text-muted)]'
                            }
                            style={cmdAscii ? undefined : { fontFamily: 'var(--rh-font-sans)' }}
                          >
                            {cmdAscii ? toStrictAsciiMono(cmdPreview) : cmdPreview}
                          </div>
                        )}
                        {isExpanded && renderDetailBlock(item)}
                      </div>
                    </div>
                  </div>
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
                  {isSubset
                    ? t('agent.hitl.batchRejectSelected', {
                        selected: selectedIds.length,
                        total: totalCount,
                      })
                    : translateWithFallback(locale, 'core.agent.hitl.rejectAll', '全部拒绝', 'Reject All')}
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
                    {isSubset
                      ? t('agent.hitl.batchApproveSelected', {
                          selected: selectedIds.length,
                          total: totalCount,
                        })
                      : translateWithFallback(locale, 'core.agent.hitl.approveAll', '全部批准', 'Approve All')}
                  </span>
                </Button>
              )}
            </div>
          </div>
        </div>
      )}

      {showTruncatedBanner && truncatedNotice && (
        <div className={isWorkspace ? 'mx-auto w-full max-w-[780px] shrink-0 px-5 pb-2' : 'shrink-0 px-2.5 pb-1.5'}>
          <div
            data-testid="agent-truncated-banner"
            className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/55 px-2.5 py-1.5 text-[11px] text-[var(--rh-text-primary)]"
          >
            <div className="flex min-w-0 flex-1 items-center gap-1.5">
              <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
              <span className="min-w-0 flex-1 leading-snug">
                {truncatedNotice.stopReason === 'tool_loop'
                  ? t('agent.truncated.toolLoopTitle')
                  : truncatedNotice.stopReason === 'max_tool_rounds'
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
        </div>
      )}
    </>
  );
}
