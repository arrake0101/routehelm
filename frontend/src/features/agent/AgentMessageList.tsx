import { BotIcon, CornerUpLeftIcon, LockIcon, SparklesIcon } from 'lucide-react';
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
import { previewPromptAirlockStandalone, type CredentialMeta, type FlowRunResult } from '@/lib/bridge';
import { translate } from '@/lib/i18n';
import { HitlApprovalCard } from './HitlApprovalCard';
import { InlineVaultInputCard } from './InlineVaultInputCard';
import { MarkdownMessage } from './MarkdownMessage';
import { MessageActionBar } from './MessageActionBar';
import {
  HostCreatedInlinePill,
  isHostCreatedInlinePart,
  isRepairDiffCardPart,
  isRunbookSheetPart,
  RepairDiffCard,
  RunbookSheetCard,
  toStrictAsciiMono,
} from './RunbookSheetCard';
import { ThinkingBar } from './ThinkingBar';
import { ToolTraceCollapsible } from './ToolTraceCollapsible';

export interface AgentMessageListProps {
  sessionId?: string;
  mode?: 'drawer' | 'workspace';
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
  onJumpToHost?: (hostId: string) => boolean | void;
  onOpenSubscriptions?: () => void;
  onChoiceResolved?: (messageId: string, toolCallId: string, result: FlowRunResult) => void;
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

const MASKED_BULLETS = '••••••••';

function renderUserTextWithMaskBadges(text: string): React.ReactNode {
  if (!text || !text.includes(MASKED_BULLETS)) {
    return text;
  }
  const chunks = text.split(/(••••••••)/g);
  return chunks.map((chunk, idx) =>
    chunk === MASKED_BULLETS ? (
      <span
        key={idx}
        data-testid="agent-user-masked-secret"
        className="mx-0.5 inline-block rounded border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-1.5 py-0 text-[12px] leading-[1.4] tracking-[0.06em] text-[var(--rh-text-secondary)]"
      >
        {MASKED_BULLETS}
      </span>
    ) : (
      chunk
    ),
  );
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
      className="flex min-w-0 max-w-full items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-agent-border)]/70 bg-[var(--rh-agent-soft)]/35 px-3 py-2 text-[12px] text-[var(--rh-text-secondary)]"
      data-testid="agent-waiting-indicator"
    >
      <span className="flex min-w-0 items-center gap-2">
        <Loader variant="typing" size="md" />
        <TextShimmer active={true} className="truncate font-medium">
          {label}
        </TextShimmer>
      </span>
      <span
        className="mono shrink-0 text-[11px] text-[var(--rh-text-muted)]"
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
      className="flex min-w-0 max-w-full items-center justify-between gap-2 pt-0.5 text-[11px] text-[var(--rh-text-muted)]"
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
  mode?: 'drawer' | 'workspace';
  isOlderTurn: boolean;
  isTurnStreaming: boolean;
  locale: string;
  credentials: CredentialMeta[];
  hasSecretResolver: boolean;
  onCopy: (text: string) => void;
  onRewind: (message: UIMessage) => void;
  onFork: (messageId: string) => void;
  onJumpToHost?: (hostId: string) => boolean | void;
  onOpenSubscriptions?: () => void;
  onChoiceResolved?: (messageId: string, toolCallId: string, result: FlowRunResult) => void;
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

type AssistantTimelineSegment =
  | { kind: 'text'; key: string; text: string }
  | { kind: 'host-created'; key: string; call: UIMessagePart; result?: UIMessagePart }
  | { kind: 'runbook-sheet'; key: string; call: UIMessagePart; result?: UIMessagePart }
  | { kind: 'repair-diff'; key: string; call: UIMessagePart; result?: UIMessagePart }
  | { kind: 'tool-trace'; key: string; calls: UIMessagePart[]; results: UIMessagePart[] }
  | { kind: 'approval'; key: string; part: UIMessagePart }
  | { kind: 'secret-input'; key: string; part: UIMessagePart };

function MessageItemImpl({
  msg,
  mode = 'drawer',
  isOlderTurn,
  isTurnStreaming,
  locale,
  credentials,
  hasSecretResolver,
  onCopy,
  onRewind,
  onFork,
  onJumpToHost,
  onOpenSubscriptions,
  onChoiceResolved,
  onResolveSecretInput,
  onApproveHitl,
  onRejectHitl,
  onRetryHost,
}: MessageItemProps): React.ReactElement {
  const isWorkspace = mode === 'workspace';
  const derived = useMemo(() => {
    if (msg.role === 'user') return null;
    const reasoningChunks: string[] = [];
    const resultsByCallId = new Map<string, UIMessagePart>();
    const seenCallIds = new Set<string>();
    const approvalParts: UIMessagePart[] = [];
    const secretPromptParts: UIMessagePart[] = [];
    let lastProgress: UIMessagePart | null = null;

    const parts = Array.isArray(msg.parts) ? msg.parts : [];
    for (const p of parts) {
      if (p.type === 'tool-call' && p.toolCallId) {
        seenCallIds.add(p.toolCallId);
      } else if (p.type === 'tool-result' && p.toolCallId) {
        resultsByCallId.set(p.toolCallId, p);
      }
    }

    let hasRunbookInTurn = false;
    for (const p of parts) {
      if (p.type === 'tool-call') {
        const res = p.toolCallId ? resultsByCallId.get(p.toolCallId) : undefined;
        if (isRunbookSheetPart(p, res)) {
          hasRunbookInTurn = true;
          break;
        }
      } else if (p.type === 'tool-result' && p.toolName === 'flow_run') {
        if (
          isRunbookSheetPart(
            { type: 'tool-call', toolCallId: p.toolCallId, toolName: p.toolName },
            p,
          )
        ) {
          hasRunbookInTurn = true;
          break;
        }
      }
    }

    const segments: AssistantTimelineSegment[] = [];
    const appendToolCall = (call: UIMessagePart, res: UIMessagePart | undefined, fallbackIdx: number) => {
      if (isHostCreatedInlinePart(call, res)) {
        segments.push({
          kind: 'host-created',
          key: call.toolCallId || `hc-${fallbackIdx}`,
          call,
          result: res,
        });
        return;
      }
      if (isRunbookSheetPart(call, res)) {
        segments.push({
          kind: 'runbook-sheet',
          key: call.toolCallId || `rb-${fallbackIdx}`,
          call,
          result: res,
        });
        return;
      }
      if (isRepairDiffCardPart(call, res, hasRunbookInTurn)) {
        segments.push({
          kind: 'repair-diff',
          key: call.toolCallId || `rp-${fallbackIdx}`,
          call,
          result: res,
        });
        return;
      }
      const prev = segments[segments.length - 1];
      if (prev && prev.kind === 'tool-trace') {
        prev.calls.push(call);
        if (res) prev.results.push(res);
      } else {
        segments.push({
          kind: 'tool-trace',
          key: `trace-${call.toolCallId || fallbackIdx}`,
          calls: [call],
          results: res ? [res] : [],
        });
      }
    };

    for (let i = 0; i < parts.length; i += 1) {
      const p = parts[i];
      switch (p.type) {
        case 'reasoning':
          if (p.text) reasoningChunks.push(p.text);
          break;
        case 'text':
          if (p.text) {
            const prev = segments[segments.length - 1];
            if (prev && prev.kind === 'text') {
              prev.text += p.text;
            } else {
              segments.push({ kind: 'text', key: `txt-${i}`, text: p.text });
            }
          }
          break;
        case 'tool-call': {
          const res = p.toolCallId ? resultsByCallId.get(p.toolCallId) : undefined;
          appendToolCall(p, res, i);
          break;
        }
        case 'tool-result': {
          // Standalone tool-result without preceding tool-call (e.g. deterministic `/flow` distillation)
          if (p.toolCallId && seenCallIds.has(p.toolCallId)) {
            break;
          }
          const synthCall: UIMessagePart = {
            type: 'tool-call',
            toolCallId: p.toolCallId,
            toolName: p.toolName,
            status: p.status === 'error' ? 'error' : 'ok',
            durationMs: p.durationMs,
            readOnly: p.readOnly,
          };
          if (p.toolCallId) seenCallIds.add(p.toolCallId);
          appendToolCall(synthCall, p, i);
          break;
        }
        case 'approval-request':
          approvalParts.push(p);
          segments.push({ kind: 'approval', key: p.approvalId || `ap-${i}`, part: p });
          break;
        case 'secret-input-request':
          if (p.secretPrompt) {
            secretPromptParts.push(p);
            segments.push({
              kind: 'secret-input',
              key: p.secretPrompt.requestId || `sp-${i}`,
              part: p,
            });
          }
          break;
        case 'data-progress':
          lastProgress = p;
          break;
        default:
          break;
      }
    }

    if (segments.length === 0 && parts.length === 0 && msg.plainText?.trim()) {
      segments.push({ kind: 'text', key: 'plain-fallback', text: msg.plainText });
    }

    const hasPendingApproval = approvalParts.some((a) => a.approvalStatus === 'pending');
    const hasAwaitingSecret = secretPromptParts.some(
      (sp) => sp.secretPrompt?.status === 'awaiting_secret_input',
    );

    return {
      segments,
      combinedReasoning: reasoningChunks.join(''),
      lastProgress,
      hasPendingApproval,
      hasAwaitingSecret,
    };
  }, [msg.role, msg.parts, msg.plainText]);

  if (msg.role === 'user' || !derived) {
    const userAirlockHits = (Array.isArray(msg.parts) ? msg.parts : []).flatMap((p) =>
      Array.isArray(p.airlockHits) ? p.airlockHits : [],
    );
    const displayUserText =
      msg.plainText ||
      (Array.isArray(msg.parts)
        ? msg.parts
            .filter((p) => p.type === 'text' && p.text)
            .map((p) => p.text)
            .join('\n')
        : '');
    const hasMaskedSecret =
      userAirlockHits.length > 0 || displayUserText.includes(MASKED_BULLETS);
    return (
      <Message
        role="user"
        status="completed"
        className={
          isWorkspace
            ? 'relative items-end gap-1.5 rounded-none border-0 bg-transparent p-0'
            : 'relative items-end gap-1 rounded-none border-0 bg-transparent p-0'
        }
        style={{ fontFamily: 'var(--rh-font-sans)' }}
        data-testid={`agent-msg-user-${msg.id}`}
      >
        <div
          className={
            isWorkspace
              ? 'flex max-w-[85%] min-w-0 items-start gap-2 rounded-2xl bg-[var(--rh-bg-subtle)] px-4 py-3 text-[14px] font-normal leading-[1.65] text-[var(--rh-text-primary)]'
              : 'flex w-full min-w-0 items-start justify-between gap-2 rounded-2xl border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3.5 py-2.5 text-[13px] font-normal leading-[1.6] text-[var(--rh-text-primary)]'
          }
        >
          <MessageContent className="min-w-0 flex-1 whitespace-pre-wrap">
            {renderUserTextWithMaskBadges(displayUserText)}
          </MessageContent>
          <UserRewindLeafButton msg={msg} locale={locale} onRewind={onRewind} />
        </div>
        {hasMaskedSecret && (
          <div
            className="inline-flex max-w-full flex-wrap items-center justify-end gap-1.5 text-[12px] text-[var(--rh-text-muted)]"
            data-testid={`agent-msg-user-airlock-${msg.id}`}
          >
            <LockIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" aria-hidden="true" />
            <span>{translate(locale, 'agent.airlock.userVaultBadge')}</span>
            {userAirlockHits.map((hit, hIdx) => (
              <span
                key={hIdx}
                className="mono rounded border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-1.5 py-0 text-[11px] text-[var(--rh-text-muted)]"
              >
                {toStrictAsciiMono(hit.hint || '****')}
              </span>
            ))}
          </div>
        )}
        {msg.contextRefs && msg.contextRefs.length > 0 && (
          <div className="flex flex-wrap justify-end gap-1 pt-0.5">
            {msg.contextRefs.map((ref) => (
              <Badge
                key={ref.id}
                variant="primary"
                className="max-w-full whitespace-normal break-all text-[11px]"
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
    segments,
    combinedReasoning,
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
      className={[isWorkspace ? 'gap-3' : '', activeTurnFrameClass].filter(Boolean).join(' ') || undefined}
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

      {segments.map((seg, segIdx) => {
        const isLastSeg = segIdx === segments.length - 1;
        switch (seg.kind) {
          case 'text':
            return (
              <MessageContent
                key={seg.key}
                className={
                  isWorkspace
                    ? 'text-[14px] font-normal leading-[1.65] text-[var(--rh-text-primary)]'
                    : 'text-[13px] font-normal leading-[1.6] text-[var(--rh-text-primary)]'
                }
              >
                <MarkdownMessage
                  text={seg.text}
                  locale={locale}
                  isStreaming={isLastSeg && turnStatus === 'streaming'}
                />
              </MessageContent>
            );
          case 'host-created':
            return (
              <HostCreatedInlinePill
                key={seg.key}
                callPart={seg.call}
                resultPart={seg.result}
                locale={locale}
                onJumpToHost={onJumpToHost}
              />
            );
          case 'runbook-sheet':
            return (
              <RunbookSheetCard
                key={seg.key}
                callPart={seg.call}
                resultPart={seg.result}
                sessionId={msg.sessionId}
                messageId={msg.id}
                locale={locale}
                isStreaming={isTurnStreaming}
                onJumpToHost={onJumpToHost}
                onOpenSubscriptions={onOpenSubscriptions}
                onChoiceResolved={
                  onChoiceResolved
                    ? (res) =>
                        onChoiceResolved(
                          msg.id,
                          seg.call.toolCallId || seg.result?.toolCallId || '',
                          res,
                        )
                    : undefined
                }
              />
            );
          case 'repair-diff':
            return (
              <RepairDiffCard
                key={seg.key}
                callPart={seg.call}
                resultPart={seg.result}
                locale={locale}
              />
            );
          case 'tool-trace':
            return (
              <ToolTraceCollapsible
                key={seg.key}
                toolCalls={seg.calls}
                toolResults={seg.results}
                locale={locale}
                isOlderTurn={isOlderTurn}
                isStreaming={isTurnStreaming && isLastSeg}
              />
            );
          case 'approval':
            return (
              <HitlApprovalCard
                key={seg.key}
                part={seg.part}
                locale={locale}
                onApprove={onApproveHitl}
                onReject={onRejectHitl}
                onRetryHost={onRetryHost}
              />
            );
          case 'secret-input':
            return seg.part.secretPrompt && hasSecretResolver ? (
              <InlineVaultInputCard
                key={seg.key}
                prompt={seg.part.secretPrompt}
                locale={locale}
                credentials={credentials}
                onResolve={onResolveSecretInput}
              />
            ) : null;
          default:
            return null;
        }
      })}

      {lastProgress && (
        <div className="flex min-w-0 max-w-full items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1 text-[11px]">
          <span className="mono min-w-0 flex-1 truncate text-[var(--rh-text-secondary)]">
            {toStrictAsciiMono(lastProgress.label || 'progress')}
          </span>
          <Badge variant="primary" className="mono shrink-0">
            {lastProgress.completed ?? 0}/{lastProgress.total ?? 0}
          </Badge>
        </div>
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
  mode = 'drawer',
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
  onJumpToHost,
  onOpenSubscriptions,
  onChoiceResolved,
  onResolveSecretInput,
  onApproveHitl,
  onRejectHitl,
  onRetryHost,
}: AgentMessageListProps): React.ReactElement {
  const isWorkspace = mode === 'workspace';
  const t = (k: string) => translate(locale, k);

  // Ref-backed external streaming flag store so completed MessageItem rows
  // skip re-renders when `streaming` toggles false <-> true.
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
    onJumpToHost,
    onOpenSubscriptions,
    onChoiceResolved,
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
    onJumpToHost,
    onOpenSubscriptions,
    onChoiceResolved,
    onResolveSecretInput,
    onApproveHitl,
    onRejectHitl,
    onRetryHost,
  };

  const stableOnJumpToHost = useCallback((hostId: string) => {
    return callbacksRef.current.onJumpToHost?.(hostId);
  }, []);

  const stableOnOpenSubscriptions = useCallback(() => {
    callbacksRef.current.onOpenSubscriptions?.();
  }, []);

  const stableOnChoiceResolved = useCallback(
    (messageId: string, toolCallId: string, result: FlowRunResult) => {
      callbacksRef.current.onChoiceResolved?.(messageId, toolCallId, result);
    },
    [],
  );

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

  // Standalone Waiting-for-Model state before the first assistant part arrives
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

  const safePromptSeed = useMemo(() => {
    if (!promptSeed) return '';
    const airlock = previewPromptAirlockStandalone(promptSeed, { promoteSuspicious: true });
    return airlock.hasSecrets ? airlock.displayText : promptSeed;
  }, [promptSeed]);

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

      <ChatContainerContent
        viewportTestId="agent-message-scroll"
        className={
          isWorkspace
            ? 'mx-auto w-full max-w-[680px] gap-6 px-5 pt-7 pb-6'
            : 'gap-3.5 p-3'
        }
      >
        {messages.length === 0 && !safePromptSeed && (
          <div
            className={
              isWorkspace
                ? 'flex flex-col gap-3 rounded-2xl border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-5'
                : 'flex flex-col gap-3 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 p-3.5'
            }
            data-testid="agent-empty-state"
          >
            <div className="flex flex-col gap-1">
              <div className="flex items-center gap-1.5 text-[14px] font-medium text-[var(--rh-text-primary)]">
                <BotIcon className="h-4 w-4 text-[var(--rh-agent-text)]" aria-hidden="true" />
                <span>{t('core.agent.drawer.emptyTitle')}</span>
              </div>
              <p className="m-0 text-[13px] leading-[1.6] text-[var(--rh-text-secondary)]">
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

        {safePromptSeed && (
          <div
            className="rounded-xl border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-3 text-[13px] whitespace-pre-wrap break-words text-[var(--rh-text-primary)]"
            style={{ fontFamily: 'var(--rh-font-sans)' }}
            data-testid="agent-prompt-seed-card"
          >
            {renderUserTextWithMaskBadges(safePromptSeed)}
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
              mode={mode}
              isOlderTurn={isOlderTurn}
              isTurnStreaming={isTurnStreaming}
              locale={locale}
              credentials={msgHasSecret ? credentials : EMPTY_CREDENTIALS}
              hasSecretResolver={hasSecretResolver}
              onCopy={stableOnCopy}
              onRewind={stableOnRewind}
              onFork={stableOnFork}
              onJumpToHost={onJumpToHost ? stableOnJumpToHost : undefined}
              onOpenSubscriptions={onOpenSubscriptions ? stableOnOpenSubscriptions : undefined}
              onChoiceResolved={onChoiceResolved ? stableOnChoiceResolved : undefined}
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
            className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] px-2.5 py-2 text-[12px] text-[var(--rh-danger)]"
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
