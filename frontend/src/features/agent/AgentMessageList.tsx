import { BotIcon, CornerUpLeftIcon, SparklesIcon } from 'lucide-react';
import type * as React from 'react';
import {
  createContext,
  memo,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import {
  Badge,
  Button,
  ChatContainerContent,
  ChatContainerRoot,
  ChatContainerScrollAnchor,
  Loader,
  Message,
  MessageAction,
  MessageContent,
  type MessageTurnStatus,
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
  UIMessagePart,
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
  onRewind?: (message: UIMessage) => void;
  /** @deprecated Legacy alias preserved for backward compatibility in isolated tests */
  onRetry?: (message: UIMessage) => void;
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

const EMPTY_CREDENTIALS: CredentialMeta[] = [];

interface StreamingFlagStore {
  subscribe: (listener: () => void) => () => void;
  getSnapshot: () => boolean;
}

const DEFAULT_STREAMING_STORE: StreamingFlagStore = {
  subscribe: () => () => {},
  getSnapshot: () => false,
};

const AnyStreamingStoreContext = createContext<StreamingFlagStore>(DEFAULT_STREAMING_STORE);

function useAnyStreamingFlag(): boolean {
  const store = useContext(AnyStreamingStoreContext);
  return useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot);
}

const UserRewindLeafButton = memo(function UserRewindLeafButton({
  msg,
  locale,
  onRewind,
}: {
  msg: UIMessage;
  locale: string;
  onRewind: (message: UIMessage) => void;
}): React.ReactElement {
  const isAnyStreaming = useAnyStreamingFlag();
  const tUser = (k: string) => translate(locale, k);
  return (
    <MessageAction
      tooltip={tUser('core.agent.action.rewindTooltip')}
      className="shrink-0 opacity-0 transition-opacity duration-150 group-focus-within:opacity-100 group-hover:opacity-100 motion-reduce:transition-none"
    >
      <Button
        size="icon"
        variant="ghost"
        disabled={isAnyStreaming}
        aria-label={`${tUser('core.agent.action.rewind')} ${msg.id}`}
        data-testid={`agent-user-rewind-${msg.id}`}
        onClick={() => onRewind(msg)}
        className="h-5 w-5 rounded-[var(--rh-radius-sm)] text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
      >
        <CornerUpLeftIcon className="h-3 w-3" />
      </Button>
    </MessageAction>
  );
});

const StreamingAwareMessageActionBar = memo(function StreamingAwareMessageActionBar({
  message,
  locale,
  isOlderTurn,
  onCopy,
  onRewind,
  onFork,
}: {
  message: UIMessage;
  locale: string;
  isOlderTurn: boolean;
  onCopy: (text: string) => void;
  onRewind: (message: UIMessage) => void;
  onFork: (messageId: string) => void;
}): React.ReactElement {
  const isAnyStreaming = useAnyStreamingFlag();
  return (
    <MessageActionBar
      message={message}
      locale={locale}
      streaming={isAnyStreaming}
      isOlderTurn={isOlderTurn}
      onCopy={onCopy}
      onRewind={onRewind}
      onFork={onFork}
    />
  );
});

function useLiveElapsedLabel(active: boolean): string {
  const [elapsedMs, setElapsedMs] = useState(0);
  const startedAtRef = useRef<number | null>(null);

  useEffect(() => {
    if (!active) {
      startedAtRef.current = null;
      setElapsedMs(0);
      return;
    }
    const start = Date.now();
    startedAtRef.current = start;
    setElapsedMs(0);
    const id = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return;
      if (startedAtRef.current === null) return;
      setElapsedMs(Math.max(0, Date.now() - startedAtRef.current));
    }, 500);
    return () => {
      window.clearInterval(id);
    };
  }, [active]);

  return `${(elapsedMs / 1000).toFixed(1)}s`;
}

function hasActiveRunningTool(parts: UIMessagePart[]): boolean {
  const resultIds = new Set<string>();
  for (const p of parts) {
    if (p.type === 'tool-result' && p.toolCallId) {
      resultIds.add(p.toolCallId);
    }
  }
  return parts.some(
    (p) =>
      p.type === 'tool-call' &&
      p.status !== 'ok' &&
      p.status !== 'error' &&
      !(p.toolCallId && resultIds.has(p.toolCallId)),
  );
}

