import { ChevronRightIcon } from 'lucide-react';
import type * as React from 'react';
import { memo } from 'react';
import {
  RunbookStepStatusIcon,
  type RunbookStepVisualState,
} from '@/components/runbook/RunbookStepStatusIcon';
import { cn } from '@/components/ui';
import type { FlowFileEntry, FlowRunStepRecord, FlowStep } from '@/lib/bridge';
import { translate, translateWithFallback } from '@/lib/i18n';
import {
  extractSpeedtestRows,
  formatDurationCompact,
  getStepReconcileBadgeKind,
  isAsciiOnly,
  isFlowStatusSkipped,
  normalizeFlowStatus,
  sanitizeCommercialFlowText,
  toStrictAsciiMono,
} from '@/lib/runbook-utils';
import { FlowRunbookStepDetail, type InlineSheetTabId } from './FlowRunbookStepDetail';
import { extractStepUri, getStepScopeLabel, localizeStepDisplay } from './flowUtils';

export interface FlowStepRowProps {
  locale: string;
  slug: string;
  step: FlowStep;
  stepRec: FlowRunStepRecord | null;
  isPriorCheckpoint: boolean;
  isThisRunning: boolean;
  stepElapsedMs: number;
  liveLogs: string;
  artifacts: Array<Record<string, unknown>>;
  allFiles: FlowFileEntry[];
  expandedOverride?: boolean;
  sheetTabOverride?: InlineSheetTabId;
  copiedUri: boolean;
  inlineQrOpen: boolean;
  inlineQrDataUri: string;
  running: boolean;
  resolvingChoice: '' | 'reuse' | 'reinstall';
  choiceError: string;
  onToggleExpand: (nextOpen: boolean) => void;
  onChangeTab: (tab: InlineSheetTabId) => void;
  onResolveChoice: (choice: 'reuse' | 'reinstall') => void;
  onCopyUri: (uri: string) => void;
  onToggleQr: (uri: string) => void;
  onRetryStep: () => void;
  onApplyRescue: (
    stepTitle: string,
    diagnosis: { fixNote: string; diffText: string; stderrTail: string },
  ) => void;
  onJumpToHost?: () => void;
  onOpenSubscriptions?: () => void;
}

