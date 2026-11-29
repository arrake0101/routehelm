import {
  BotIcon,
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  CopyIcon,
  GitBranchIcon,
  RotateCcwIcon,
  SparklesIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useRef, useState } from 'react';
import { Badge, Button, ScrollArea } from '@/components/ui';
import type {
  MultiHostExecMode,
  MultiHostFailPolicy,
  ResolveSecretInputPayload,
  UIMessage,
} from '@/lib/agent-types';
import type { CredentialMeta } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';
import { HitlApprovalCard } from './HitlApprovalCard';
import { InlineVaultInputCard } from './InlineVaultInputCard';
import { MarkdownMessage } from './MarkdownMessage';
import { ToolTraceCollapsible } from './ToolTraceCollapsible';

export interface AgentMessageListProps {
  sessionId?: string;
  messages: UIMessage[];
  credentials?: CredentialMeta[];
  promptSeed?: string;
  streaming: boolean;
  streamError?: string;
  locale: string;
  onCopy: (text: string) => void;
  onRetry: (message: UIMessage) => void;
  onFork: (messageId: string) => void;
  onSelectQuickPrompt?: (prompt: string) => void;
  onResolveSecretInput?: (
    sessionId: string,
    requestId: string,
    payload: ResolveSecretInputPayload,
  ) => Promise<void>;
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
  sessionId,
  messages,
  credentials = [],
  promptSeed,
  streaming,
  streamError,
  locale,
  onCopy,
  onRetry,
  onFork,
  onSelectQuickPrompt,
  onResolveSecretInput,
  onApproveHitl,
  onRejectHitl,
  onRetryHost,
}: AgentMessageListProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [copiedId, setCopiedId] = useState<string>('');
  const [collapsedReasoning, setCollapsedReasoning] = useState<Record<string, boolean>>({});
  const scrollWrapRef = useRef<HTMLDivElement | null>(null);
  const stickToBottomRef = useRef(true);
  const prevSessionIdRef = useRef<string | undefined>(sessionId);
  const prevUserCountRef = useRef(0);

  const handleCopy = (msg: UIMessage) => {
    const txt = msg.plainText || msg.parts.map((p) => p.text ?? '').join('\n');
    onCopy(txt);
    setCopiedId(msg.id);
    setTimeout(() => setCopiedId((cur) => (cur === msg.id ? '' : cur)), 1500);
  };

  // Smart auto-scroll: reset on session switch or new user send; follow deltas only when at bottom
  const lastMsg = messages[messages.length - 1];
  const userMsgCount = messages.reduce((acc, m) => acc + (m.role === 'user' ? 1 : 0), 0);
  const lastSecretFingerprint = lastMsg
    ? lastMsg.parts
        .filter((p) => p.type === 'secret-input-request' && p.secretPrompt)
        .map((p) => `${p.secretPrompt?.requestId}:${p.secretPrompt?.status}`)
        .join(',')
    : '';
  const lastMsgFingerprint = lastMsg
    ? `${lastMsg.id}:${lastMsg.plainText.length}:${lastMsg.parts.length}:${lastSecretFingerprint}`
    : 'empty';

  useEffect(() => {
    if (
      prevSessionIdRef.current !== sessionId ||
      userMsgCount > prevUserCountRef.current ||
      messages.length === 0
    ) {
      stickToBottomRef.current = true;
    }
    prevSessionIdRef.current = sessionId;
    prevUserCountRef.current = userMsgCount;

    if (!stickToBottomRef.current) return;
    const viewport = scrollWrapRef.current?.querySelector<HTMLElement>(
      '[data-slot="scroll-area"] > div',
    );
    if (viewport) {
      viewport.scrollTop = viewport.scrollHeight;
    }
  }, [sessionId, userMsgCount, messages.length, lastMsgFingerprint, streaming]);

  const hasAwaitingSecretInput = Boolean(
    lastMsg?.parts.some(
      (p) => p.type === 'secret-input-request' && p.secretPrompt?.status === 'awaiting_secret_input',
    ),
  );

  const showThinking = (() => {
    if (!streaming || hasAwaitingSecretInput) return false;
    if (!lastMsg || lastMsg.role === 'user') return true;
    const hasStreamedText = lastMsg.parts.some((p) => p.type === 'text' && Boolean(p.text?.trim()));
    const hasApproval = lastMsg.parts.some((p) => p.type === 'approval-request');
    const hasRunningTool = lastMsg.parts.some((p) => p.type === 'tool-call' && p.status === 'running');
    return (!hasStreamedText && !hasApproval) || hasRunningTool;
  })();

  const quickPrompts = [
    t('core.agent.drawer.quickPrompt1'),
    t('core.agent.drawer.quickPrompt2'),
    t('core.agent.drawer.quickPrompt3'),
  ];

  return (
    <div
      ref={scrollWrapRef}
      className="flex min-h-0 flex-1 flex-col overflow-hidden"
      onScrollCapture={(e) => {
        const viewport = scrollWrapRef.current?.querySelector<HTMLElement>(
          '[data-slot="scroll-area"] > div',
        );
        if (!viewport || e.target !== viewport) return;
        const distFromBottom = viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight;
        stickToBottomRef.current = distFromBottom <= 56;
      }}
    >
      <ScrollArea className="flex-1 min-h-0 w-full max-w-full" data-testid="agent-message-scroll">
        <div className="flex w-full max-w-full min-w-0 flex-col gap-3.5 p-3">
          {messages.length === 0 && !promptSeed && (
            <div
              className="flex flex-col gap-3 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 p-3.5"
              data-testid="agent-empty-state"
            >
              <div className="flex flex-col gap-1">
                <div className="flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                  <BotIcon className="h-4 w-4 text-[var(--rh-agent-text)]" />
                  <span>{t('core.agent.drawer.emptyTitle')}</span>
                </div>
                <p className="m-0 text-[12px] leading-relaxed text-[var(--rh-text-secondary)]">
                  {t('core.agent.drawer.emptyDesc')}
                </p>
              </div>

              {onSelectQuickPrompt && (
                <div className="flex flex-col gap-1.5" data-testid="agent-quick-prompts">
                  {quickPrompts.map((qp, idx) => (
                    <button
                      key={idx}
                      type="button"
                      aria-label={qp}
                      data-testid={`agent-quick-prompt-${idx}`}
                      onClick={() => onSelectQuickPrompt(qp)}
                      className="flex w-full cursor-pointer items-center gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-2 text-left text-[11.5px] text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-primary-border)] hover:text-[var(--rh-text-primary)]"
                    >
                      <SparklesIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-agent-text)]" />
                      <span className="min-w-0 flex-1 break-words">{qp}</span>
                    </button>
                  ))}
                </div>
              )}
            </div>
          )}

          {promptSeed && (
            <div
              className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2.5 text-[12px] whitespace-pre-wrap break-words text-[var(--rh-text-primary)]"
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
                  className="flex min-w-0 max-w-full flex-col gap-1.5 rounded-[10px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2.5 text-[12.5px] text-[var(--rh-text-primary)]"
                  style={{ fontFamily: 'var(--rh-font-sans)' }}
                  data-testid={`agent-msg-user-${msg.id}`}
                >
                  <div className="min-w-0 whitespace-pre-wrap break-words leading-[1.55] [overflow-wrap:anywhere]">
                    {msg.plainText}
                  </div>
                  {msg.contextRefs && msg.contextRefs.length > 0 && (
                    <div className="flex flex-wrap gap-1 pt-0.5">
                      {msg.contextRefs.map((ref) => (
                        <Badge
                          key={ref.id}
                          variant="primary"
                          className="max-w-full whitespace-normal break-all text-[10.5px]"
                          style={{ fontFamily: 'var(--rh-font-sans)' }}
                        >
                          @{ref.label}
                        </Badge>
                      ))}
                    </div>
                  )}
                </div>
              );
            }

            const isOlderTurn = idx < messages.length - 1;
            const toolCalls = msg.parts.filter((p) => p.type === 'tool-call');
            const toolResults = msg.parts.filter((p) => p.type === 'tool-result');
            const reasoningParts = msg.parts.filter((p) => p.type === 'reasoning' && p.text);
            const textParts = msg.parts.filter((p) => p.type === 'text' && p.text);
            const approvalParts = msg.parts.filter((p) => p.type === 'approval-request');
            const secretPromptParts = msg.parts.filter(
              (p) => p.type === 'secret-input-request' && p.secretPrompt,
            );
            const progressParts = msg.parts.filter((p) => p.type === 'data-progress');
            const lastProgress = progressParts.length > 0 ? progressParts[progressParts.length - 1] : null;
            const combinedText = textParts.map((tp) => tp.text ?? '').join('');

            const modelLabel = stripCjkInMono(msg.modelId || msg.providerId || 'agent');
            const latencyLabel = msg.latencyMs ? `${(msg.latencyMs / 1000).toFixed(1)}s` : '';

            return (
              <div
                key={msg.id}
                className="group flex min-w-0 max-w-full flex-col gap-2"
                data-testid={`agent-msg-assistant-${msg.id}`}
              >
                {reasoningParts.length > 0 && (() => {
                  const isCollapsed = collapsedReasoning[msg.id] ?? isOlderTurn;
                  return (
                    <div className="min-w-0 max-w-full rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65">
                      <button
                        type="button"
                        aria-expanded={!isCollapsed}
                        onClick={() =>
                          setCollapsedReasoning((prev) => ({
                            ...prev,
                            [msg.id]: !isCollapsed,
                          }))
                        }
                        className="flex w-full cursor-pointer items-center gap-1.5 px-2.5 py-1 text-left text-[11px] font-medium text-[var(--rh-text-muted)] hover:text-[var(--rh-text-secondary)]"
                      >
                        {isCollapsed ? (
                          <ChevronRightIcon className="h-3 w-3 shrink-0" />
                        ) : (
                          <ChevronDownIcon className="h-3 w-3 shrink-0" />
                        )}
                        <span>{t('core.agent.trace.reasoning')}</span>
                      </button>
                      {!isCollapsed && (
                        <div className="border-t border-[var(--rh-border-subtle)]/70 px-2.5 py-1.5 text-[11.5px] whitespace-pre-wrap break-words text-[var(--rh-text-muted)]">
                          {reasoningParts.map((r) => r.text).join('')}
                        </div>
                      )}
                    </div>
                  );
                })()}

                {toolCalls.length > 0 && (
                  <ToolTraceCollapsible
                    toolCalls={toolCalls}
                    toolResults={toolResults}
                    locale={locale}
                    isOlderTurn={isOlderTurn}
                  />
                )}

                {lastProgress && (
                  <div className="flex min-w-0 max-w-full items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1 text-[11px]">
                    <span className="mono min-w-0 flex-1 truncate text-[var(--rh-text-secondary)]">
                      {stripCjkInMono(lastProgress.label || 'progress')}
                    </span>
                    <Badge variant="primary" className="mono shrink-0">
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

                {secretPromptParts.map((sp) =>
                  sp.secretPrompt && onResolveSecretInput ? (
                    <InlineVaultInputCard
                      key={sp.secretPrompt.requestId}
                      prompt={sp.secretPrompt}
                      locale={locale}
                      credentials={credentials}
                      onResolve={onResolveSecretInput}
                    />
                  ) : null,
                )}

                {combinedText && <MarkdownMessage text={combinedText} locale={locale} />}

                <div className="flex flex-wrap items-center justify-between gap-1 text-[10.5px] text-[var(--rh-text-muted)]">
                  <div
                    className={`flex items-center gap-0.5 transition-opacity ${
                      isOlderTurn
                        ? 'opacity-0 group-focus-within:opacity-100 group-hover:opacity-100'
                        : 'opacity-85 hover:opacity-100'
                    }`}
                  >
                    <Button
                      size="xs"
                      variant="ghost"
                      aria-label={`${t('core.agent.action.copy')} ${msg.id}`}
                      data-testid={`agent-msg-copy-${msg.id}`}
                      onClick={() => handleCopy(msg)}
                      className="h-5 px-1.5 text-[10.5px]"
                    >
                      {copiedId === msg.id ? (
                        <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
                      ) : (
                        <CopyIcon className="h-3 w-3" />
                      )}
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
                  <span className="flex min-w-0 items-center gap-1 truncate">
                    <span className="mono truncate">{modelLabel}</span>
                    {latencyLabel && (
                      <>
                        <span aria-hidden="true">·</span>
                        <span className="mono shrink-0">{latencyLabel}</span>
                      </>
                    )}
                  </span>
                </div>
              </div>
            );
          })}

          {hasAwaitingSecretInput && (
            <div
              className="flex items-center gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]/60 px-3 py-1.5 text-[11px] text-[var(--rh-brand-text)]"
              data-testid="agent-awaiting-secret-banner"
            >
              <span>{t('core.agent.secret.waitingBanner')}</span>
            </div>
          )}

          {showThinking && (
            <div
              className="flex items-center gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-3 py-2 text-[11.5px] text-[var(--rh-text-secondary)]"
              data-testid="agent-thinking-indicator"
            >
              <span className="inline-flex items-center gap-1" aria-hidden="true">
                <span className="rh-thinking-dot" />
                <span className="rh-thinking-dot" />
                <span className="rh-thinking-dot" />
              </span>
              <span>{t('core.agent.drawer.thinking')}</span>
            </div>
          )}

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
    </div>
  );
}
