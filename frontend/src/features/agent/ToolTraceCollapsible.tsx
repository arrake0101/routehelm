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
import { useEffect, useState } from 'react';
import {
  Badge,
  CodeBlock,
  Collapsible,
  CollapsiblePanel,
  CollapsibleTrigger,
} from '@/components/ui';
import type { UIMessagePart } from '@/lib/agent-types';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface ToolTraceCollapsibleProps {
  toolCalls: UIMessagePart[];
  toolResults: UIMessagePart[];
  locale: string;
  isOlderTurn: boolean;
}

function asRecord(val: unknown): Record<string, unknown> | null {
  return val && typeof val === 'object' && !Array.isArray(val) ? (val as Record<string, unknown>) : null;
}

const READ_ONLY_TOOL_NAMES = new Set([
  'vps.facts.read',
  'vps_facts_read',
  'probe_doh',
  'logs_search',
  'doc_fetch',
  'sftp_read',
  'read_skill',
  'skills_list',
]);

function isReadOnlyToolCall(call: UIMessagePart, res?: UIMessagePart): boolean {
  if (typeof call.readOnly === 'boolean') return call.readOnly;
  if (typeof res?.readOnly === 'boolean') return res.readOnly;
  const name = (call.toolName || '').trim();
  if (READ_ONLY_TOOL_NAMES.has(name)) return true;
  if (name === 'connector_http_call') {
    const resRec = asRecord(res?.result);
    const method = String(resRec?.method ?? call.args?.method ?? '').toUpperCase();
    return method === 'GET' || method === 'HEAD' || method === 'OPTIONS';
  }
  return false;
}

