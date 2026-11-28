import { BotIcon, CheckIcon, CopyIcon, GitBranchIcon, RotateCcwIcon } from 'lucide-react';
import type * as React from 'react';
import { useState } from 'react';
import { Badge, Button, ScrollArea } from '@/components/ui';
import type { MultiHostExecMode, MultiHostFailPolicy, UIMessage } from '@/lib/agent-types';
import { stripCjkInMono, translate } from '@/lib/i18n';
import { HitlApprovalCard } from './HitlApprovalCard';
import { ToolTraceCollapsible } from './ToolTraceCollapsible';

export interface AgentMessageListProps {
  messages: UIMessage[];
  promptSeed?: string;
  streaming: boolean;
  streamError?: string;
  locale: string;
  onCopy: (text: string) => void;
  onRetry: (message: UIMessage) => void;
  onFork: (messageId: string) => void;
  onApproveHitl: (
    approvalId: string,
    editedCommand?: string,
    mode?: MultiHostExecMode,
    failPolicy?: MultiHostFailPolicy,
  ) => Promise<void>;
  onRejectHitl: (approvalId: string) => Promise<void>;
  onRetryHost: (approvalId: string, hostId: string) => Promise<void>;
}

export function AgentMessageList({
  messages,
  promptSeed,
  streaming,
  streamError,
  locale,
  onCopy,
  onRetry,
  onFork,
  onApproveHitl,
  onRejectHitl,
  onRetryHost,
}: AgentMessageListProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [copiedId, setCopiedId] = useState<string>('');

  const handleCopy = (msg: UIMessage) => {
    const txt = msg.plainText || msg.parts.map((p) => p.text ?? '').join('\n');
    onCopy(txt);
    setCopiedId(msg.id);
    setTimeout(() => setCopiedId((cur) => (cur === msg.id ? '' : cur)), 1500);
  };

  return (
    <ScrollArea className="flex-1 min-h-0" data-testid="agent-message-scroll">
      <div className="flex flex-col gap-3 p-3">
        {messages.length === 0 && !promptSeed && (
          <div
            className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-3"
            data-testid="agent-empty-state"
          >
            <div className="flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
              <BotIcon className="h-4 w-4 text-[var(--rh-agent-text)]" />
              <span>{t('core.agent.drawer.emptyTitle')}</span>
            </div>
            <p className="m-0 text-[12px] text-[var(--rh-text-secondary)]">
              {t('core.agent.drawer.emptyDesc')}
            </p>
          </div>
        )}

        {promptSeed && (
          <div
            className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-2.5 text-[12px] whitespace-pre-wrap break-words text-[var(--rh-text-primary)]"
            style={{ fontFamily: 'var(--rh-font-sans)' }}
            data-testid="agent-prompt-seed-card"
          >
            {promptSeed}
          </div>
        )}

        {messages.map((msg, idx) => {
          if (msg.role === 'user') {
            return (
              <div
                key={msg.id}
                className="ml-auto flex max-w-[90%] flex-col gap-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] px-2.5 py-2 text-[12.5px] text-[var(--rh-text-primary)]"
                style={{ fontFamily: 'var(--rh-font-sans)' }}
                data-testid={`agent-msg-user-${msg.id}`}
              >
                {msg.contextRefs && msg.contextRefs.length > 0 && (
                  <div className="flex flex-wrap gap-1">
                    {msg.contextRefs.map((ref) => (
                      <Badge
                        key={ref.id}
                        variant="neutral"
                        className="text-[10.5px]"
                        style={{ fontFamily: 'var(--rh-font-sans)' }}
                      >
                        @{ref.label}
                      </Badge>
                    ))}
                  </div>
                )}
                <div className="whitespace-pre-wrap break-all">{msg.plainText}</div>
              </div>
            );
          }

          const isOlderTurn = idx < messages.length - 1;
          const toolCalls = msg.parts.filter((p) => p.type === 'tool-call');
          const toolResults = msg.parts.filter((p) => p.type === 'tool-result');
          const reasoningParts = msg.parts.filter((p) => p.type === 'reasoning' && p.text);
          const textParts = msg.parts.filter((p) => p.type === 'text' && p.text);
          const approvalParts = msg.parts.filter((p) => p.type === 'approval-request');
          const progressParts = msg.parts.filter((p) => p.type === 'data-progress');
          const lastProgress = progressParts.length > 0 ? progressParts[progressParts.length - 1] : null;

          const modelMeta = stripCjkInMono(
            [msg.modelId || msg.providerId || 'agent', msg.latencyMs ? `${(msg.latencyMs / 1000).toFixed(1)}s` : '']
              .filter(Boolean)
              .join(' | '),
          );

          return (
            <div
              key={msg.id}
              className="flex flex-col gap-2"
              data-testid={`agent-msg-assistant-${msg.id}`}
            >
              {reasoningParts.length > 0 && (
                <div className="rounded-[var(--rh-radius-sm)] border-l-2 border-[var(--rh-agent-border)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11.5px] text-[var(--rh-text-muted)] whitespace-pre-wrap break-words">
                  {reasoningParts.map((r) => r.text).join('')}
                </div>
              )}

              {toolCalls.length > 0 && (
                <ToolTraceCollapsible
                  toolCalls={toolCalls}
                  toolResults={toolResults}
                  locale={locale}
                  isOlderTurn={isOlderTurn}
                />
              )}

              {lastProgress && (
                <div className="flex items-center justify-between rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-1 text-[11px]">
                  <span className="mono text-[var(--rh-text-secondary)]">
                    {stripCjkInMono(lastProgress.label || 'progress')}
                  </span>
                  <Badge variant="primary" className="mono">
                    {lastProgress.completed ?? 0}/{lastProgress.total ?? 0}
                  </Badge>
                </div>
              )}

              {approvalParts.map((ap) => (
                <HitlApprovalCard
                  key={ap.approvalId}
                  part={ap}
                  locale={locale}
                  onApprove={onApproveHitl}
                  onReject={onRejectHitl}
                  onRetryHost={onRetryHost}
                />
              ))}

              {textParts.length > 0 && (
                <div
                  className="text-[12.5px] leading-[1.55] text-[var(--rh-text-primary)] whitespace-pre-wrap break-all"
                  style={{ fontFamily: 'var(--rh-font-sans)' }}
                >
                  {textParts.map((tp) => tp.text).join('')}
                </div>
              )}

              <div className="flex flex-wrap items-center justify-between gap-1 text-[10.5px] text-[var(--rh-text-muted)]">
                <span className="mono truncate">{modelMeta}</span>
                <div className="flex items-center gap-0.5">
                  <Button
                    size="xs"
                    variant="ghost"
                    aria-label={`${t('core.agent.action.copy')} ${msg.id}`}
                    data-testid={`agent-msg-copy-${msg.id}`}
                    onClick={() => handleCopy(msg)}
                    className="h-5 px-1.5 text-[10.5px]"
                  >
                    {copiedId === msg.id ? <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" /> : <CopyIcon className="h-3 w-3" />}
                    {copiedId === msg.id ? t('core.agent.action.copied') : t('core.agent.action.copy')}
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    disabled={streaming}
                    aria-label={`${t('core.agent.action.retry')} ${msg.id}`}
                    data-testid={`agent-msg-retry-${msg.id}`}
                    onClick={() => onRetry(msg)}
                    className="h-5 px-1.5 text-[10.5px]"
                  >
                    <RotateCcwIcon className="h-3 w-3" />
                    {t('core.agent.action.retry')}
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    disabled={streaming}
                    aria-label={`${t('core.agent.action.fork')} ${msg.id}`}
                    data-testid={`agent-msg-fork-${msg.id}`}
                    onClick={() => onFork(msg.id)}
                    className="h-5 px-1.5 text-[10.5px]"
                  >
                    <GitBranchIcon className="h-3 w-3" />
                    {t('core.agent.action.fork')}
                  </Button>
                </div>
              </div>
            </div>
          );
        })}

        {streamError && (
          <div
            role="alert"
            data-testid="agent-stream-error"
            className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] px-2.5 py-2 text-[11.5px] text-[var(--rh-danger)]"
          >
            <span className="min-w-0 break-words">{streamError}</span>
          </div>
        )}
      </div>
    </ScrollArea>
  );
}