function FlowStepRowImpl({
  locale,
  slug,
  step,
  stepRec,
  isPriorCheckpoint,
  isThisRunning,
  stepElapsedMs,
  liveLogs,
  artifacts,
  allFiles,
  expandedOverride,
  sheetTabOverride,
  copiedUri,
  inlineQrOpen,
  inlineQrDataUri,
  running,
  resolvingChoice,
  choiceError,
  onToggleExpand,
  onChangeTab,
  onResolveChoice,
  onCopyUri,
  onToggleQr,
  onRetryStep,
  onApplyRescue,
  onJumpToHost,
  onOpenSubscriptions,
}: FlowStepRowProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  const locStep = localizeStepDisplay(step, locale);
  const effectiveStatus = stepRec?.status
    ? normalizeFlowStatus(stepRec.status)
    : isThisRunning
      ? 'running'
      : isPriorCheckpoint
        ? 'checkpoint'
        : 'idle';
  const outObj =
    stepRec?.output && typeof stepRec.output === 'object' && !Array.isArray(stepRec.output)
      ? stepRec.output
      : null;
  const speedRows = extractSpeedtestRows(outObj);
  const stepUri = extractStepUri(stepRec, artifacts);
  const isWarn = Boolean(outObj?.rolledBack || outObj?.warn) || effectiveStatus === 'partial';
  const reconcileBadge = getStepReconcileBadgeKind(stepRec, isPriorCheckpoint);

  const visualState: RunbookStepVisualState =
    effectiveStatus === 'running'
      ? 'running'
      : effectiveStatus === 'waiting_choice'
        ? 'waiting_choice'
        : effectiveStatus === 'failed'
          ? 'failed'
          : isPriorCheckpoint
            ? 'checkpoint'
            : effectiveStatus === 'passed' || effectiveStatus === 'partial'
              ? 'passed'
              : isFlowStatusSkipped(effectiveStatus)
                ? 'skipped'
                : 'idle';

  const autoExpanded =
    effectiveStatus === 'waiting_choice' ||
    effectiveStatus === 'failed' ||
    Boolean(outObj?.rolledBack) ||
    speedRows.length > 0;
  const isOpen = expandedOverride !== undefined ? expandedOverride : autoExpanded;
  const hasState = Boolean(stepRec) || isPriorCheckpoint;
  const activeTab: InlineSheetTabId = sheetTabOverride ?? (hasState ? 'result' : 'script');

  let inlineText = '';
  let inlineTone = 'text-[var(--rh-text-muted)]';
  let inlineMono = false;
  if (effectiveStatus === 'running') {
    const lastLine = liveLogs
      .split('\n')
      .map((l) => l.trim())
      .filter(Boolean)
      .pop();
    inlineText = sanitizeCommercialFlowText(
      lastLine ||
        stepRec?.summary ||
        translateWithFallback(locale, 'flow.runbook.runningEllipsis', '正在执行…', 'Running…'),
      locale,
    );
    inlineMono = isAsciiOnly(inlineText);
    inlineTone = 'text-[12px] text-[var(--rh-text-muted)]';
  } else if (effectiveStatus === 'waiting_choice') {
    inlineText = sanitizeCommercialFlowText(stepRec?.summary || t('agent.runbook.choicePrompt'), locale);
    inlineTone = 'font-medium text-[var(--rh-warning)]';
  } else if (effectiveStatus === 'failed') {
    inlineText = sanitizeCommercialFlowText(stepRec?.summary || t('flow.run.status.failed'), locale);
    inlineTone = 'text-[var(--rh-danger)]';
  } else if (stepRec || isPriorCheckpoint) {
    inlineText = sanitizeCommercialFlowText(
      stepRec?.summary ||
        (isPriorCheckpoint
          ? translateWithFallback(
              locale,
              'flow.runbook.checkpointReused',
              '已复用上次结果',
              'Reused checkpoint',
            )
          : ''),
      locale,
    );
  }

  const rightTime =
    effectiveStatus === 'running'
      ? `${(stepElapsedMs / 1000).toFixed(1)}s`
      : formatDurationCompact(stepRec?.durationMs);
  const scopeLabel = getStepScopeLabel(step, locale);

  return (
    <div>
      <button
        type="button"
        data-testid={`flow-step-row-${step.id}`}
        data-step-status={effectiveStatus}
        data-checkpoint-reused={isPriorCheckpoint ? 'true' : undefined}
        aria-expanded={isOpen}
        onClick={() => onToggleExpand(!isOpen)}
        className="flex min-h-[48px] w-full cursor-pointer select-none items-center justify-between gap-3 px-4 text-left transition-colors hover:bg-[var(--rh-bg-subtle)]"
      >
        <span className="flex min-w-0 flex-1 items-center gap-3">
          <RunbookStepStatusIcon state={visualState} warn={isWarn} />
          <span
            className={cn(
              'shrink-0 text-[13px] text-[var(--rh-text-primary)]',
              effectiveStatus === 'running' || effectiveStatus === 'waiting_choice' || isOpen
                ? 'font-medium'
                : 'font-normal',
            )}
          >
            {locStep.title}
          </span>

          {isPriorCheckpoint && (
            <span
              data-testid={`flow-step-checkpoint-badge-${step.id}`}
              className="shrink-0 rounded border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-1.5 py-0.5 text-[12px] font-normal text-[var(--rh-text-muted)]"
            >
              {translateWithFallback(
                locale,
                'flow.runbook.checkpointReused',
                '已复用上次结果',
                'Reused checkpoint',
              )}
            </span>
          )}

          {!isPriorCheckpoint && reconcileBadge === 'rolled_back' && (
            <span
              data-testid={`flow-step-reconciled-badge-${step.id}`}
              className="shrink-0 rounded border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] px-1.5 py-0.5 text-[12px] font-normal text-[var(--rh-warning)]"
            >
              {translateWithFallback(
                locale,
                'flow.runbook.rolledBack',
                '已自动回滚',
                'Auto-rolled back',
              )}
            </span>
          )}

          {inlineText && (
            <span
              data-testid={`flow-step-inline-${step.id}`}
              className={cn('min-w-0 truncate text-[12px]', inlineTone, inlineMono && 'mono')}
            >
              {inlineMono ? toStrictAsciiMono(inlineText) : inlineText}
            </span>
          )}
        </span>

        <span className="flex shrink-0 items-center gap-2.5">
          {rightTime ? (
            <span
              data-testid={`flow-step-time-${step.id}`}
              className="mono tnum min-w-[44px] text-right text-[12px] text-[var(--rh-text-muted)]"
            >
              {toStrictAsciiMono(rightTime)}
            </span>
          ) : (
            <span
              data-testid={`flow-step-scope-${step.id}`}
              className="min-w-[44px] text-right text-[12px] text-[var(--rh-text-muted)]"
            >
              {scopeLabel}
            </span>
          )}
          <ChevronRightIcon
            className={cn(
              'h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)] transition-transform',
              isOpen && 'rotate-90',
            )}
            aria-hidden="true"
          />
        </span>
      </button>

      {isOpen && (
        <FlowRunbookStepDetail
          locale={locale}
          slug={slug}
          step={step}
          stepRec={stepRec}
          stepStatus={effectiveStatus}
          isPriorCheckpoint={isPriorCheckpoint}
          liveLogs={liveLogs}
          allFiles={allFiles}
          stepUri={stepUri}
          copiedUri={copiedUri}
          inlineQrOpen={inlineQrOpen}
          inlineQrDataUri={inlineQrDataUri}
          running={running}
          resolvingChoice={resolvingChoice}
          choiceError={choiceError}
          activeTab={activeTab}
          onChangeTab={onChangeTab}
          onResolveChoice={onResolveChoice}
          onCopyUri={() => onCopyUri(stepUri)}
          onToggleQr={() => onToggleQr(stepUri)}
          onRetryStep={onRetryStep}
          onApplyRescue={(diagnosis) => onApplyRescue(locStep.title, diagnosis)}
          onJumpToHost={onJumpToHost}
          onOpenSubscriptions={onOpenSubscriptions}
        />
      )}
    </div>
  );
}

export const FlowStepRow = memo(FlowStepRowImpl);
FlowStepRow.displayName = 'FlowStepRow';
