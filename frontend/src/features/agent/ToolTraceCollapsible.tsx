import {
  AlertCircleIcon,
  BookOpenIcon,
  CheckCircle2Icon,
  ChevronDownIcon,
  ChevronRightIcon,
  FileTextIcon,
  GlobeIcon,
  Loader2Icon,
  PencilIcon,
  PlugIcon,
  ShieldCheckIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useEffect, useRef, useState } from 'react';
import {
  Badge,
  CodeBlock,
  Collapsible,
  CollapsiblePanel,
  CollapsibleTrigger,
  StepsTimeline,
  StepsTimelineContent,
  StepsTimelineHeader,
  StepsTimelineItem,
  type StepStatus,
  TextShimmer,
  cn,
} from '@/components/ui';
import type { UIMessagePart } from '@/lib/agent-types';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface ToolTraceCollapsibleProps {
  toolCalls: UIMessagePart[];
  toolResults: UIMessagePart[];
  locale: string;
  isOlderTurn: boolean;
  isStreaming?: boolean;
}

function asRecord(val: unknown): Record<string, unknown> | null {
  return val && typeof val === 'object' && !Array.isArray(val) ? (val as Record<string, unknown>) : null;
}

function findToolResult(
  toolResults: UIMessagePart[],
  toolCallId?: string,
): UIMessagePart | undefined {
  if (!toolCallId) return undefined;
  return toolResults.find((r) => r.toolCallId === toolCallId);
}

function resolveToolCallStatus(call: UIMessagePart, res?: UIMessagePart): 'running' | 'ok' | 'error' {
  if (call.status === 'error' || res?.status === 'error') return 'error';
  if (call.status === 'ok' || res) return 'ok';
  return 'running';
}

function toStepStatus(status: 'running' | 'ok' | 'error'): StepStatus {
  if (status === 'ok') return 'completed';
  if (status === 'error') return 'error';
  return 'running';
}

function extractArgPreview(call: UIMessagePart): string {
  const args = asRecord(call.args);
  if (!args) return '';
  const name = (call.toolName || '').trim();

  if (name === 'doc_fetch') {
    const url = typeof args.url === 'string' ? args.url.trim() : '';
    return url;
  }
  if (name === 'connector_http_call') {
    const method = typeof args.method === 'string' ? args.method.trim().toUpperCase() : '';
    const target =
      (typeof args.url === 'string' && args.url.trim()) ||
      (typeof args.path === 'string' && args.path.trim()) ||
      '';
    return [method, target].filter(Boolean).join(' ');
  }
  if (name === 'connector_register' || name === 'connector_update_endpoints') {
    return (
      (typeof args.connectorId === 'string' && args.connectorId.trim()) ||
      (typeof args.name === 'string' && args.name.trim()) ||
      (typeof args.baseUrl === 'string' && args.baseUrl.trim()) ||
      ''
    );
  }
  if (name === 'read_skill' || name === 'connector_save_skill') {
    return typeof args.slug === 'string' ? args.slug.trim() : '';
  }
  if (name === 'sftp_read' || name === 'sftp_write') {
    return (
      (typeof args.remotePath === 'string' && args.remotePath.trim()) ||
      (typeof args.path === 'string' && args.path.trim()) ||
      ''
    );
  }
  if (name === 'logs_search') {
    return (
      (typeof args.query === 'string' && args.query.trim()) ||
      (typeof args.source === 'string' && args.source.trim()) ||
      ''
    );
  }
  if (name === 'ssh_exec') {
    return typeof args.command === 'string' ? args.command.trim() : '';
  }
  for (const key of ['hostId', 'name', 'host', 'target', 'url', 'title']) {
    const v = args[key];
    if (typeof v === 'string' && v.trim()) return v.trim();
  }
  return '';
}

function samePartsArray(a: UIMessagePart[], b: UIMessagePart[]): boolean {
  if (a === b) return true;
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i += 1) {
    const pa = a[i];
    const pb = b[i];
    if (
      pa !== pb &&
      (pa.toolCallId !== pb.toolCallId ||
        pa.toolName !== pb.toolName ||
        pa.status !== pb.status ||
        pa.durationMs !== pb.durationMs ||
        pa.result !== pb.result ||
        pa.args !== pb.args)
    ) {
      return false;
    }
  }
  return true;
}

