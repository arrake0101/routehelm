import { ArrowUpRightIcon, CheckIcon, CopyIcon, Loader2, QrCodeIcon } from 'lucide-react';
import type * as React from 'react';
import { memo, useEffect, useMemo, useState } from 'react';
import { RunbookThroughputBars } from '@/components/runbook/RunbookThroughputBars';
import { cn } from '@/components/ui';
import {
  FlowApi,
  type FlowFileEntry,
  type FlowRunStepRecord,
  type FlowStep,
} from '@/lib/bridge';
import { translate, translateWithFallback } from '@/lib/i18n';
import {
  extractChoiceOptions,
  extractChoiceProtocolRows,
  extractFailureDiagnosis,
  extractSpeedtestRows,
  extractStructuredKvRows,
  isAsciiOnly,
  sanitizeCommercialFlowText,
  toStrictAsciiMono,
} from '@/lib/runbook-utils';
import { buildStepEntryCommand, getStepEntryHint, getStepScriptFiles } from './flowUtils';

export type InlineSheetTabId = 'result' | 'script' | 'terminal';

export interface FlowRunbookStepDetailProps {
  locale: string;
  slug: string;
  step: FlowStep;
  stepRec: FlowRunStepRecord | null;
  stepStatus: string;
  isPriorCheckpoint: boolean;
  liveLogs: string;
  allFiles: FlowFileEntry[];
  stepUri: string;
  copiedUri: boolean;
  inlineQrOpen: boolean;
  inlineQrDataUri: string;
  running: boolean;
  resolvingChoice: '' | 'reuse' | 'reinstall';
  choiceError: string;
  activeTab: InlineSheetTabId;
  onChangeTab: (tab: InlineSheetTabId) => void;
  onResolveChoice: (choice: 'reuse' | 'reinstall') => void;
  onCopyUri: () => void;
  onToggleQr: () => void;
  onRetryStep: () => void;
  onApplyRescue: (diagnosis: { fixNote: string; diffText: string; stderrTail: string }) => void;
  onJumpToHost?: () => void;
  onOpenSubscriptions?: () => void;
}

