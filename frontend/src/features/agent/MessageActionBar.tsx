import {
  CheckIcon,
  CopyIcon,
  CornerUpLeftIcon,
  GitBranchIcon,
  RefreshCwIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useRef, useState } from 'react';
import { Button, MessageAction, MessageActions } from '@/components/ui';
import type { UIMessage } from '@/lib/agent-types';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface MessageActionBarProps {
  message: UIMessage;
  locale: string;
  streaming: boolean;
  isOlderTurn: boolean;
  showRegenerate?: boolean;
  onCopy: (text: string) => void;
  onRegenerate?: (message: UIMessage) => void;
  onRewind: (message: UIMessage) => void;
  onFork: (messageId: string) => void;
}

export function MessageActionBar({
  message,
  locale,
  streaming,
  isOlderTurn,
  showRegenerate = false,
  onCopy,
  onRegenerate,
  onRewind,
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
      <MessageActions
        className={`transition-opacity duration-150 motion-reduce:transition-none ${
          isOlderTurn && !copied
            ? 'opacity-0 group-focus-within:opacity-100 group-hover:opacity-100'
            : 'opacity-85 hover:opacity-100 focus-within:opacity-100'
        }`}
      >
        <MessageAction
          tooltip={copied ? t('core.agent.action.copied') : t('core.agent.action.copyTooltip')}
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
        </MessageAction>

        {showRegenerate && onRegenerate && (
          <MessageAction tooltip={t('agent.msg.regenerate')}>
            <Button
              size="xs"
              variant="ghost"
              disabled={streaming}
              aria-label={`${t('agent.msg.regenerate')} ${message.id}`}
              data-testid={`agent-msg-regenerate-${message.id}`}
              onClick={() => onRegenerate(message)}
              className="h-5 gap-1 rounded-[var(--rh-radius-sm)] px-1.5 text-[10.5px]"
            >
              <RefreshCwIcon className="h-3 w-3 shrink-0" />
              <span>{t('agent.msg.regenerate')}</span>
            </Button>
          </MessageAction>
        )}

        <MessageAction tooltip={t('core.agent.action.rewindTooltip')}>
          <Button
            size="xs"
            variant="ghost"
            disabled={streaming}
            aria-label={`${t('core.agent.action.rewind')} ${message.id}`}
            data-testid={`agent-msg-rewind-${message.id}`}
            onClick={() => onRewind(message)}
            className="h-5 gap-1 rounded-[var(--rh-radius-sm)] px-1.5 text-[10.5px]"
          >
            <CornerUpLeftIcon className="h-3 w-3 shrink-0" />
            <span>{t('core.agent.action.rewind')}</span>
          </Button>
        </MessageAction>

        <MessageAction tooltip={t('core.agent.action.forkTooltip')}>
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
        </MessageAction>
      </MessageActions>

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
