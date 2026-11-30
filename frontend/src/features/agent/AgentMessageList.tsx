import { BotIcon, SparklesIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useRef } from 'react';
import {
  Badge,
  ChatContainerContent,
  ChatContainerRoot,
  ChatContainerScrollAnchor,
  PromptSuggestion,
  PromptSuggestionGroup,
  ScrollButton,
  TextShimmer,
  useChatContainerContext,
} from '@/components/ui';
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
import { MessageActionBar } from './MessageActionBar';
import { ThinkingBar } from './ThinkingBar';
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

function ChatScrollSynchronizer({
  sessionId,
  userMsgCount,
  messageCount,
  lastMsgFingerprint,
  streaming,
}: {
  sessionId?: string;
  userMsgCount: number;
  messageCount: number;
  lastMsgFingerprint: string;
  streaming: boolean;
}): null {
  const { isAtBottom, escapedFromLock, scrollToBottom } = useChatContainerContext();
  const prevSessionIdRef = useRef<string | undefined>(sessionId);
  const prevUserCountRef = useRef<number>(userMsgCount);

  useEffect(() => {
    const switchedSession = prevSessionIdRef.current !== sessionId;
    const sentNewUserPrompt = userMsgCount > prevUserCountRef.current;
    prevSessionIdRef.current = sessionId;
    prevUserCountRef.current = userMsgCount;

    if (switchedSession || sentNewUserPrompt || messageCount === 0) {
      void scrollToBottom('instant');
      return;
    }

    // In environments without ResizeObserver (e.g. jsdom), keep sticking when not escaped
    if (
      typeof globalThis.ResizeObserver === 'undefined' &&
      isAtBottom &&
      !escapedFromLock
    ) {
      void scrollToBottom('instant');
    }
  }, [
    sessionId,
    userMsgCount,
    messageCount,
    lastMsgFingerprint,
    streaming,
    isAtBottom,
    escapedFromLock,
    scrollToBottom,
  ]);

  return null;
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
    const toolResultIds = new Set(
      lastMsg.parts
        .filter((p) => p.type === 'tool-result' && p.toolCallId)
        .map((p) => p.toolCallId as string),
    );
    const hasRunningTool = lastMsg.parts.some(
      (p) =>
        p.type === 'tool-call' &&
        p.status !== 'ok' &&
        p.status !== 'error' &&
        !(p.toolCallId && toolResultIds.has(p.toolCallId)),
    );
    const hasReasoning = lastMsg.parts.some(
      (p) => p.type === 'reasoning' && Boolean(p.text?.trim()),
    );
    const hasToolCalls = lastMsg.parts.some((p) => p.type === 'tool-call');
    const thinkingBarActive = hasReasoning && !hasStreamedText && !hasToolCalls;
    return !hasStreamedText && !hasApproval && !hasRunningTool && !thinkingBarActive;
  })();

  const quickPrompts = [
    t('core.agent.drawer.quickPrompt1'),
    t('core.agent.drawer.quickPrompt2'),
    t('core.agent.drawer.quickPrompt3'),
  ];

  return (
    <ChatContainerRoot className="flex min-h-0 flex-1 flex-col overflow-hidden">
      <ChatScrollSynchronizer
        sessionId={sessionId}
        userMsgCount={userMsgCount}
        messageCount={messages.length}
        lastMsgFingerprint={lastMsgFingerprint}
        streaming={streaming}
      />

      <ChatContainerContent
        viewportTestId="agent-message-scroll"
        className="gap-3.5 p-3"
      >
        {messages.length === 0 && !promptSeed && (
          <div
            className="flex flex-col gap-3 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 p-3.5"
            data-testid="agent-empty-state"
          >
            <div className="flex flex-col gap-1">
              <div className="flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                <BotIcon className="h-4 w-4 text-[var(--rh-agent-text)]" aria-hidden="true" />
                <span>{t('core.agent.drawer.emptyTitle')}</span>
              </div>
              <p className="m-0 text-[12px] leading-relaxed text-[var(--rh-text-secondary)]">
                {t('core.agent.drawer.emptyDesc')}
              </p>
            </div>

            {onSelectQuickPrompt && (
              <PromptSuggestionGroup data-testid="agent-quick-prompts">
                {quickPrompts.map((qp, idx) => (
                  <PromptSuggestion
                    key={idx}
                    variant="card"
                    size="md"
                    icon={<SparklesIcon className="h-3.5 w-3.5" />}
                    aria-label={qp}
                    data-testid={`agent-quick-prompt-${idx}`}
                    onClick={() => onSelectQuickPrompt(qp)}
                  >
                    {qp}
                  </PromptSuggestion>
                ))}
              </PromptSuggestionGroup>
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
          const isTurnStreaming = streaming && !isOlderTurn;
          const toolCalls = msg.parts.filter((p) => p.type === 'tool-call');
          const toolResults = msg.parts.filter((p) => p.type === 'tool-result');
          const reasoningParts = msg.parts.filter((p) => p.type === 'reasoning' && p.text);
          const textParts = msg.parts.filter((p) => p.type === 'text' && p.text);
          const approvalParts = msg.parts.filter((p) => p.type === 'approval-request');
          const secretPromptParts = msg.parts.filter(
            (p) => p.type === 'secret-input-request' && p.secretPrompt,
          );
          const progressParts = msg.parts.filter((p) => p.type === 'data-progress');
          const lastProgress =
            progressParts.length > 0 ? progressParts[progressParts.length - 1] : null;
          const combinedText = textParts.map((tp) => tp.text ?? '').join('');
          const combinedReasoning = reasoningParts.map((r) => r.text ?? '').join('');

          return (
            <div
              key={msg.id}
              className="group flex min-w-0 max-w-full flex-col gap-2"
              data-testid={`agent-msg-assistant-${msg.id}`}
            >
              {combinedReasoning && (
                <ThinkingBar
                  messageId={msg.id}
                  reasoningText={combinedReasoning}
                  locale={locale}
                  isStreaming={isTurnStreaming && !combinedText && toolCalls.length === 0}
                />
              )}

              {toolCalls.length > 0 && (
                <ToolTraceCollapsible
                  toolCalls={toolCalls}
                  toolResults={toolResults}
                  locale={locale}
                  isOlderTurn={isOlderTurn}
                  isStreaming={isTurnStreaming}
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

              {combinedText && (
                <MarkdownMessage
                  text={combinedText}
                  locale={locale}
                  isStreaming={isTurnStreaming}
                />
              )}

              <MessageActionBar
                message={msg}
                locale={locale}
                streaming={streaming}
                isOlderTurn={isOlderTurn}
                onCopy={onCopy}
                onRetry={onRetry}
                onFork={onFork}
              />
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
            <TextShimmer active={true} className="font-medium">
              {t('core.agent.drawer.thinking')}
            </TextShimmer>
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

        <ChatContainerScrollAnchor />
      </ChatContainerContent>

      <ScrollButton
        label={t('core.agent.scrollToBottom')}
        aria-label={t('core.agent.scrollToBottom')}
        data-testid="agent-scroll-to-bottom-btn"
      />
    </ChatContainerRoot>
  );
}