export function resolveAssistantTurnStatus(
  msg: UIMessage,
  isTurnStreaming: boolean,
): MessageTurnStatus {
  if (!isTurnStreaming) return 'completed';
  if (hasActiveRunningTool(msg.parts)) return 'tool-calling';
  for (let i = msg.parts.length - 1; i >= 0; i -= 1) {
    const p = msg.parts[i];
    if (p.type === 'text' && Boolean(p.text?.trim())) {
      return 'streaming';
    }
    if (p.type === 'reasoning' && Boolean(p.text?.trim())) {
      return 'thinking';
    }
    if (p.type === 'tool-result' || p.type === 'tool-call') {
      return 'waiting';
    }
  }
  return 'waiting';
}

const WaitingModelRow = memo(function WaitingModelRow({
  locale,
  standalone,
}: {
  locale: string;
  standalone?: boolean;
}): React.ReactElement {
  const elapsed = useLiveElapsedLabel(true);
  const label = translate(locale, 'core.agent.state.waiting');

  const inner = (
    <div
      className="flex min-w-0 max-w-full items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-agent-border)]/70 bg-[var(--rh-agent-soft)]/35 px-3 py-2 text-[11.5px] text-[var(--rh-text-secondary)]"
      data-testid="agent-waiting-indicator"
    >
      <span className="flex min-w-0 items-center gap-2">
        <Loader variant="typing" size="md" />
        <TextShimmer active={true} className="truncate font-medium">
          {label}
        </TextShimmer>
      </span>
      <span
        className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]"
        data-testid="agent-waiting-elapsed"
      >
        {elapsed}
      </span>
    </div>
  );

  if (!standalone) return inner;

  return (
    <Message
      role="assistant"
      status="waiting"
      data-testid="agent-msg-waiting-turn"
    >
      {inner}
    </Message>
  );
});

const StreamingAnswerFooter = memo(function StreamingAnswerFooter({
  locale,
}: {
  locale: string;
}): React.ReactElement {
  const elapsed = useLiveElapsedLabel(true);
  const label = translate(locale, 'core.agent.state.streaming');

  return (
    <div
      className="flex min-w-0 max-w-full items-center justify-between gap-2 pt-0.5 text-[10.5px] text-[var(--rh-text-muted)]"
      data-testid="agent-streaming-footer"
    >
      <span className="flex min-w-0 items-center gap-1.5">
        <Loader variant="dots" size="sm" />
        <TextShimmer active={true} className="truncate text-[11px] font-medium">
          {label}
        </TextShimmer>
      </span>
      <span
        className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]"
        data-testid="agent-streaming-elapsed"
      >
        {elapsed}
      </span>
    </div>
  );
});