export function ToolTraceCollapsible({
  toolCalls,
  toolResults,
  locale,
  isOlderTurn,
}: ToolTraceCollapsibleProps): React.ReactElement {
  const [open, setOpen] = useState(!isOlderTurn);
  const [expandedToolIds, setExpandedToolIds] = useState<Record<string, boolean>>({});

  useEffect(() => {
    if (isOlderTurn) {
      setOpen(false);
    }
  }, [isOlderTurn]);

  if (toolCalls.length === 0) return <></>;

  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const totalMs = toolCalls.reduce((acc, p) => acc + (p.durationMs ?? 0), 0);
  const totalSec = (totalMs / 1000).toFixed(1);

  let readOnlyCount = 0;
  let actionCount = 0;
  for (const call of toolCalls) {
    const res = toolResults.find((r) => r.toolCallId === call.toolCallId);
    if (isReadOnlyToolCall(call, res)) {
      readOnlyCount += 1;
    } else {
      actionCount += 1;
    }
  }

  const summaryLabel =
    actionCount === 0
      ? `${t('core.agent.trace.summaryPrefix')} ${readOnlyCount} ${t('core.agent.trace.summarySuffix')}`
      : readOnlyCount === 0
        ? t('core.agent.trace.summaryActions', { count: actionCount })
        : t('core.agent.trace.summaryMixed', {
            total: toolCalls.length,
            readOnly: readOnlyCount,
            actions: actionCount,
          });

  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <div
        className="min-w-0 w-full max-w-full overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75"
        data-testid="agent-tool-trace"
      >
        <CollapsibleTrigger
          aria-label={summaryLabel}
          className="flex w-full cursor-pointer items-center justify-between gap-2 px-2.5 py-1.5 text-left text-[11.5px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
          data-testid="agent-tool-trace-trigger"
        >
          <span className="flex min-w-0 items-center gap-1.5 truncate font-medium">
            {open ? <ChevronDownIcon className="h-3.5 w-3.5 shrink-0" /> : <ChevronRightIcon className="h-3.5 w-3.5 shrink-0" />}
            <span className="truncate">{summaryLabel}</span>
          </span>
          <span className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]">{totalSec}s</span>
        </CollapsibleTrigger>

        <CollapsiblePanel>
          <div className="flex flex-col gap-1 border-t border-[var(--rh-border-subtle)]/80 px-2 py-1.5">
            {toolCalls.map((call, idx) => {
              const res = toolResults.find((r) => r.toolCallId === call.toolCallId);
              const status = call.status ?? (res ? 'ok' : 'running');
              const sec = ((call.durationMs ?? res?.durationMs ?? 0) / 1000).toFixed(1);
              const safeToolName = stripCjkInMono(call.toolName || 'tool');
              const payloadJson = res?.result ? JSON.stringify(res.result, null, 2) : JSON.stringify(call.args ?? {}, null, 2);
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
              const httpStatusCode =
                typeof resRec?.statusCode === 'number' ? resRec.statusCode : null;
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

              return (
                <div
                  key={rowKey}
                  className="flex flex-col rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-surface)]/80"
                >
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
                    className={`flex w-full items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2 py-1 text-left transition-colors ${
                      hasPayload ? 'cursor-pointer hover:bg-[var(--rh-bg-subtle)]' : 'cursor-default'
                    }`}
                  >
                    <span className="flex min-w-0 items-center gap-1.5">
                      {status === 'ok' ? (
                        <CheckCircle2Icon className="h-3 w-3 shrink-0 text-[var(--rh-success)]" />
                      ) : status === 'error' ? (
                        <AlertCircleIcon className="h-3 w-3 shrink-0 text-[var(--rh-danger)]" />
                      ) : (
                        <Loader2Icon className="h-3 w-3 shrink-0 animate-spin text-[var(--rh-primary)]" />
                      )}
                      <span className="mono truncate text-[11px] font-medium text-[var(--rh-text-primary)]">
                        {safeToolName}
                      </span>
                    </span>
                    <span className="flex shrink-0 items-center gap-1">
                      <Badge
                        variant={status === 'error' ? 'danger' : status === 'ok' ? 'success' : 'neutral'}
                        className="mono px-1.5 py-0 text-[10px]"
                      >
                        {status.toUpperCase()} {sec}s
                      </Badge>
                      {hasPayload && (
                        payloadOpen ? (
                          <ChevronDownIcon className="h-3 w-3 text-[var(--rh-text-muted)]" />
                        ) : (
                          <ChevronRightIcon className="h-3 w-3 text-[var(--rh-text-muted)]" />
                        )
                      )}
                    </span>
                  </button>
                  {promotedFromEphemeral && (
                    <div
                      className="flex flex-wrap items-center justify-between gap-1.5 border-t border-[var(--rh-border-subtle)]/70 px-2 py-1"
                      data-testid="agent-trace-ephemeral-promoted-row"
                    >
                      <Badge variant="success" className="gap-1 text-[10px]">
                        <ShieldCheckIcon className="h-3 w-3" />
                        <span>{t('core.agent.trace.ephemeralPromoted')}</span>
                      </Badge>
                      <span className="mono truncate text-[10.5px] text-[var(--rh-text-secondary)]">
                        {stripCjkInMono(`${sourceEphemeralRef} -> ${rawVaultHandle}`)}
                      </span>
                    </div>
                  )}
                  {createdCredRef && (
                    <div
                      className="flex flex-wrap items-center justify-between gap-1.5 border-t border-[var(--rh-border-subtle)]/70 px-2 py-1"
                      data-testid="agent-trace-vault-created-row"
                    >
                      <Badge variant="success" className="gap-1 text-[10px]">
                        <ShieldCheckIcon className="h-3 w-3" />
                        <span>{t('core.agent.secret.badgeStored')}</span>
                      </Badge>
                      <span className="mono truncate text-[10.5px] text-[var(--rh-text-secondary)]">
                        {stripCjkInMono(createdCredRef)}
                      </span>
                    </div>
                  )}
                  {docFetchedUrl && (
                    <div
                      className="flex flex-wrap items-center justify-between gap-1.5 border-t border-[var(--rh-border-subtle)]/70 px-2 py-1"
                      data-testid="agent-trace-doc-fetch-row"
                    >
                      <Badge variant="primary" className="gap-1 text-[10px]">
                        <FileTextIcon className="h-3 w-3" />
                        <span>{t('core.agent.trace.docFetched')}</span>
                      </Badge>
                      <span className="mono truncate text-[10.5px] text-[var(--rh-text-secondary)]">
                        {stripCjkInMono(
                          docMatchCount > 0 ? `${docFetchedUrl} (${docMatchCount})` : docFetchedUrl,
                        )}
                      </span>
                    </div>
                  )}
                  {registeredConnName && (
                    <div
                      className="flex flex-wrap items-center justify-between gap-1.5 border-t border-[var(--rh-border-subtle)]/70 px-2 py-1"
                      data-testid="agent-trace-connector-reg-row"
                    >
                      <Badge variant="success" className="gap-1 text-[10px]">
                        <PlugIcon className="h-3 w-3" />
                        <span>{t('core.agent.trace.connectorRegistered')}</span>
                      </Badge>
                      <span className="min-w-0 truncate text-[11px] font-medium text-[var(--rh-text-primary)]">
                        {registeredConnName}
                      </span>
                      {registeredConnRef && (
                        <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                          {stripCjkInMono(registeredConnRef)}
                        </span>
                      )}
                    </div>
                  )}
                  {httpStatusCode !== null && (
                    <div
                      className="flex flex-wrap items-center justify-between gap-1.5 border-t border-[var(--rh-border-subtle)]/70 px-2 py-1"
                      data-testid="agent-trace-http-call-row"
                    >
                      <div className="flex items-center gap-1.5">
                        <Badge
                          variant={httpStatusCode >= 200 && httpStatusCode < 300 ? 'success' : 'warning'}
                          className="mono gap-1 text-[10px]"
                        >
                          <GlobeIcon className="h-3 w-3" />
                          <span>
                            {stripCjkInMono(
                              httpMethodStr ? `${httpMethodStr} ${httpStatusCode}` : `HTTP ${httpStatusCode}`,
                            )}
                          </span>
                        </Badge>
                      </div>
                      {interceptedCount > 0 && (
                        <Badge
                          variant="agent"
                          className="gap-1 text-[10px]"
                          data-testid="agent-trace-ephemeral-badge"
                        >
                          <ShieldCheckIcon className="h-3 w-3" />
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
                      className="flex flex-wrap items-center justify-between gap-1.5 border-t border-[var(--rh-border-subtle)]/70 px-2 py-1"
                      data-testid="agent-trace-skill-saved-row"
                    >
                      <Badge variant="primary" className="gap-1 text-[10px]">
                        <BookOpenIcon className="h-3 w-3" />
                        <span>{t('core.agent.trace.skillSaved')}</span>
                      </Badge>
                      <span className="mono truncate text-[10.5px] text-[var(--rh-text-secondary)]">
                        {stripCjkInMono(`skills/${savedSkillSlug}/SKILL.md`)}
                      </span>
                    </div>
                  )}
                  {readSkillSlug && !savedSkillSlug && (
                    <div
                      className="flex flex-wrap items-center justify-between gap-1.5 border-t border-[var(--rh-border-subtle)]/70 px-2 py-1"
                      data-testid="agent-trace-skill-read-row"
                    >
                      <Badge variant="neutral" className="gap-1 text-[10px]">
                        <BookOpenIcon className="h-3 w-3" />
                        <span>{t('core.agent.trace.skillRead')}</span>
                      </Badge>
                      <span className="mono truncate text-[10.5px] text-[var(--rh-text-secondary)]">
                        {stripCjkInMono(`skills/${readSkillSlug}/SKILL.md`)}
                      </span>
                    </div>
                  )}
                  {renamedTitle && (
                    <div
                      className="flex flex-wrap items-center gap-1.5 border-t border-[var(--rh-border-subtle)]/70 px-2 py-1"
                      data-testid="agent-trace-session-renamed-row"
                    >
                      <Badge variant="primary" className="gap-1 text-[10px]">
                        <PencilIcon className="h-3 w-3" />
                        <span>{t('core.agent.trace.renamedTitle')}</span>
                      </Badge>
                      <span className="min-w-0 flex-1 truncate text-[11px] font-medium text-[var(--rh-text-primary)]">
                        {renamedTitle}
                      </span>
                    </div>
                  )}
                  {hasPayload && payloadOpen && (
                    <div className="px-2 pb-1.5">
                      <CodeBlock code={payloadJson} className="max-h-[128px] overflow-y-auto p-1.5 text-[10.5px]" />
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        </CollapsiblePanel>
      </div>
    </Collapsible>
  );
}
