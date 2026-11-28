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
        className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]"
        data-testid="agent-tool-trace"
      >
        <CollapsibleTrigger
          aria-label={`${t('core.agent.trace.summaryPrefix')} ${toolCalls.length} ${t('core.agent.trace.summarySuffix')}`}
          className="flex w-full items-center justify-between gap-2 px-2.5 py-1.5 text-left text-[11.5px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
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
          <div className="flex flex-col gap-1.5 border-t border-[var(--rh-border-subtle)] p-2">
            {toolCalls.map((call, idx) => {
              const res = toolResults.find((r) => r.toolCallId === call.toolCallId);
              const status = call.status ?? (res ? 'ok' : 'running');
              const sec = ((call.durationMs ?? res?.durationMs ?? 0) / 1000).toFixed(1);
              const safeToolName = stripCjkInMono(call.toolName || 'tool');
              const payloadJson = res?.result ? JSON.stringify(res.result, null, 2) : JSON.stringify(call.args ?? {}, null, 2);

              return (
                <div
                  key={call.toolCallId || idx}
                  className="flex flex-col gap-1 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-1.5"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="mono truncate text-[11px] font-medium text-[var(--rh-text-primary)]">
                      {safeToolName}
                    </span>
                    <div className="flex shrink-0 items-center gap-1.5">
                      <Badge
                        variant={status === 'error' ? 'danger' : status === 'ok' ? 'success' : 'neutral'}
                        className="mono"
                      >
                        {status === 'ok' ? (
                          <CheckCircle2Icon className="h-2.5 w-2.5" />
                        ) : status === 'error' ? (
                          <AlertCircleIcon className="h-2.5 w-2.5" />
                        ) : (
                          <Loader2Icon className="h-2.5 w-2.5 animate-spin" />
                        )}
                        {status.toUpperCase()} {sec}s
                      </Badge>
                    </div>
                  </div>
                  {payloadJson && payloadJson !== '{}' && (
                    <CodeBlock code={payloadJson} className="max-h-[120px] overflow-y-auto p-1.5 text-[10.5px]" />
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