export interface MessageItemProps {
  msg: UIMessage;
  isOlderTurn: boolean;
  isTurnStreaming: boolean;
  locale: string;
  credentials: CredentialMeta[];
  hasSecretResolver: boolean;
  onCopy: (text: string) => void;
  onRewind: (message: UIMessage) => void;
  onFork: (messageId: string) => void;
  onResolveSecretInput: (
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

function MessageItemImpl({
  msg,
  isOlderTurn,
  isTurnStreaming,
  locale,
  credentials,
  hasSecretResolver,
  onCopy,
  onRewind,
  onFork,
  onResolveSecretInput,
  onApproveHitl,
  onRejectHitl,
  onRetryHost,
}: MessageItemProps): React.ReactElement {
  const derived = useMemo(() => {
    if (msg.role === 'user') return null;
    const toolCalls: UIMessagePart[] = [];
    const toolResults: UIMessagePart[] = [];
    const reasoningChunks: string[] = [];
    const textChunks: string[] = [];
    const approvalParts: UIMessagePart[] = [];
    const secretPromptParts: UIMessagePart[] = [];
    let lastProgress: UIMessagePart | null = null;

    const parts = Array.isArray(msg.parts) ? msg.parts : [];
    for (const p of parts) {
      switch (p.type) {
        case 'tool-call':
          toolCalls.push(p);
          break;
        case 'tool-result':
          toolResults.push(p);
          break;
        case 'reasoning':
          if (p.text) reasoningChunks.push(p.text);
          break;
        case 'text':
          if (p.text) textChunks.push(p.text);
          break;
        case 'approval-request':
          approvalParts.push(p);
          break;
        case 'secret-input-request':
          if (p.secretPrompt) secretPromptParts.push(p);
          break;
        case 'data-progress':
          lastProgress = p;
          break;
        default:
          break;
      }
    }

    // Wave 29: Deterministic `/flow` distillation emits a standalone `tool-result`
    // (without a preceding `tool-call`). Synthesize a paired completed call so
    // ToolTraceCollapsible surfaces both the trace and the Draft Review card cleanly.
    const seenCallIds = new Set(toolCalls.map((c) => c.toolCallId).filter(Boolean));
    for (const tr of toolResults) {
      if (tr.toolCallId && seenCallIds.has(tr.toolCallId)) continue;
      toolCalls.push({
        type: 'tool-call',
        toolCallId: tr.toolCallId,
        toolName: tr.toolName,
        status: tr.status === 'error' ? 'error' : 'ok',
        durationMs: tr.durationMs,
        readOnly: tr.readOnly,
      });
      if (tr.toolCallId) seenCallIds.add(tr.toolCallId);
    }

    const hasPendingApproval = approvalParts.some((a) => a.approvalStatus === 'pending');
    const hasAwaitingSecret = secretPromptParts.some(
      (sp) => sp.secretPrompt?.status === 'awaiting_secret_input',
    );

    const joinedText = textChunks.join('');
    const combinedText =
      joinedText || (parts.length === 0 && msg.plainText?.trim() ? msg.plainText : '');

    return {
      toolCalls,
      toolResults,
      combinedReasoning: reasoningChunks.join(''),
      combinedText,
      approvalParts,
      secretPromptParts,
      lastProgress,
      hasPendingApproval,
      hasAwaitingSecret,
    };
  }, [msg.role, msg.parts, msg.plainText]);

  if (msg.role === 'user' || !derived) {
    return (
      <Message
        role="user"
        status="completed"
        className="relative"
        style={{ fontFamily: 'var(--rh-font-sans)' }}
        data-testid={`agent-msg-user-${msg.id}`}
      >
        <div className="flex min-w-0 items-start justify-between gap-2">
          <MessageContent className="min-w-0 flex-1 whitespace-pre-wrap leading-[1.55]">
            {msg.plainText}
          </MessageContent>
          <UserRewindLeafButton msg={msg} locale={locale} onRewind={onRewind} />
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
      </Message>
    );
  }

  const {
    toolCalls,
    toolResults,
    combinedReasoning,
    combinedText,
    approvalParts,
    secretPromptParts,
    lastProgress,
    hasPendingApproval,
    hasAwaitingSecret,
  } = derived;

  const turnStatus = resolveAssistantTurnStatus(msg, isTurnStreaming);
  const showInlineWaiting =
    turnStatus === 'waiting' && !hasPendingApproval && !hasAwaitingSecret;

  const activeTurnFrameClass =
    turnStatus === 'tool-calling'
      ? 'border-l-2 border-[var(--rh-primary-border)] pl-2.5'
      : turnStatus === 'thinking' || turnStatus === 'streaming'
        ? 'border-l-2 border-[var(--rh-agent-border)] pl-2.5'
        : undefined;

  return (
    <Message
      role="assistant"
      status={turnStatus}
      className={activeTurnFrameClass}
      data-testid={`agent-msg-assistant-${msg.id}`}
    >
      {combinedReasoning && (
        <ThinkingBar
          messageId={msg.id}
          reasoningText={combinedReasoning}
          locale={locale}
          isStreaming={turnStatus === 'thinking'}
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
        sp.secretPrompt && hasSecretResolver ? (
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
        <MessageContent>
          <MarkdownMessage
            text={combinedText}
            locale={locale}
            isStreaming={turnStatus === 'streaming'}
          />
        </MessageContent>
      )}

      {showInlineWaiting && <WaitingModelRow locale={locale} />}

      {turnStatus === 'streaming' && <StreamingAnswerFooter locale={locale} />}

      {turnStatus === 'completed' && (
        <StreamingAwareMessageActionBar
          message={msg}
          locale={locale}
          isOlderTurn={isOlderTurn}
          onCopy={onCopy}
          onRewind={onRewind}
          onFork={onFork}
        />
      )}
    </Message>
  );
}

export const MessageItem = memo(MessageItemImpl);
MessageItem.displayName = 'MessageItem';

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

function AgentMessageListImpl({
  sessionId,
  messages,
  credentials = EMPTY_CREDENTIALS,
  promptSeed,
  streaming,
  streamError,
  locale,
  onCopy,
  onRewind,
  onRetry,
  onFork,
  onSelectQuickPrompt,
  onResolveSecretInput,
  onApproveHitl,
  onRejectHitl,
  onRetryHost,
}: AgentMessageListProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  // Wave 27: Ref-backed external streaming flag store so completed MessageItem rows
  // have true O(1) zero re-renders when `streaming` toggles false <-> true.
  const anyStreamingRef = useRef<boolean>(streaming);
  const streamingListenersRef = useRef<Set<() => void>>(new Set());
  const streamingFlagStore = useMemo<StreamingFlagStore>(
    () => ({
      subscribe: (listener) => {
        streamingListenersRef.current.add(listener);
        return () => {
          streamingListenersRef.current.delete(listener);
        };
      },
      getSnapshot: () => anyStreamingRef.current,
    }),
    [],
  );

  useEffect(() => {
    if (anyStreamingRef.current !== streaming) {
      anyStreamingRef.current = streaming;
      for (const listener of streamingListenersRef.current) {
        listener();
      }
    }
  }, [streaming]);

  // Ref-backed callback proxies guarantee completed MessageItems never re-render even if a parent passes inline functions
  const callbacksRef = useRef({
    onCopy,
    onRewind,
    onRetry,
    onFork,
    onResolveSecretInput,
    onApproveHitl,
    onRejectHitl,
    onRetryHost,
  });
  callbacksRef.current = {
    onCopy,
    onRewind,
    onRetry,
    onFork,
    onResolveSecretInput,
    onApproveHitl,
    onRejectHitl,
    onRetryHost,
  };

  const stableOnCopy = useCallback((txt: string) => {
    callbacksRef.current.onCopy(txt);
  }, []);
  const stableOnRewind = useCallback((message: UIMessage) => {
    if (anyStreamingRef.current) return;
    const handler = callbacksRef.current.onRewind ?? callbacksRef.current.onRetry;
    handler?.(message);
  }, []);
  const stableOnFork = useCallback((messageId: string) => {
    if (anyStreamingRef.current) return;
    callbacksRef.current.onFork(messageId);
  }, []);
  const stableOnResolveSecretInput = useCallback(
    async (sid: string, requestId: string, payload: ResolveSecretInputPayload) => {
      await callbacksRef.current.onResolveSecretInput?.(sid, requestId, payload);
    },
    [],
  );
  const stableOnApproveHitl = useCallback(
    async (
      approvalId: string,
      editedCommand?: string,
      mode?: MultiHostExecMode,
      failPolicy?: MultiHostFailPolicy,
    ) => {
      await callbacksRef.current.onApproveHitl(approvalId, editedCommand, mode, failPolicy);
    },
    [],
  );
  const stableOnRejectHitl = useCallback(async (approvalId: string) => {
    await callbacksRef.current.onRejectHitl(approvalId);
  }, []);
  const stableOnRetryHost = useCallback(async (approvalId: string, hostId: string) => {
    await callbacksRef.current.onRetryHost(approvalId, hostId);
  }, []);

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
      (p) =>
        p.type === 'secret-input-request' &&
        p.secretPrompt?.status === 'awaiting_secret_input',
    ),
  );

  // Phase 1 standalone Waiting-for-Model state (TTFT: streaming started before any assistant message arrived)
  const showStandaloneWaiting =
    streaming && !hasAwaitingSecretInput && (!lastMsg || lastMsg.role === 'user');

  const quickPrompts = useMemo(
    () => [
      translate(locale, 'core.agent.drawer.quickPrompt1'),
      translate(locale, 'core.agent.drawer.quickPrompt2'),
      translate(locale, 'core.agent.drawer.quickPrompt3'),
    ],
    [locale],
  );

  const hasSecretResolver = Boolean(onResolveSecretInput);

  return (
    <AnyStreamingStoreContext.Provider value={streamingFlagStore}>
      <ChatContainerRoot className="flex min-h-0 flex-1 flex-col overflow-hidden">
      <ChatScrollSynchronizer
        sessionId={sessionId}
        userMsgCount={userMsgCount}
        messageCount={messages.length}
        lastMsgFingerprint={lastMsgFingerprint}
        streaming={streaming}
      />

      <ChatContainerContent viewportTestId="agent-message-scroll" className="gap-3.5 p-3">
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
          const isOlderTurn = idx < messages.length - 1;
          const isTurnStreaming = streaming && !isOlderTurn;
          const msgHasSecret =
            msg.role === 'assistant' &&
            msg.parts.some((p) => p.type === 'secret-input-request');

          return (
            <MessageItem
              key={msg.id}
              msg={msg}
              isOlderTurn={isOlderTurn}
              isTurnStreaming={isTurnStreaming}
              locale={locale}
              credentials={msgHasSecret ? credentials : EMPTY_CREDENTIALS}
              hasSecretResolver={hasSecretResolver}
              onCopy={stableOnCopy}
              onRewind={stableOnRewind}
              onFork={stableOnFork}
              onResolveSecretInput={stableOnResolveSecretInput}
              onApproveHitl={stableOnApproveHitl}
              onRejectHitl={stableOnRejectHitl}
              onRetryHost={stableOnRetryHost}
            />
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

        {showStandaloneWaiting && <WaitingModelRow locale={locale} standalone={true} />}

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
    </AnyStreamingStoreContext.Provider>
  );
}

export const AgentMessageList = memo(AgentMessageListImpl);
AgentMessageList.displayName = 'AgentMessageList';
