import { ChevronDownIcon, ChevronRightIcon, CheckCircle2Icon, AlertCircleIcon, Loader2Icon } from 'lucide-react';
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

  const t = (k: string) => translate(locale, k);
  const totalMs = toolCalls.reduce((acc, p) => acc + (p.durationMs ?? 0), 0);
  const totalSec = (totalMs / 1000).toFixed(1);

  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <div
        className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75"
        data-testid="agent-tool-trace"
      >
        <CollapsibleTrigger
          aria-label={`${t('core.agent.trace.summaryPrefix')} ${toolCalls.length} ${t('core.agent.trace.summarySuffix')}`}
          className="flex w-full cursor-pointer items-center justify-between gap-2 px-2.5 py-1.5 text-left text-[11.5px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
          data-testid="agent-tool-trace-trigger"
        >
          <span className="flex min-w-0 items-center gap-1.5 truncate font-medium">
            {open ? <ChevronDownIcon className="h-3.5 w-3.5 shrink-0" /> : <ChevronRightIcon className="h-3.5 w-3.5 shrink-0" />}
            <span className="truncate">
              {t('core.agent.trace.summaryPrefix')} {toolCalls.length} {t('core.agent.trace.summarySuffix')}
            </span>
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