function areToolTracePropsEqual(
  prev: ToolTraceCollapsibleProps,
  next: ToolTraceCollapsibleProps,
): boolean {
  return (
    prev.locale === next.locale &&
    prev.isOlderTurn === next.isOlderTurn &&
    prev.isStreaming === next.isStreaming &&
    samePartsArray(prev.toolCalls, next.toolCalls) &&
    samePartsArray(prev.toolResults, next.toolResults)
  );
}

/**
 * Compact default-collapsed tool execution bar + expandable vertical StepsTimeline.
 *
 * Wave 12 UX contract (#227):
 * - ALWAYS starts collapsed (`open = false`) both while running and after finishing (zero drawer layout jump).
 * - While running: renders a single-line live status row (`agent-tool-live-row`) showing the exact active
 *   ASCII tool name, step ratio `(i/N)` for multi-step chains, spinner + `TextShimmer`, and live elapsed time.
 * - When settled: switches cleanly to a static green check (or red alert) + `已调用 N 个工具 · <toolNames> · <sec>s`.
 * - Manual toggle: clicking expands/collapses the full vertical `StepsTimeline` anytime and preserves user's open choice.
 */
export const ToolTraceCollapsible = memo(function ToolTraceCollapsible({
  toolCalls,
  toolResults,
  locale,
  isOlderTurn,
  isStreaming = true,
}: ToolTraceCollapsibleProps): React.ReactElement {
  let activeRunningIndex = -1;
  let errorCount = 0;
  for (let i = 0; i < toolCalls.length; i += 1) {
    const call = toolCalls[i];
    const res = findToolResult(toolResults, call.toolCallId);
    const st = resolveToolCallStatus(call, res);
    if (st === 'running') {
      activeRunningIndex = i;
    } else if (st === 'error') {
      errorCount += 1;
    }
  }

  const isActivelyRunning = !isOlderTurn && isStreaming && activeRunningIndex >= 0;

  const [open, setOpen] = useState<boolean>(false);
  const [expandedToolIds, setExpandedToolIds] = useState<Record<string, boolean>>({});
  const [liveElapsedMs, setLiveElapsedMs] = useState<number>(0);
  const runStartedAtRef = useRef<number | null>(null);

  useEffect(() => {
    if (!isActivelyRunning) {
      return;
    }
    if (runStartedAtRef.current === null) {
      runStartedAtRef.current = Date.now();
    }
    const timer = window.setInterval(() => {
      if (runStartedAtRef.current === null) return;
      const elapsed = Date.now() - runStartedAtRef.current;
      if (elapsed >= 100) {
        setLiveElapsedMs(elapsed);
      }
    }, 200);
    return () => {
      window.clearInterval(timer);
    };
  }, [isActivelyRunning]);

  if (toolCalls.length === 0) return <></>;

  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const totalMs = toolCalls.reduce((acc, p) => {
    const res = findToolResult(toolResults, p.toolCallId);
    return acc + (p.durationMs ?? res?.durationMs ?? 0);
  }, 0);

  const activeCall = activeRunningIndex >= 0 ? toolCalls[activeRunningIndex] : toolCalls[toolCalls.length - 1];
  const activeToolName = stripCjkInMono(activeCall?.toolName || 'tool');
  const activeStepNumber = activeRunningIndex >= 0 ? activeRunningIndex + 1 : toolCalls.length;
  const callingLabel = t('core.agent.trace.callingTool');

  const uniqueToolNames = Array.from(
    new Set(toolCalls.map((call) => stripCjkInMono(call.toolName || 'tool'))),
  );
  const allToolNamesAscii = uniqueToolNames.join(', ');
  const calledToolsCompact =
    uniqueToolNames.length <= 2
      ? allToolNamesAscii
      : `${uniqueToolNames.slice(0, 2).join(', ')} +${uniqueToolNames.length - 2}`;

  const settledSummaryLabel =
    errorCount > 0
      ? t('core.agent.trace.calledFailedSummary', { count: toolCalls.length, failed: errorCount })
      : t('core.agent.trace.calledSummary', { count: toolCalls.length });
  const effectiveRunningMs = Math.max(totalMs, liveElapsedMs);
  const runningElapsedLabel =
    effectiveRunningMs >= 100 ? `${(effectiveRunningMs / 1000).toFixed(1)}s` : '';
  const effectiveSettledMs = totalMs > 0 ? totalMs : liveElapsedMs;
  const settledDurationSec = (effectiveSettledMs / 1000).toFixed(1);

  const triggerAriaLabel = isActivelyRunning
    ? toolCalls.length > 1
      ? `${callingLabel} ${activeToolName} (${activeStepNumber}/${toolCalls.length})`
      : `${callingLabel} ${activeToolName}`
    : `${settledSummaryLabel}: ${allToolNamesAscii}`;

  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <div
        className={cn(
          'min-w-0 w-full max-w-full overflow-hidden rounded-[var(--rh-radius-md)] border transition-colors',
          isActivelyRunning
            ? 'border-[var(--rh-primary-border)]/85 bg-[var(--rh-primary-soft)]/35'
            : errorCount > 0
              ? 'border-[var(--rh-danger-border)]/70 bg-[var(--rh-bg-subtle)]/75'
              : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65',
        )}
        data-testid="agent-tool-trace"
        data-running={isActivelyRunning ? 'true' : 'false'}
      >
        <CollapsibleTrigger
          aria-label={triggerAriaLabel}
          className="flex w-full min-w-0 cursor-pointer items-center justify-between gap-2 px-2.5 py-1.5 text-left text-[11.5px] text-[var(--rh-text-secondary)] transition-colors hover:text-[var(--rh-text-primary)]"
          data-testid="agent-tool-trace-trigger"
        >
          {isActivelyRunning ? (
            <span
              data-testid="agent-tool-live-row"
              className="flex w-full min-w-0 items-center justify-between gap-2"
            >
              <span className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden">
                <Loader2Icon
                  className="h-3.5 w-3.5 shrink-0 animate-spin motion-reduce:animate-none text-[var(--rh-brand-text)]"
                  aria-hidden="true"
                />
                <TextShimmer active={true} className="shrink-0 font-medium">
                  {callingLabel}
                </TextShimmer>
                <TextShimmer
                  active={true}
                  className="mono min-w-0 truncate text-[11px] font-semibold"
                >
                  {activeToolName}
                </TextShimmer>
                {toolCalls.length > 1 && (
                  <span className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]">
                    ({activeStepNumber}/{toolCalls.length})
                  </span>
                )}
              </span>
              <span className="flex shrink-0 items-center gap-1.5 text-[10.5px] text-[var(--rh-text-muted)]">
                {runningElapsedLabel && (
                  <span className="mono shrink-0" data-testid="agent-tool-live-elapsed">
                    {runningElapsedLabel}
                  </span>
                )}
                {open ? (
                  <ChevronDownIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                ) : (
                  <ChevronRightIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                )}
              </span>
            </span>
          ) : (
            <span
              data-testid="agent-tool-settled-row"
              className="flex w-full min-w-0 items-center justify-between gap-2"
            >
              <span className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden">
                {errorCount > 0 ? (
                  <AlertCircleIcon
                    className="h-3.5 w-3.5 shrink-0 text-[var(--rh-danger)]"
                    aria-hidden="true"
                  />
                ) : (
                  <CheckCircle2Icon
                    className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]"
                    aria-hidden="true"
                  />
                )}
                <span className="shrink-0 font-medium text-[var(--rh-text-secondary)]">
                  {settledSummaryLabel}
                </span>
                <span aria-hidden="true" className="shrink-0 text-[var(--rh-text-muted)]">
                  ·
                </span>
                <span
                  className="mono min-w-0 flex-1 truncate text-[10.5px] text-[var(--rh-text-muted)]"
                  title={allToolNamesAscii}
                >
                  {calledToolsCompact}
                </span>
              </span>
              <span className="flex shrink-0 items-center gap-1.5 text-[10.5px] text-[var(--rh-text-muted)]">
                <span className="mono shrink-0">{settledDurationSec}s</span>
                {open ? (
                  <ChevronDownIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                ) : (
                  <ChevronRightIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                )}
              </span>
            </span>
          )}
        </CollapsibleTrigger>

        <CollapsiblePanel>
          {open && (
            <div className="min-w-0 max-w-full border-t border-[var(--rh-border-subtle)]/80 px-2.5 py-2">
              <StepsTimeline data-testid="agent-tool-trace-steps">
                {toolCalls.map((call, idx) => {
                  const res = findToolResult(toolResults, call.toolCallId);
                  const status = resolveToolCallStatus(call, res);
                  const stepDurationMs = call.durationMs ?? res?.durationMs ?? 0;
                  const sec = (stepDurationMs / 1000).toFixed(1);
                  const safeToolName = stripCjkInMono(call.toolName || 'tool');
                  const payloadJson = res?.result
                    ? JSON.stringify(res.result, null, 2)
                    : JSON.stringify(call.args ?? {}, null, 2);
                  const hasPayload = Boolean(payloadJson && payloadJson !== '{}');
                  const rowKey = call.toolCallId || `tool-${idx}`;
                  const payloadOpen = Boolean(expandedToolIds[rowKey]);
                  const resRec = asRecord(res?.result);
                  const rawVaultHandle =
                    (typeof resRec?.credRef === 'string' && resRec.credRef.trim()) ||
                    (typeof resRec?.vaultRef === 'string' && resRec.vaultRef.trim()) ||
                    '';
                  const promotedFromEphemeral = Boolean(resRec?.promotedFromEphemeral && rawVaultHandle);
                  const sourceEphemeralRef =
                    typeof resRec?.sourceRef === 'string' && resRec.sourceRef.trim()
                      ? resRec.sourceRef.trim()
                      : 'vault://ephemeral/...';
                  const createdCredRef =
                    !promotedFromEphemeral &&
                    rawVaultHandle &&
                    (resRec?.status === 'created' ||
                      resRec?.status === 'updated' ||
                      resRec?.status === 'stored' ||
                      resRec?.vaultStored === true)
                      ? rawVaultHandle
                      : '';
                  const renamedTitle =
                    resRec?.status === 'renamed' && typeof resRec.title === 'string' && resRec.title.trim()
                      ? resRec.title.trim()
                      : '';
                  const docFetchedUrl =
                    (call.toolName === 'doc_fetch' || typeof resRec?.resolvedUrl === 'string') &&
                    typeof (resRec?.resolvedUrl || resRec?.url) === 'string'
                      ? String(resRec?.resolvedUrl || resRec?.url).trim()
                      : '';
                  const docMatchCount = typeof resRec?.matchCount === 'number' ? resRec.matchCount : 0;
                  const registeredConnName =
                    resRec?.status === 'registered' && typeof resRec?.name === 'string'
                      ? resRec.name.trim()
                      : '';
                  const registeredConnRef =
                    resRec?.status === 'registered' && typeof resRec?.secretRef === 'string'
                      ? resRec.secretRef.trim()
                      : '';
                  const httpStatusCode = typeof resRec?.statusCode === 'number' ? resRec.statusCode : null;
                  const httpMethodStr =
                    typeof resRec?.method === 'string' ? resRec.method.toUpperCase() : '';
                  const interceptedCount =
                    typeof resRec?.interceptedCount === 'number'
                      ? resRec.interceptedCount
                      : resRec?.interceptedSecrets && typeof resRec.interceptedSecrets === 'object'
                        ? Object.keys(resRec.interceptedSecrets as Record<string, unknown>).length
                        : 0;
                  const savedSkillSlug =
                    resRec?.status === 'saved' && typeof resRec?.slug === 'string'
                      ? resRec.slug.trim()
                      : '';
                  const readSkillSlug =
                    call.toolName === 'read_skill'
                      ? String(resRec?.slug ?? call.args?.slug ?? '').trim()
                      : '';
                  const errorText =
                    status === 'error'
                      ? (typeof resRec?.error === 'string' && resRec.error.trim()) ||
                        (typeof resRec?.message === 'string' && resRec.message.trim()) ||
                        (typeof res?.result === 'string' && res.result.trim()) ||
                        ''
                      : '';

                  const hasStructuredSummary = Boolean(
                    promotedFromEphemeral ||
                      createdCredRef ||
                      docFetchedUrl ||
                      registeredConnName ||
                      httpStatusCode !== null ||
                      savedSkillSlug ||
                      readSkillSlug ||
                      renamedTitle,
                  );
                  const argPreview =
                    status === 'running' || !hasStructuredSummary ? extractArgPreview(call) : '';
                  const hasDetails = Boolean(
                    argPreview ||
                      errorText ||
                      hasStructuredSummary ||
                      (hasPayload && payloadOpen),
                  );
                  const showStepShimmer = status === 'running' && isActivelyRunning;

                  return (
                    <StepsTimelineItem
                      key={rowKey}
                      status={toStepStatus(status)}
                      isLast={idx === toolCalls.length - 1}
                    >
                      <StepsTimelineHeader>
                        <button
                          type="button"
                          disabled={!hasPayload}
                          aria-expanded={hasPayload ? payloadOpen : undefined}
                          aria-label={`${t('core.agent.trace.inspectPayload')} ${safeToolName}`}
                          data-testid={`agent-tool-row-${rowKey}`}
                          onClick={() => {
                            if (!hasPayload) return;
                            setExpandedToolIds((prev) => ({ ...prev, [rowKey]: !prev[rowKey] }));
                          }}
                          className={cn(
                            'flex w-full min-w-0 items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] px-1.5 py-0.5 text-left transition-colors',
                            hasPayload
                              ? 'cursor-pointer hover:bg-[var(--rh-bg-surface)]/80'
                              : 'cursor-default',
                          )}
                        >
                          <span className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden">
                            {showStepShimmer ? (
                              <TextShimmer
                                active={true}
                                className="mono truncate text-[11px] font-medium"
                              >
                                {safeToolName}
                              </TextShimmer>
                            ) : (
                              <span
                                className={cn(
                                  'mono truncate text-[11px] font-medium',
                                  status === 'error'
                                    ? 'text-[var(--rh-danger)]'
                                    : 'text-[var(--rh-text-primary)]',
                                )}
                              >
                                {safeToolName}
                              </span>
                            )}
                          </span>
                          <span className="flex shrink-0 items-center gap-1">
                            {(stepDurationMs > 0 || status !== 'running') && (
                              <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                                {sec}s
                              </span>
                            )}
                            <Badge
                              variant={
                                status === 'error'
                                  ? 'danger'
                                  : status === 'ok'
                                    ? 'success'
                                    : 'primary'
                              }
                              className="mono px-1.5 py-0 text-[9.5px]"
                            >
                              {status.toUpperCase()}
                            </Badge>
                            {hasPayload &&
                              (payloadOpen ? (
                                <ChevronDownIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
                              ) : (
                                <ChevronRightIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
                              ))}
                          </span>
                        </button>
                      </StepsTimelineHeader>

                      {hasDetails && (
                        <StepsTimelineContent className="px-1.5">
                          {argPreview && (
                            <div
                              className="min-w-0 max-w-full break-all line-clamp-2 text-[10.5px] leading-[1.35] text-[var(--rh-text-muted)]"
                              title={argPreview}
                            >
                              {argPreview}
                            </div>
                          )}

                          {errorText && (
                            <div
                              className="min-w-0 max-w-full rounded-[var(--rh-radius-sm)] border border-[var(--rh-danger-border)]/70 bg-[var(--rh-danger-soft)]/70 px-2 py-1 text-[10.5px] leading-[1.4] whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-[var(--rh-danger)]"
                              data-testid={`agent-trace-error-${rowKey}`}
                            >
                              {errorText}
                            </div>
                          )}

                          {promotedFromEphemeral && (
                            <div
                              className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                              data-testid="agent-trace-ephemeral-promoted-row"
                            >
                              <Badge
                                variant="success"
                                className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                              >
                                <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                                <span>{t('core.agent.trace.ephemeralPromoted')}</span>
                              </Badge>
                              <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                                {stripCjkInMono(`${sourceEphemeralRef} -> ${rawVaultHandle}`)}
                              </span>
                            </div>
                          )}

                          {createdCredRef && (
                            <div
                              className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                              data-testid="agent-trace-vault-created-row"
                            >
                              <Badge
                                variant="success"
                                className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                              >
                                <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                                <span>{t('core.agent.secret.badgeStored')}</span>
                              </Badge>
                              <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                                {stripCjkInMono(createdCredRef)}
                              </span>
                            </div>
                          )}

                          {docFetchedUrl && (
                            <div
                              className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                              data-testid="agent-trace-doc-fetch-row"
                            >
                              <Badge
                                variant="primary"
                                className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                              >
                                <FileTextIcon className="h-3 w-3 shrink-0" />
                                <span>{t('core.agent.trace.docFetched')}</span>
                              </Badge>
                              <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                                {stripCjkInMono(
                                  docMatchCount > 0 ? `${docFetchedUrl} (${docMatchCount})` : docFetchedUrl,
                                )}
                              </span>
                            </div>
                          )}

                          {registeredConnName && (
                            <div
                              className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                              data-testid="agent-trace-connector-reg-row"
                            >
                              <Badge
                                variant="success"
                                className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                              >
                                <PlugIcon className="h-3 w-3 shrink-0" />
                                <span>{t('core.agent.trace.connectorRegistered')}</span>
                              </Badge>
                              <span className="min-w-0 max-w-full break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                                {registeredConnName}
                              </span>
                              {registeredConnRef && (
                                <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-muted)]">
                                  {stripCjkInMono(registeredConnRef)}
                                </span>
                              )}
                            </div>
                          )}

                          {httpStatusCode !== null && (
                            <div
                              className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                              data-testid="agent-trace-http-call-row"
                            >
                              <Badge
                                variant={httpStatusCode >= 200 && httpStatusCode < 300 ? 'success' : 'warning'}
                                className="mono max-w-full gap-1 whitespace-normal break-all text-[10px]"
                              >
                                <GlobeIcon className="h-3 w-3 shrink-0" />
                                <span>
                                  {stripCjkInMono(
                                    httpMethodStr ? `${httpMethodStr} ${httpStatusCode}` : `HTTP ${httpStatusCode}`,
                                  )}
                                </span>
                              </Badge>
                              {interceptedCount > 0 && (
                                <Badge
                                  variant="agent"
                                  className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                                  data-testid="agent-trace-ephemeral-badge"
                                >
                                  <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                                  <span>
                                    {translate(locale, 'core.agent.trace.ephemeralIntercepted', {
                                      count: interceptedCount,
                                    })}
                                  </span>
                                </Badge>
                              )}
                            </div>
                          )}

                          {savedSkillSlug && (
                            <div
                              className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                              data-testid="agent-trace-skill-saved-row"
                            >
                              <Badge
                                variant="primary"
                                className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                              >
                                <BookOpenIcon className="h-3 w-3 shrink-0" />
                                <span>{t('core.agent.trace.skillSaved')}</span>
                              </Badge>
                              <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                                {stripCjkInMono(`skills/${savedSkillSlug}/SKILL.md`)}
                              </span>
                            </div>
                          )}

                          {readSkillSlug && !savedSkillSlug && (
                            <div
                              className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                              data-testid="agent-trace-skill-read-row"
                            >
                              <Badge
                                variant="neutral"
                                className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                              >
                                <BookOpenIcon className="h-3 w-3 shrink-0" />
                                <span>{t('core.agent.trace.skillRead')}</span>
                              </Badge>
                              <span className="mono min-w-0 max-w-full break-all text-[10px] text-[var(--rh-text-secondary)]">
                                {stripCjkInMono(`skills/${readSkillSlug}/SKILL.md`)}
                              </span>
                            </div>
                          )}

                          {renamedTitle && (
                            <div
                              className="flex min-w-0 max-w-full flex-wrap items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/75 bg-[var(--rh-bg-surface)]/80 px-2 py-1"
                              data-testid="agent-trace-session-renamed-row"
                            >
                              <Badge
                                variant="primary"
                                className="max-w-full gap-1 whitespace-normal break-all text-left text-[10px]"
                              >
                                <PencilIcon className="h-3 w-3 shrink-0" />
                                <span>{t('core.agent.trace.renamedTitle')}</span>
                              </Badge>
                              <span className="min-w-0 flex-1 break-words text-[11px] font-medium text-[var(--rh-text-primary)]">
                                {renamedTitle}
                              </span>
                            </div>
                          )}

                          {hasPayload && payloadOpen && (
                            <div className="min-w-0 max-w-full pt-0.5">
                              <CodeBlock
                                code={payloadJson}
                                className="max-h-[140px] max-w-full overflow-auto p-1.5 text-[10.5px]"
                              />
                            </div>
                          )}
                        </StepsTimelineContent>
                      )}
                    </StepsTimelineItem>
                  );
                })}
              </StepsTimeline>
            </div>
          )}
        </CollapsiblePanel>
      </div>
    </Collapsible>
  );
}, areToolTracePropsEqual);