function StepUriActions({
  locale,
  stepId,
  stepUri,
  copiedUri,
  inlineQrOpen,
  inlineQrDataUri,
  onCopyUri,
  onToggleQr,
}: {
  locale: string;
  stepId: string;
  stepUri: string;
  copiedUri: boolean;
  inlineQrOpen: boolean;
  inlineQrDataUri: string;
  onCopyUri: () => void;
  onToggleQr: () => void;
}): React.ReactElement | null {
  if (!stepUri) return null;
  const t = (k: string) => translate(locale, k);
  return (
    <>
      <div className="flex flex-wrap items-center gap-2 pt-1">
        <button
          type="button"
          data-testid={`flow-step-copy-uri-${stepId}`}
          onClick={onCopyUri}
          className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-md border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2.5 text-[12px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
        >
          {copiedUri ? <CheckIcon className="h-3 w-3" /> : <CopyIcon className="h-3 w-3" />}
          <span>{copiedUri ? t('flow.step.copied') : t('flow.step.copyUri')}</span>
        </button>
        <button
          type="button"
          data-testid={`flow-step-qr-${stepId}`}
          onClick={onToggleQr}
          className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-md border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2.5 text-[12px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
        >
          <QrCodeIcon className="h-3 w-3" />
          <span>{t('flow.step.showQr')}</span>
        </button>
      </div>
      {inlineQrOpen && inlineQrDataUri && (
        <div className="flex justify-center pt-1">
          <img
            src={inlineQrDataUri}
            alt={t('flow.step.showQr')}
            data-testid={`flow-step-qr-img-${stepId}`}
            className="h-[152px] w-[152px] rounded-lg border border-[var(--rh-border-subtle)] bg-white p-1"
          />
        </div>
      )}
    </>
  );
}

function FlowRunbookStepDetailImpl({
  locale,
  slug,
  step,
  stepRec,
  stepStatus,
  isPriorCheckpoint,
  liveLogs,
  allFiles,
  stepUri,
  copiedUri,
  inlineQrOpen,
  inlineQrDataUri,
  running,
  resolvingChoice,
  choiceError,
  activeTab,
  onChangeTab,
  onResolveChoice,
  onCopyUri,
  onToggleQr,
  onRetryStep,
  onApplyRescue,
  onJumpToHost,
  onOpenSubscriptions,
}: FlowRunbookStepDetailProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  const scriptFiles = useMemo(() => getStepScriptFiles(step, allFiles), [step, allFiles]);
  const primaryScriptFile = scriptFiles[0];
  const primaryScriptPath = primaryScriptFile?.path ?? '';
  const primaryScriptUpdatedAt =
    primaryScriptFile && 'updatedAt' in primaryScriptFile
      ? String((primaryScriptFile as { updatedAt?: string }).updatedAt ?? '')
      : '';
  const primaryScriptFingerprint = primaryScriptFile
    ? `${primaryScriptFile.sha256 || ''}:${primaryScriptFile.size ?? 0}:${primaryScriptFile.modTime || ''}:${primaryScriptUpdatedAt}`
    : '';
  const hasState = Boolean(stepRec) || isPriorCheckpoint;
  const effectiveTab: InlineSheetTabId = !hasState && activeTab === 'result' ? 'script' : activeTab;

  const [diskScriptContent, setDiskScriptContent] = useState<string>('');
  const [scriptLoading, setScriptLoading] = useState(false);
  const [showFullScript, setShowFullScript] = useState(false);
  const [showFixDiff, setShowFixDiff] = useState(false);

  const outputObj =
    stepRec?.output && typeof stepRec.output === 'object' && !Array.isArray(stepRec.output)
      ? stepRec.output
      : null;

  const inlineOutputScript = useMemo(() => {
    if (!outputObj) return '';
    for (const k of ['command', 'script']) {
      const v = outputObj[k];
      if (typeof v === 'string' && v.trim()) return v.trim();
    }
    return '';
  }, [outputObj]);

  useEffect(() => {
    setDiskScriptContent('');
    setShowFullScript(false);
    setShowFixDiff(false);
  }, [slug, primaryScriptPath, step.id]);

  useEffect(() => {
    if (effectiveTab !== 'script' || !showFullScript || !primaryScriptPath || !slug) return;
    let cancelled = false;
    setScriptLoading(true);
    void FlowApi.readFlowFile(slug, primaryScriptPath)
      .then((content) => {
        if (!cancelled) setDiskScriptContent(content);
      })
      .catch(() => {
        if (!cancelled) setDiskScriptContent('');
      })
      .finally(() => {
        if (!cancelled) setScriptLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [effectiveTab, showFullScript, primaryScriptPath, primaryScriptFingerprint, slug]);

  const speedRows = useMemo(() => extractSpeedtestRows(outputObj), [outputObj]);
  const choiceProtocols = useMemo(
    () => (stepStatus === 'waiting_choice' ? extractChoiceProtocolRows(outputObj, locale) : []),
    [stepStatus, outputObj, locale],
  );
  const choiceOptions = useMemo(
    () => (stepStatus === 'waiting_choice' ? extractChoiceOptions(outputObj, locale) : []),
    [stepStatus, outputObj, locale],
  );
  const kvRows = useMemo(
    () =>
      stepStatus !== 'waiting_choice' && speedRows.length === 0
        ? extractStructuredKvRows(outputObj, locale)
        : [],
    [stepStatus, speedRows.length, outputObj, locale],
  );
  const failureDiagnosis = useMemo(
    () => (stepStatus === 'failed' ? extractFailureDiagnosis(stepRec, locale) : null),
    [stepStatus, stepRec, locale],
  );

  const combinedLogs = useMemo(() => {
    const outLog =
      outputObj && typeof outputObj.log === 'string'
        ? outputObj.log
        : outputObj && typeof outputObj.logText === 'string'
          ? outputObj.logText
          : '';
    const base = stepRec?.logText || outLog || '';
    if (!liveLogs) return base;
    if (!base) return liveLogs;
    if (liveLogs.includes(base)) return liveLogs;
    if (base.includes(liveLogs)) return base;
    return base.endsWith('\n') || liveLogs.startsWith('\n')
      ? `${base}${liveLogs}`
      : `${base}\n${liveLogs}`;
  }, [stepRec?.logText, outputObj, liveLogs]);

  const entryCommand = useMemo(() => {
    if (inlineOutputScript) return inlineOutputScript.split(/\r?\n/)[0]?.trim() || inlineOutputScript;
    return buildStepEntryCommand(step, primaryScriptPath);
  }, [inlineOutputScript, step, primaryScriptPath]);

  const entryHint = useMemo(() => getStepEntryHint(step, locale), [step, locale]);
  const hasExpandableSource = Boolean(primaryScriptPath || (step.kind === 'agent' && step.agentRule));
  const isLocalSpeedtestStep =
    step.kind === 'app' &&
    (step.uses === 'app.speedtest_and_register' || step.uses === 'app.speedtest');

  const cleanSummary = sanitizeCommercialFlowText(stepRec?.summary, locale);

  return (
    <div
      data-testid={`flow-step-sheet-${step.id}`}
      className="bg-[var(--rh-bg-canvas)]/50 px-11 pt-1 pb-4"
    >
      <div className="mb-3 flex items-center gap-3 border-b border-[var(--rh-border-subtle)] pb-2 text-[12px]">
        {hasState && (
          <button
            type="button"
            data-testid={`flow-step-sheet-tab-result-${step.id}`}
            onClick={() => onChangeTab('result')}
            className={cn(
              'cursor-pointer transition-colors',
              effectiveTab === 'result'
                ? 'font-medium text-[var(--rh-text-primary)]'
                : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]',
            )}
          >
            {translateWithFallback(locale, 'agent.runbook.tabResultShort', '结果', 'Result')}
          </button>
        )}
        <button
          type="button"
          data-testid={`flow-step-sheet-tab-script-${step.id}`}
          onClick={() => onChangeTab('script')}
          className={cn(
            'cursor-pointer transition-colors',
            effectiveTab === 'script'
              ? 'font-medium text-[var(--rh-text-primary)]'
              : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]',
          )}
        >
          {translateWithFallback(locale, 'agent.runbook.tabScript', '执行脚本', 'Script')}
        </button>
        {(combinedLogs || hasState) && (
          <button
            type="button"
            data-testid={`flow-step-sheet-tab-terminal-${step.id}`}
            onClick={() => onChangeTab('terminal')}
            className={cn(
              'cursor-pointer transition-colors',
              effectiveTab === 'terminal'
                ? 'font-medium text-[var(--rh-text-primary)]'
                : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]',
            )}
          >
            {translateWithFallback(locale, 'agent.runbook.tabTerminal', '终端输出', 'Terminal Output')}
          </button>
        )}
      </div>

      {effectiveTab === 'script' && (
        <div data-testid={`flow-step-sheet-script-panel-${step.id}`} className="space-y-2">
          {entryCommand ? (
            <div className="flex items-center justify-between gap-3 rounded-lg border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2">
              <code
                data-testid={`flow-step-sheet-script-${step.id}`}
                className="mono block min-w-0 flex-1 overflow-x-auto text-[12px] whitespace-nowrap text-[var(--rh-text-primary)] select-text"
              >
                {toStrictAsciiMono(entryCommand)}
              </code>
              {hasExpandableSource && (
                <button
                  type="button"
                  data-testid={`flow-step-sheet-script-toggle-${step.id}`}
                  onClick={() => setShowFullScript((v) => !v)}
                  className="shrink-0 cursor-pointer text-[12px] text-[var(--rh-text-muted)] transition-colors hover:text-[var(--rh-text-primary)]"
                >
                  {showFullScript
                    ? translateWithFallback(
                        locale,
                        'flow.runbook.hideScriptSource',
                        '收起源码',
                        'Hide source',
                      )
                    : translateWithFallback(
                        locale,
                        'flow.runbook.showScriptSource',
                        '展开源码',
                        'View source',
                      )}
                </button>
              )}
            </div>
          ) : (
            <div className="text-[12px] text-[var(--rh-text-muted)]">
              {t('flow.inspector.noScriptFiles')}
            </div>
          )}

          {entryHint && (
            <p className="m-0 text-[12px] leading-relaxed text-[var(--rh-text-muted)]">
              {entryHint}
            </p>
          )}

          {showFullScript && hasExpandableSource && (
            <div data-testid={`flow-step-sheet-script-source-${step.id}`}>
              {scriptLoading ? (
                <div className="flex items-center gap-1.5 py-2 text-[12px] text-[var(--rh-text-muted)]">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                  <span>
                    {translateWithFallback(
                      locale,
                      'flow.runbook.loadingScript',
                      '读取脚本中…',
                      'Loading script…',
                    )}
                  </span>
                </div>
              ) : step.kind === 'agent' && step.agentRule ? (
                <pre className="mono m-0 max-h-[220px] overflow-auto rounded-lg border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2 text-[12px] leading-relaxed whitespace-pre-wrap break-all text-[var(--rh-text-muted)] select-text">
                  {step.agentRule}
                </pre>
              ) : diskScriptContent ? (
                <pre className="mono m-0 max-h-[240px] overflow-auto rounded-lg border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2 text-[12px] leading-relaxed whitespace-pre-wrap break-all text-[var(--rh-text-muted)] select-text">
                  {toStrictAsciiMono(diskScriptContent)}
                </pre>
              ) : (
                <div className="text-[12px] text-[var(--rh-text-muted)]">
                  {t('flow.inspector.noScriptFiles')}
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {effectiveTab === 'terminal' && (
        <div data-testid={`flow-step-sheet-terminal-panel-${step.id}`}>
          {combinedLogs ? (
            <pre
              data-testid={`flow-step-sheet-terminal-${step.id}`}
              className="mono m-0 max-h-[220px] overflow-auto text-[12px] leading-relaxed whitespace-pre-wrap break-all text-[var(--rh-text-muted)] select-text"
            >
              {toStrictAsciiMono(combinedLogs)}
            </pre>
          ) : (
            <div className="text-[12px] text-[var(--rh-text-muted)]">
              {translateWithFallback(
                locale,
                'agent.runbook.noLogs',
                '暂无终端输出',
                'No terminal output',
              )}
            </div>
          )}
        </div>
      )}

      {effectiveTab === 'result' && hasState && (
        <>
          {stepStatus === 'waiting_choice' ? (
            <div data-testid={`flow-choice-panel-${step.id}`}>
              {choiceProtocols.length > 0 ? (
                <div
                  data-testid={`flow-choice-inbounds-${step.id}`}
                  className="mb-3.5 divide-y divide-[var(--rh-border-subtle)]"
                >
                  {choiceProtocols.map((p, idx) => (
                    <div
                      key={`${p.name}-${idx}`}
                      className="flex items-center justify-between gap-4 py-2 text-[13px]"
                    >
                      <div className="flex items-center gap-2.5">
                        <span className="font-medium text-[var(--rh-text-primary)]">{p.name}</span>
                        {p.port && (
                          <span className="mono tnum text-[12px] text-[var(--rh-text-muted)]">
                            {toStrictAsciiMono(`:${p.port}`)}
                          </span>
                        )}
                      </div>
                      <span className="text-right text-[12px] text-[var(--rh-text-muted)]">
                        {p.note}
                      </span>
                    </div>
                  ))}
                </div>
              ) : (
                <div className="mb-3 text-[13px] text-[var(--rh-text-secondary)]">
                  {cleanSummary || t('agent.runbook.choicePrompt')}
                </div>
              )}

              <div className="flex flex-wrap items-center gap-2 pt-1">
                {choiceOptions.map((opt) => {
                  const isPrimary = opt.id === 'reuse';
                  const isThisResolving = resolvingChoice === opt.id;
                  const disabled =
                    Boolean(resolvingChoice) || (running && stepStatus !== 'waiting_choice');
                  return (
                    <button
                      key={opt.id}
                      type="button"
                      disabled={disabled}
                      title={opt.description || undefined}
                      data-testid={`flow-choice-${opt.id}-btn`}
                      onClick={() => onResolveChoice(opt.id)}
                      className={cn(
                        'inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg px-3.5 text-[13px] transition-colors disabled:cursor-not-allowed disabled:opacity-50',
                        isPrimary
                          ? 'bg-[var(--rh-text-primary)] font-medium text-[var(--rh-bg-canvas)] hover:opacity-90'
                          : 'border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] hover:border-[var(--rh-border-strong)]',
                      )}
                    >
                      {isThisResolving && (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                      )}
                      <span>{opt.label}</span>
                    </button>
                  );
                })}
                {resolvingChoice && (
                  <span
                    data-testid="flow-choice-resolving"
                    className="text-[12px] text-[var(--rh-text-muted)]"
                  >
                    {t('agent.runbook.choiceResolving')}
                  </span>
                )}
              </div>

              {choiceError && (
                <div
                  role="alert"
                  data-testid="flow-choice-error"
                  className="pt-2 text-[12px] text-[var(--rh-danger)]"
                >
                  {choiceError}
                </div>
              )}
            </div>
          ) : stepStatus === 'failed' && failureDiagnosis ? (
            <div data-testid={`flow-step-failure-bar-${step.id}`} className="space-y-3">
              <p
                data-testid="flow-rescue-note"
                className="m-0 text-[13px] leading-relaxed text-[var(--rh-text-primary)]"
              >
                {failureDiagnosis.fixNote}
              </p>

              {showFixDiff && failureDiagnosis.diffText && (
                <pre
                  data-testid="flow-rescue-diff"
                  className="mono m-0 max-h-[180px] overflow-auto rounded-lg border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2 text-[12px] leading-relaxed whitespace-pre-wrap text-[var(--rh-text-muted)]"
                >
                  {toStrictAsciiMono(failureDiagnosis.diffText)}
                </pre>
              )}

              <div className="flex flex-wrap items-center gap-3">
                {!isLocalSpeedtestStep && (
                  <button
                    type="button"
                    disabled={running}
                    data-testid="flow-rescue-apply-btn"
                    onClick={() => onApplyRescue(failureDiagnosis)}
                    className="inline-flex h-8 cursor-pointer items-center rounded-lg bg-[var(--rh-text-primary)] px-3.5 text-[13px] font-medium text-[var(--rh-bg-canvas)] transition-opacity hover:opacity-90 disabled:opacity-50"
                  >
                    {translateWithFallback(
                      locale,
                      'flow.runbook.rescueApplyBtn',
                      '应用适配并继续',
                      'Apply Fix & Continue',
                    )}
                  </button>
                )}
                <button
                  type="button"
                  disabled={running}
                  data-testid="flow-retry-step-btn"
                  onClick={onRetryStep}
                  className={cn(
                    'inline-flex h-8 cursor-pointer items-center rounded-lg text-[13px] transition-colors disabled:opacity-50',
                    isLocalSpeedtestStep
                      ? 'bg-[var(--rh-text-primary)] px-3.5 font-medium text-[var(--rh-bg-canvas)] hover:opacity-90'
                      : 'border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-3 text-[var(--rh-text-primary)] hover:border-[var(--rh-border-strong)]',
                  )}
                >
                  {t('flow.step.retryBtn')}
                </button>
                {!isLocalSpeedtestStep && failureDiagnosis.diffText && (
                  <button
                    type="button"
                    data-testid="flow-rescue-diff-toggle"
                    onClick={() => setShowFixDiff((v) => !v)}
                    className="cursor-pointer text-[12px] text-[var(--rh-text-muted)] transition-colors hover:text-[var(--rh-text-primary)]"
                  >
                    {showFixDiff
                      ? translateWithFallback(
                          locale,
                          'flow.runbook.rescueHideDiff',
                          '收起改动对比',
                          'Hide diff',
                        )
                      : translateWithFallback(
                          locale,
                          'flow.runbook.rescueShowDiff',
                          '查看改动对比',
                          'View diff',
                        )}
                  </button>
                )}
              </div>
            </div>
          ) : speedRows.length > 0 ? (
            <div data-testid={`flow-step-result-${step.id}`} className="space-y-2.5">
              <RunbookThroughputBars
                rows={speedRows}
                locale={locale}
                testId={`flow-speedtest-bars-${step.id}`}
              />
              <StepUriActions
                locale={locale}
                stepId={step.id}
                stepUri={stepUri}
                copiedUri={copiedUri}
                inlineQrOpen={inlineQrOpen}
                inlineQrDataUri={inlineQrDataUri}
                onCopyUri={onCopyUri}
                onToggleQr={onToggleQr}
              />
              {stepStatus === 'passed' && (onJumpToHost || onOpenSubscriptions) && (
                <div
                  data-testid={`flow-step-quick-links-${step.id}`}
                  className="flex flex-wrap items-center gap-2.5 pt-1 text-[12px] text-[var(--rh-text-muted)]"
                >
                  {onJumpToHost && (
                    <button
                      type="button"
                      data-testid={`flow-step-jump-host-${step.id}`}
                      onClick={onJumpToHost}
                      className="inline-flex cursor-pointer items-center gap-1 bg-transparent p-0 text-[12px] text-[var(--rh-text-secondary)] underline-offset-4 transition-colors hover:text-[var(--rh-text-primary)] hover:underline"
                    >
                      <span>
                        {translateWithFallback(
                          locale,
                          'flow.runbook.quickLinkViewHost',
                          '查看主机',
                          'View Host',
                        )}
                      </span>
                      <ArrowUpRightIcon className="h-3 w-3 opacity-70" aria-hidden="true" />
                    </button>
                  )}
                  {onJumpToHost && onOpenSubscriptions && (
                    <span className="opacity-40" aria-hidden="true">
                      ·
                    </span>
                  )}
                  {onOpenSubscriptions && (
                    <button
                      type="button"
                      data-testid={`flow-step-open-subscriptions-${step.id}`}
                      onClick={onOpenSubscriptions}
                      className="inline-flex cursor-pointer items-center gap-1 bg-transparent p-0 text-[12px] text-[var(--rh-text-secondary)] underline-offset-4 transition-colors hover:text-[var(--rh-text-primary)] hover:underline"
                    >
                      <span>
                        {translateWithFallback(
                          locale,
                          'flow.runbook.quickLinkViewNodes',
                          '查看节点池',
                          'View Node Pool',
                        )}
                      </span>
                      <ArrowUpRightIcon className="h-3 w-3 opacity-70" aria-hidden="true" />
                    </button>
                  )}
                </div>
              )}
            </div>
          ) : kvRows.length > 0 ? (
            <div data-testid={`flow-step-result-${step.id}`} className="space-y-2">
              <div
                data-testid={`flow-step-kv-${step.id}`}
                className="divide-y divide-[var(--rh-border-subtle)]/70"
              >
                {kvRows.map((kv, idx) => (
                  <div
                    key={idx}
                    className="flex items-center justify-between gap-4 py-1.5 text-[13px]"
                  >
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{kv.label}</span>
                    <span
                      className={cn(
                        'text-right font-medium text-[var(--rh-text-primary)]',
                        kv.monoValue && isAsciiOnly(kv.value) && 'mono tnum text-[12px] font-normal',
                      )}
                    >
                      {kv.monoValue && isAsciiOnly(kv.value)
                        ? toStrictAsciiMono(kv.value)
                        : kv.value}
                    </span>
                  </div>
                ))}
              </div>
              <StepUriActions
                locale={locale}
                stepId={step.id}
                stepUri={stepUri}
                copiedUri={copiedUri}
                inlineQrOpen={inlineQrOpen}
                inlineQrDataUri={inlineQrDataUri}
                onCopyUri={onCopyUri}
                onToggleQr={onToggleQr}
              />
            </div>
          ) : (
            <div
              data-testid={`flow-step-result-${step.id}`}
              className="space-y-2 text-[13px] text-[var(--rh-text-secondary)]"
            >
              <div>
                {cleanSummary ||
                  (isPriorCheckpoint
                    ? translateWithFallback(
                        locale,
                        'flow.runbook.checkpointReused',
                        '已复用上次结果',
                        'Reused checkpoint',
                      )
                    : t('flow.run.status.passed'))}
              </div>
              <StepUriActions
                locale={locale}
                stepId={step.id}
                stepUri={stepUri}
                copiedUri={copiedUri}
                inlineQrOpen={inlineQrOpen}
                inlineQrDataUri={inlineQrDataUri}
                onCopyUri={onCopyUri}
                onToggleQr={onToggleQr}
              />
            </div>
          )}
        </>
      )}
    </div>
  );
}

export const FlowRunbookStepDetail = memo(FlowRunbookStepDetailImpl);
FlowRunbookStepDetail.displayName = 'FlowRunbookStepDetail';
