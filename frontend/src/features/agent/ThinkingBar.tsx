import { BrainCircuitIcon, ChevronDownIcon, ChevronRightIcon } from 'lucide-react';
import type * as React from 'react';
import { memo, useEffect, useRef, useState } from 'react';
import {
  Collapsible,
  CollapsiblePanel,
  CollapsibleTrigger,
  TextShimmer,
  cn,
} from '@/components/ui';
import { translate } from '@/lib/i18n';

export interface ThinkingBarProps {
  /** Message ID for deterministic test IDs (`agent-reasoning-<id>`, `agent-reasoning-toggle-<id>`, `agent-reasoning-body-<id>`) */
  messageId: string;
  /** Combined reasoning / thought process content */
  reasoningText: string;
  /** Active UI locale */
  locale: string;
  /** True while reasoning is actively streaming (renders pulsing accent dot + TextShimmer + 0.1s live timer; ALWAYS defaults collapsed) */
  isStreaming?: boolean;
  /** Optional explicit reasoning duration in milliseconds */
  durationMs?: number;
  /** Optional outer container className */
  className?: string;
}

/**
 * Collapsible Agent Reasoning bar (`思考过程` / `Reasoning`).
 *
 * Wave 12 UX contract:
 * - ALWAYS defaults collapsed (`open = false`) during streaming, after completion, and on historical messages.
 * - Distinct active state while streaming: pulsing accent dot + `TextShimmer` (`正在思考... 1.4s`).
 * - Quiet settled state once finished: muted static `思考过程` / `Reasoning` (no pulse, no shimmer).
 * - Respects manual user expand/collapse toggles cleanly and lazy-mounts body only when open.
 */
export const ThinkingBar = memo(function ThinkingBar({
  messageId,
  reasoningText,
  locale,
  isStreaming = false,
  durationMs,
  className,
}: ThinkingBarProps): React.ReactElement | null {
  const [open, setOpen] = useState<boolean>(false);
  const [liveElapsedMs, setLiveElapsedMs] = useState<number>(0);
  const startedAtRef = useRef<number | null>(null);
  const prevMessageIdRef = useRef<string>(messageId);

  useEffect(() => {
    if (prevMessageIdRef.current !== messageId) {
      prevMessageIdRef.current = messageId;
      setOpen(false);
      setLiveElapsedMs(0);
      startedAtRef.current = null;
    }
  }, [messageId]);

  useEffect(() => {
    if (!isStreaming || typeof durationMs === 'number') {
      return;
    }
    if (startedAtRef.current === null) {
      startedAtRef.current = Date.now();
    }
    const timer = window.setInterval(() => {
      if (startedAtRef.current === null) return;
      const elapsed = Date.now() - startedAtRef.current;
      if (elapsed >= 100) {
        setLiveElapsedMs(elapsed);
      }
    }, 200);
    return () => {
      window.clearInterval(timer);
    };
  }, [isStreaming, durationMs]);

  const hasReasoningText = reasoningText.trim().length > 0;
  if (!hasReasoningText && !isStreaming) {
    return null;
  }

  const label = isStreaming
    ? translate(locale, 'core.agent.thinking.active')
    : translate(locale, 'core.agent.trace.reasoning');

  const elapsedLabel =
    typeof durationMs === 'number' && durationMs > 0
      ? `${(durationMs / 1000).toFixed(1)}s`
      : liveElapsedMs >= 100
        ? `${(liveElapsedMs / 1000).toFixed(1)}s`
        : '';

  return (
    <Collapsible
      open={hasReasoningText ? open : false}
      onOpenChange={(next) => hasReasoningText && setOpen(next)}
    >
      <div
        className={cn(
          'min-w-0 w-full max-w-full overflow-hidden rounded-[var(--rh-radius-md)] border transition-colors',
          isStreaming
            ? 'border-[var(--rh-agent-border)]/85 bg-[var(--rh-agent-soft)]/35'
            : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55',
          className,
        )}
        data-testid={`agent-reasoning-${messageId}`}
        data-streaming={isStreaming ? 'true' : 'false'}
      >
        <CollapsibleTrigger
          aria-label={label}
          disabled={!hasReasoningText}
          data-testid={`agent-reasoning-toggle-${messageId}`}
          className={cn(
            'flex w-full min-w-0 items-center justify-between gap-2 px-2.5 py-1.5 text-left text-[11.5px] transition-colors',
            isStreaming
              ? 'text-[var(--rh-text-primary)]'
              : 'text-[var(--rh-text-muted)]',
            hasReasoningText ? 'cursor-pointer hover:text-[var(--rh-text-primary)]' : 'cursor-default',
          )}
        >
          <span className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden">
            {isStreaming && (
              <span
                data-testid={`agent-reasoning-active-dot-${messageId}`}
                className="h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--rh-agent)] animate-pulse motion-reduce:animate-none"
                aria-hidden="true"
              />
            )}
            <BrainCircuitIcon
              className={cn(
                'h-3.5 w-3.5 shrink-0',
                isStreaming ? 'text-[var(--rh-agent-text)]' : 'text-[var(--rh-text-muted)]',
              )}
              aria-hidden="true"
            />
            {isStreaming ? (
              <TextShimmer active={true} className="truncate font-medium">
                {label}
              </TextShimmer>
            ) : (
              <span className="truncate font-medium text-[var(--rh-text-muted)]">{label}</span>
            )}
          </span>
          <span className="flex shrink-0 items-center gap-1.5">
            {elapsedLabel && (
              <span
                className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]"
                data-testid={`agent-reasoning-elapsed-${messageId}`}
              >
                {elapsedLabel}
              </span>
            )}
            {hasReasoningText &&
              (open ? (
                <ChevronDownIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
              ) : (
                <ChevronRightIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
              ))}
          </span>
        </CollapsibleTrigger>

        <CollapsiblePanel>
          {open && hasReasoningText && (
            <div
              className="min-w-0 max-w-full border-t border-[var(--rh-border-subtle)]/70 px-2.5 py-2"
              data-testid={`agent-reasoning-body-${messageId}`}
            >
              <div className="max-h-[220px] min-w-0 overflow-y-auto border-l-2 border-[var(--rh-agent-border)]/55 pl-2.5 text-[11.5px] leading-[1.55] whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-[var(--rh-text-muted)]">
                {reasoningText}
              </div>
            </div>
          )}
        </CollapsiblePanel>
      </div>
    </Collapsible>
  );
});
