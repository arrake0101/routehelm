import { CheckIcon, CopyIcon, GitBranchIcon, RotateCcwIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useRef, useState } from 'react';
import { Button } from '@/components/ui';
import type { UIMessage } from '@/lib/agent-types';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface MessageActionBarProps {
  message: UIMessage;
  locale: string;
  streaming: boolean;
  isOlderTurn: boolean;
  onCopy: (text: string) => void;
  onRetry: (message: UIMessage) => void;
  onFork: (messageId: string) => void;
}

/**
 * MessageActionBar — restrained assistant message footer with transient Copy feedback,
 * Retry/Fork actions, and strict-ASCII model/latency metadata.
 */
export function MessageActionBar({
  message,
  locale,
  streaming,
  isOlderTurn,
  onCopy,
  onRetry,
  onFork,
}: MessageActionBarProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        clearTimeout(timerRef.current);
      }
    };
  }, []);

  const handleCopy = () => {
    const txt = message.plainText || message.parts.map((p) => p.text ?? '').join('\n');
    onCopy(txt);
    setCopied(true);
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
    }
    timerRef.current = setTimeout(() => {
      setCopied(false);
      timerRef.current = null;
    }, 1500);
  };

  const modelLabel = stripCjkInMono(message.modelId || message.providerId || 'agent');
  const latencyLabel = message.latencyMs ? `${(message.latencyMs / 1000).toFixed(1)}s` : '';

  return (
    <div
      className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 pt-0.5 text-[10.5px] text-[var(--rh-text-muted)]"
      data-testid={`agent-msg-actions-${message.id}`}
    >
      <div
        className={`flex items-center gap-0.5 transition-opacity duration-150 motion-reduce:transition-none ${
          isOlderTurn && !copied
            ? 'opacity-0 group-focus-within:opacity-100 group-hover:opacity-100'
            : 'opacity-85 hover:opacity-100 focus-within:opacity-100'
        }`}
      >
        <Button
          size="xs"
          variant="ghost"
          aria-label={`${t('core.agent.action.copy')} ${message.id}`}
          data-testid={`agent-msg-copy-${message.id}`}
          onClick={handleCopy}
          className={`h-5 gap-1 rounded-[var(--rh-radius-sm)] px-1.5 text-[10.5px] ${
            copied ? 'text-[var(--rh-success)] hover:text-[var(--rh-success)]' : ''
          }`}
        >
          {copied ? (
            <CheckIcon className="h-3 w-3 shrink-0 text-[var(--rh-success)]" />
          ) : (
            <CopyIcon className="h-3 w-3 shrink-0" />
          )}
          <span>{copied ? t('core.agent.action.copied') : t('core.agent.action.copy')}</span>
        </Button>

        <Button
          size="xs"
          variant="ghost"
          disabled={streaming}
          aria-label={`${t('core.agent.action.retry')} ${message.id}`}
          data-testid={`agent-msg-retry-${message.id}`}
          onClick={() => onRetry(message)}
          className="h-5 gap-1 rounded-[var(--rh-radius-sm)] px-1.5 text-[10.5px]"
        >
          <RotateCcwIcon className="h-3 w-3 shrink-0" />
          <span>{t('core.agent.action.retry')}</span>
        </Button>

        <Button
          size="xs"
          variant="ghost"
          disabled={streaming}
          aria-label={`${t('core.agent.action.fork')} ${message.id}`}
          data-testid={`agent-msg-fork-${message.id}`}
          onClick={() => onFork(message.id)}
          className="h-5 gap-1 rounded-[var(--rh-radius-sm)] px-1.5 text-[10.5px]"
        >
          <GitBranchIcon className="h-3 w-3 shrink-0" />
          <span>{t('core.agent.action.fork')}</span>
        </Button>
      </div>

      <span className="flex min-w-0 items-center gap-1 truncate text-[10px] text-[var(--rh-text-muted)]">
        <span className="mono truncate">{modelLabel}</span>
        {latencyLabel && (
          <>
            <span aria-hidden="true">·</span>
            <span className="mono shrink-0">{latencyLabel}</span>
          </>
        )}
      </span>
    </div>
  );
}
