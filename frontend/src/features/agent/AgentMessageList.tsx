import {
  AlertTriangleIcon,
  ArrowRightIcon,
  ArrowUpRightIcon,
  BotIcon,
  CheckCircle2Icon,
  CheckIcon,
  CopyIcon,
  CornerUpLeftIcon,
  Loader2Icon,
  LockIcon,
  RefreshCwIcon,
  ServerIcon,
  SparklesIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import {
  createContext,
  lazy,
  memo,
  Suspense,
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
import {
  previewPromptAirlockStandalone,
  SubscriptionsApi,
  type CredentialMeta,
  type FlowRunResult,
  type SetupInboxStatus,
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import { isZhLocale, toStrictAsciiMono } from '@/lib/runbook-utils';
import type { RevealedPublishURL } from '@/lib/subscription-types';
import { SubscriptionQrModeSwitcher } from '@/features/subscription/SubscriptionQrModeSwitcher';
import {
  buildSubscriptionQrOptions,
  readStoredQrMode,
  resolveDefaultQrMode,
  writeStoredQrMode,
  type SubscriptionQrMode,
} from '@/features/subscription/subscriptionQrHelper';
import {
  isChatRouteTracePart,
  isChatSpeedtestPart,
  isHostCreatedInlinePart,
  isRepairDiffCardPart,
  isRunbookSheetPart,
  isSetupWizardCardPart,
} from './agentCardShared';
import { useSetupConfigActions } from './setupConfigContext';
import type { ConfigDrawerOpenRequest } from './SetupInboxBar';
import { MarkdownMessage } from './MarkdownMessage';
import { MessageActionBar } from './MessageActionBar';
import { ThinkingBar } from './ThinkingBar';

const LazyInlineSetupWizardCard = lazy(() =>
  import('./InlineSetupWizardCard').then((m) => ({ default: m.InlineSetupWizardCard })),
);
const LazyHitlApprovalCard = lazy(() =>
  import('./HitlApprovalCard').then((m) => ({ default: m.HitlApprovalCard })),
);
const LazyInlineVaultInputCard = lazy(() =>
  import('./InlineVaultInputCard').then((m) => ({ default: m.InlineVaultInputCard })),
);
const LazyToolTraceCollapsible = lazy(() =>
  import('./ToolTraceCollapsible').then((m) => ({ default: m.ToolTraceCollapsible })),
);
const LazyHostCreatedInlinePill = lazy(() =>
  import('./RunbookSheetCard').then((m) => ({ default: m.HostCreatedInlinePill })),
);
const LazyRunbookSheetCard = lazy(() =>
  import('./RunbookSheetCard').then((m) => ({ default: m.RunbookSheetCard })),
);
const LazyRepairDiffCard = lazy(() =>
  import('./RunbookSheetCard').then((m) => ({ default: m.RepairDiffCard })),
);
const LazyChatSpeedtestCard = lazy(() =>
  import('./ChatSpeedtestCards').then((m) => ({ default: m.ChatSpeedtestCard })),
);
const LazyChatRouteTraceCard = lazy(() =>
  import('./ChatSpeedtestCards').then((m) => ({ default: m.ChatRouteTraceCard })),
);

export interface AgentMessageListProps {
  sessionId?: string;
  mode?: 'drawer' | 'workspace';
  messages: UIMessage[];
  credentials?: CredentialMeta[];
  promptSeed?: string;
  streaming: boolean;
  streamError?: string;
  restoreScrollNonce?: number;
  initialScrollTop?: number;
  onScrollSnapshot?: (scrollTop: number, isAtBottom: boolean) => void;
  locale: string;
  onCopy: (text: string) => void;
  onRegenerate?: (message: UIMessage) => void;
  onDismissStreamError?: () => void;
  onRetryLastTurn?: () => void;
  onRewind?: (message: UIMessage) => void;
  onRetry?: (message: UIMessage) => void;
  onFork: (messageId: string) => void;
  onSelectQuickPrompt?: (prompt: string) => void;
  onJumpToHost?: (hostId: string) => boolean | void;
  onOpenSubscriptions?: () => void;
  onOpenProxy?: () => void;
  onOpenSpeedtest?: (nodeId?: string) => void;
  onOpenRouteTrace?: (targetId?: string) => void;
  onOpenConfigDrawer?: (req: ConfigDrawerOpenRequest) => void;
  onOpenSettingsAi?: () => void;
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

const UserCopyLeafButton = memo(function UserCopyLeafButton({
  msgId,
  text,
  locale,
  onCopy,
}: {
  msgId: string;
  text: string;
  locale: string;
  onCopy: (text: string) => void;
}): React.ReactElement {
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const tUser = (k: string) => translate(locale, k);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) clearTimeout(timerRef.current);
    };
  }, []);

  const handleClick = () => {
    onCopy(text);
    setCopied(true);
    if (timerRef.current !== null) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => {
      setCopied(false);
      timerRef.current = null;
    }, 1500);
  };

  return (
    <MessageAction
      tooltip={copied ? tUser('core.agent.action.copied') : tUser('agent.msg.copyUser')}
      className={`shrink-0 transition-opacity duration-150 motion-reduce:transition-none ${
        copied ? 'opacity-100' : 'opacity-0 group-focus-within:opacity-100 group-hover:opacity-100'
      }`}
    >
      <Button
        size="icon"
        variant="ghost"
        aria-label={`${tUser('agent.msg.copyUser')} ${msgId}`}
        data-testid={`agent-user-copy-${msgId}`}
        onClick={handleClick}
        className={`h-5 w-5 rounded-[var(--rh-radius-sm)] ${
          copied
            ? 'text-[var(--rh-success)] hover:text-[var(--rh-success)]'
            : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
        }`}
      >
        {copied ? <CheckIcon className="h-3 w-3" /> : <CopyIcon className="h-3 w-3" />}
      </Button>
    </MessageAction>
  );
});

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
  showRegenerate,
  onCopy,
  onRegenerate,
  onRewind,
  onFork,
}: {
  message: UIMessage;
  locale: string;
  isOlderTurn: boolean;
  showRegenerate?: boolean;
  onCopy: (text: string) => void;
  onRegenerate?: (message: UIMessage) => void;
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
      showRegenerate={showRegenerate}
      onCopy={onCopy}
      onRegenerate={onRegenerate}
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

function isSystemInitCheckPart(call: UIMessagePart, res?: UIMessagePart): boolean {
  const name = res?.toolName || call.toolName;
  if (name !== 'system_init_check') return false;
  return Boolean(res && res.result && typeof res.result === 'object');
}

function parseSystemInitStatus(raw: unknown): SetupInboxStatus | null {
  if (!raw || typeof raw !== 'object') return null;
  const obj = raw as Record<string, unknown>;
  const nested =
    obj.inbox && typeof obj.inbox === 'object' ? (obj.inbox as Record<string, unknown>) : obj;
  if (typeof nested.llmReady !== 'boolean' && !Array.isArray(nested.items)) {
    return null;
  }
  const rawPanel =
    nested.probePanel && typeof nested.probePanel === 'object'
      ? (nested.probePanel as Record<string, unknown>)
      : {};
  return {
    llmReady: Boolean(nested.llmReady),
    llmProvider: typeof nested.llmProvider === 'string' ? nested.llmProvider : '',
    pendingCount: typeof nested.pendingCount === 'number' ? nested.pendingCount : 0,
    expiredCount: typeof nested.expiredCount === 'number' ? nested.expiredCount : 0,
    items: Array.isArray(nested.items) ? (nested.items as SetupInboxStatus['items']) : [],
    probePanel: {
      configured: Boolean(rawPanel.configured),
      activeBackend: typeof rawPanel.activeBackend === 'string' ? rawPanel.activeBackend : '',
      targetLabel: typeof rawPanel.targetLabel === 'string' ? rawPanel.targetLabel : '',
      endpoint: typeof rawPanel.endpoint === 'string' ? rawPanel.endpoint : '',
      eligibleHosts: Array.isArray(rawPanel.eligibleHosts)
        ? (rawPanel.eligibleHosts as SetupInboxStatus['probePanel']['eligibleHosts'])
        : [],
      excludedHosts: Array.isArray(rawPanel.excludedHosts)
        ? (rawPanel.excludedHosts as SetupInboxStatus['probePanel']['excludedHosts'])
        : [],
    },
  };
}

const SystemInitCheckCard = memo(function SystemInitCheckCard({
  resultPart,
  locale,
  onOpenConfigDrawer,
  onOpenSettingsAi,
}: {
  resultPart?: UIMessagePart;
  locale: string;
  onOpenConfigDrawer?: (req: ConfigDrawerOpenRequest) => void;
  onOpenSettingsAi?: () => void;
}): React.ReactElement | null {
  const ctxActions = useSetupConfigActions();
  const openDrawer = onOpenConfigDrawer ?? ctxActions?.openConfigDrawer;
  const openSettingsAi = onOpenSettingsAi ?? ctxActions?.openSettingsAi;
  const data = useMemo(() => parseSystemInitStatus(resultPart?.result), [resultPart?.result]);
  if (!data) return null;

  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  if (!data.llmReady) {
    return (
      <div
        data-testid="agent-system-init-card"
        data-llm-ready="false"
        className="flex flex-col gap-2.5 rounded-[12px] border border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] p-3"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
            <AlertTriangleIcon className="h-4 w-4 shrink-0 text-[var(--rh-danger)]" aria-hidden="true" />
            <span>{t('setup.inbox.prereqTitle')}</span>
          </div>
        </div>
        <p className="m-0 text-[12px] leading-relaxed text-[var(--rh-text-secondary)]">
          {t('setup.inbox.prereqDesc')}
        </p>
        {openSettingsAi && (
          <div className="flex justify-end">
            <Button
              type="button"
              size="xs"
              variant="primary"
              data-testid="agent-init-open-settings-ai"
              onClick={openSettingsAi}
              className="gap-1"
            >
              <span>{t('setup.inbox.prereqCta')}</span>
              <ArrowRightIcon className="h-3 w-3" aria-hidden="true" />
            </Button>
          </div>
        )}
      </div>
    );
  }

  return (
    <div
      data-testid="agent-system-init-card"
      data-llm-ready="true"
      className="flex flex-col gap-2.5 rounded-[12px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-3"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
          <CheckCircle2Icon className="h-4 w-4 shrink-0 text-[var(--rh-primary)]" aria-hidden="true" />
          <span>{t('setup.initCard.title')}</span>
        </div>
        <div className="flex items-center gap-1.5">
          <Badge
            variant={
              data.expiredCount > 0 ? 'danger' : data.pendingCount > 0 ? 'warning' : 'success'
            }
            className="text-[10px]"
          >
            {data.pendingCount > 0
              ? t('setup.initCard.pendingSummary', { count: data.pendingCount })
              : t('setup.initCard.allReadySummary')}
          </Badge>
        </div>
      </div>

      <div className="flex flex-col gap-1.5">
        {data.items.map((item) => {
          const isExpired = item.status === 'expired';
          const isUnconfigured = item.status === 'unconfigured';
          const isPartial = item.status === 'partial';
          const isUnreachable = item.status === 'unreachable';
          const desc = isZhLocale(locale) ? item.desc || item.descEn : item.descEn || item.desc;
          const ctaLabel = isExpired
            ? t('setup.inbox.ctaRotateExpired')
            : isUnconfigured
              ? t('setup.inbox.ctaSetup')
              : isPartial
                ? t('setup.inbox.ctaUpgradeScopes')
                : t('setup.inbox.ctaRotate');
          return (
            <div
              key={item.id}
              data-testid={`agent-init-item-${item.id}`}
              className={`flex items-center justify-between gap-2.5 rounded-[8px] border px-2.5 py-2 ${
                isExpired
                  ? 'border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)]'
                  : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)]'
              }`}
            >
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5 text-[12px] font-medium text-[var(--rh-text-primary)]">
                  <span>{isZhLocale(locale) ? item.name || item.nameEn : item.nameEn || item.name}</span>
                  <Badge
                    variant={
                      isExpired
                        ? 'danger'
                        : isUnconfigured || isPartial || isUnreachable
                          ? 'warning'
                          : 'success'
                    }
                    className="text-[10px]"
                  >
                    {isExpired
                      ? t('setup.inbox.badgeExpired')
                      : isUnconfigured
                        ? t('setup.inbox.badgePending')
                        : isUnreachable
                          ? t('setup.inbox.badgeUnreachable')
                          : isPartial
                            ? t('setup.inbox.badgePartial')
                            : t('setup.inbox.badgeReady')}
                  </Badge>
                  {item.accountLabel && (
                    <span
                      className={
                        hasCjk(item.accountLabel)
                          ? 'text-[10.5px] text-[var(--rh-text-muted)]'
                          : 'mono text-[10.5px] text-[var(--rh-text-muted)]'
                      }
                    >
                      {item.accountLabel}
                    </span>
                  )}
                </div>
                {desc && (
                  <div className="mt-0.5 truncate text-[11px] text-[var(--rh-text-secondary)]">
                    {desc}
                  </div>
                )}
              </div>
              {openDrawer && (
                <Button
                  type="button"
                  size="xs"
                  variant={isExpired ? 'danger' : isUnconfigured ? 'primary' : 'outline'}
                  data-testid={`agent-init-cta-${item.id}`}
                  onClick={() =>
                    openDrawer({
                      targetKind: 'connector',
                      targetId: item.id,
                      mode: isUnconfigured ? 'setup' : 'rotate',
                    })
                  }
                  className="shrink-0"
                >
                  {ctaLabel}
                </Button>
              )}
            </div>
          );
        })}

        {/* Probe Panel row */}
        <div
          data-testid="agent-init-item-probe_panel"
          className="flex items-center justify-between gap-2.5 rounded-[8px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] px-2.5 py-2"
        >
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5 text-[12px] font-medium text-[var(--rh-text-primary)]">
              <ServerIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" aria-hidden="true" />
              <span>{t('setup.inbox.probePanelTitle')}</span>
              <Badge variant={data.probePanel.configured ? 'success' : 'warning'} className="text-[10px]">
                {data.probePanel.configured
                  ? t('setup.inbox.probePanelRunning')
                  : t('setup.inbox.probePanelNotDeployed')}
              </Badge>
              {data.probePanel.configured && data.probePanel.targetLabel && (
                <span
                  className={
                    hasCjk(data.probePanel.targetLabel)
                      ? 'text-[10.5px] text-[var(--rh-text-muted)]'
                      : 'mono text-[10.5px] text-[var(--rh-text-muted)]'
                  }
                >
                  {data.probePanel.targetLabel}
                </span>
              )}
            </div>
            <div className="mt-0.5 truncate text-[11px] text-[var(--rh-text-secondary)]">
              {t('setup.inbox.probePanelTodoDesc')}
            </div>
          </div>
          {openDrawer && (
            <Button
              type="button"
              size="xs"
              variant={data.probePanel.configured ? 'outline' : 'primary'}
              data-testid="agent-init-cta-probe_panel"
              onClick={() =>
                openDrawer({
                  targetKind: 'probe_panel',
                  targetId: 'probe_panel',
                  mode: data.probePanel.configured ? 'migrate' : 'setup',
                })
              }
              className="shrink-0"
            >
              {data.probePanel.configured
                ? t('setup.inbox.ctaMigratePanel')
                : t('setup.inbox.ctaDeployPanel')}
            </Button>
          )}
        </div>
      </div>
    </div>
  );
});

interface SubPublishDeliveryMeta {
  profileId: string;
  profileName: string;
  publishVersion?: number;
  publishMode?: string;
  targetFormat?: string;
  maskedUrl?: string;
  nodeCount?: number;
  verified: boolean;
}

function parseSubPublishDeliveryMeta(
  call: UIMessagePart,
  res?: UIMessagePart,
): SubPublishDeliveryMeta | null {
  const name = res?.toolName || call.toolName;
  if (name !== 'sub_profile_publish') return null;
  if (!res || res.status === 'error' || !res.result || typeof res.result !== 'object') return null;
  const raw = res.result as Record<string, unknown>;
  const action = String(raw.action ?? call.args?.action ?? '').toLowerCase();
  if (action === 'revoke' || action === 'export_local') return null;
  const del =
    raw.delivery && typeof raw.delivery === 'object'
      ? (raw.delivery as Record<string, unknown>)
      : raw;
  const profileId = String(del.profileId ?? raw.profileId ?? call.args?.profileId ?? '').trim();
  if (!profileId) return null;
  const verified =
    del.verified !== undefined
      ? Boolean(del.verified)
      : raw.verified !== undefined
        ? Boolean(raw.verified)
        : raw.status === 'published' || raw.status === 'rotated';
  if (!verified) return null;
  const profileName = String(
    del.profileName ?? raw.profileName ?? call.args?.profileName ?? profileId,
  ).trim();
  const publishVersion =
    typeof del.publishVersion === 'number'
      ? del.publishVersion
      : typeof raw.publishVersion === 'number'
        ? raw.publishVersion
        : undefined;
  const publishMode =
    String(del.publishMode ?? del.deployMode ?? raw.publishMode ?? raw.deployMode ?? '').trim() ||
    undefined;
  const targetFormat =
    String(del.targetFormat ?? raw.targetFormat ?? call.args?.targetFormat ?? '').trim() ||
    undefined;
  const maskedUrl = String(del.maskedUrl ?? raw.maskedUrl ?? '').trim() || undefined;
  const nodeCount =
    typeof del.nodeCount === 'number'
      ? del.nodeCount
      : typeof raw.nodeCount === 'number'
        ? raw.nodeCount
        : undefined;
  return {
    profileId,
    profileName,
    publishVersion,
    publishMode,
    targetFormat,
    maskedUrl,
    nodeCount,
    verified,
  };
}

function isSubPublishDeliveryPart(call: UIMessagePart, res?: UIMessagePart): boolean {
  return parseSubPublishDeliveryMeta(call, res) !== null;
}

const SubscriptionDeliveryCard = memo(function SubscriptionDeliveryCard({
  callPart,
  resultPart,
  locale,
  onOpenProxy,
}: {
  callPart: UIMessagePart;
  resultPart?: UIMessagePart;
  locale: string;
  onOpenProxy?: () => void;
}): React.ReactElement | null {
  const data = useMemo(
    () => parseSubPublishDeliveryMeta(callPart, resultPart),
    [callPart, resultPart],
  );
  const [revealed, setRevealed] = useState<RevealedPublishURL | null>(null);
  const [revealLoading, setRevealLoading] = useState(false);
  const [qrSvgDataUri, setQrSvgDataUri] = useState('');
  const [loadingQr, setLoadingQr] = useState(false);
  const [manualQrMode, setManualQrMode] = useState<SubscriptionQrMode | null>(() =>
    readStoredQrMode(),
  );
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!data?.profileId) {
      setRevealed(null);
      setRevealLoading(false);
      setQrSvgDataUri('');
      setLoadingQr(false);
      return;
    }
    let cancelled = false;
    setRevealLoading(true);
    void SubscriptionsApi.revealPublishURL(data.profileId)
      .then((res) => {
        if (!cancelled) {
          setRevealed(res);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setRevealed(null);
          setQrSvgDataUri('');
        }
      })
      .finally(() => {
        if (!cancelled) setRevealLoading(false);
      });
    return () => {
      cancelled = true;
      setRevealed(null);
      setQrSvgDataUri('');
    };
  }, [data?.profileId, data?.publishVersion]);

  const effectiveDeployMode = data?.publishMode ?? revealed?.deployMode;
  const effectiveTargetFormat = data?.targetFormat ?? revealed?.targetFormat;
  const effectiveProfileName = data?.profileName || revealed?.profileName;

  const qrOptions = useMemo(
    () =>
      revealed
        ? buildSubscriptionQrOptions({
            subscribeUrl: revealed.subscribeUrl,
            singboxImportUrl: revealed.singboxImportUrl,
            clashImportUrl: revealed.clashImportUrl,
            shadowrocketImportUrl: revealed.shadowrocketImportUrl,
            deployMode: effectiveDeployMode,
            targetFormat: effectiveTargetFormat,
            profileName: effectiveProfileName,
          })
        : [],
    [revealed, effectiveDeployMode, effectiveTargetFormat, effectiveProfileName],
  );

  const availableQrModes = useMemo(() => qrOptions.map((o) => o.mode), [qrOptions]);
  const activeQrMode = useMemo(() => {
    if (manualQrMode && availableQrModes.includes(manualQrMode)) {
      return manualQrMode;
    }
    return resolveDefaultQrMode(effectiveTargetFormat, availableQrModes);
  }, [manualQrMode, availableQrModes, effectiveTargetFormat]);

  const activeQrOption = useMemo(
    () => qrOptions.find((o) => o.mode === activeQrMode) ?? qrOptions[0] ?? null,
    [qrOptions, activeQrMode],
  );

  useEffect(() => {
    const qrPayload = activeQrOption?.payload ?? '';
    if (!qrPayload) {
      setQrSvgDataUri('');
      setLoadingQr(false);
      return;
    }
    let cancelled = false;
    setLoadingQr(true);
    void import('@/lib/qr-svg')
      .then(({ qrSvg }) => {
        const uri = qrSvg.toDataUri(qrPayload, {
          margin: 2,
          width: 152,
          errorCorrectionLevel: 'M',
          color: { dark: '#111827', light: '#ffffff' },
        });
        if (!cancelled) {
          setQrSvgDataUri(uri);
        }
      })
      .catch(() => {
        if (!cancelled) setQrSvgDataUri('');
      })
      .finally(() => {
        if (!cancelled) setLoadingQr(false);
      });
    return () => {
      cancelled = true;
    };
  }, [activeQrOption?.payload]);

  if (!data) return null;

  const t = (k: string) => translate(locale, k);

  const handleSelectQrMode = (mode: SubscriptionQrMode) => {
    setManualQrMode(mode);
    writeStoredQrMode(mode);
  };

  const handleCopy = async () => {
    let url = (revealed?.subscribeUrl || '').trim();
    if (!url) {
      try {
        const res = await SubscriptionsApi.revealPublishURL(data.profileId);
        setRevealed(res);
        url = (res.subscribeUrl || '').trim();
      } catch {
        return;
      }
    }
    if (!url) return;
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      try {
        await navigator.clipboard.writeText(url);
      } catch {
        // ignore restricted clipboard errors
      }
    }
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1600);
  };

  const modeBadge =
    data.publishMode === 'cloudflare_worker'
      ? 'Cloudflare Workers'
      : data.publishMode === 'sftp_static'
        ? 'SFTP'
        : data.publishMode || '';

  return (
    <div
      data-testid="agent-sub-delivery-card"
      data-profile-id={data.profileId}
      className="flex min-w-0 max-w-full flex-col gap-2.5 rounded-[12px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-3 shadow-[var(--rh-shadow-card)]"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
          <CheckCircle2Icon className="h-4 w-4 shrink-0 text-[var(--rh-success)]" aria-hidden="true" />
          <span className="truncate">{data.profileName}</span>
          {typeof data.publishVersion === 'number' && data.publishVersion > 0 && (
            <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
              v{data.publishVersion}
            </Badge>
          )}
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-1">
          {modeBadge && (
            <Badge variant="primary" className="px-1.5 py-0 text-[10px]">
              {modeBadge}
            </Badge>
          )}
          {typeof data.nodeCount === 'number' && (
            <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
              {data.nodeCount} nodes
            </Badge>
          )}
        </div>
      </div>

      <div className="flex flex-wrap items-start gap-3 rounded-[9px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 p-2.5">
        <div className="flex w-[164px] shrink-0 flex-col items-center gap-1.5">
          <div className="flex h-[152px] w-[152px] items-center justify-center rounded-[var(--rh-radius-sm)] bg-white p-1.5 shadow-xs">
            {qrSvgDataUri ? (
              <img
                src={qrSvgDataUri}
                alt={t('sub.publish.qrAlt')}
                width={140}
                height={140}
                data-testid="agent-sub-delivery-qr"
                data-qr-mode={activeQrMode}
                className="block h-[140px] w-[140px]"
              />
            ) : loadingQr || revealLoading ? (
              <Loader2Icon className="h-4 w-4 animate-spin text-[var(--rh-text-muted)]" />
            ) : (
              <span className="text-[11px] text-[var(--rh-text-muted)]">--</span>
            )}
          </div>

          <SubscriptionQrModeSwitcher
            locale={locale}
            options={qrOptions}
            activeMode={activeQrMode}
            onSelect={handleSelectQrMode}
            testIdPrefix="agent-sub-qr-mode"
            className="w-full"
          />
        </div>

        <div className="flex min-w-[180px] flex-1 flex-col justify-between gap-2 text-[11.5px]">
          <div className="flex flex-col gap-1">
            <span className="font-medium text-[var(--rh-text-primary)]">
              {t('sub.publish.deliveryReadyTitle')}
            </span>
            {data.maskedUrl && (
              <span
                className="mono break-all text-[10.5px] text-[var(--rh-text-secondary)]"
                data-testid="agent-sub-delivery-masked-url"
              >
                {stripCjkInMono(data.maskedUrl)}
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              type="button"
              size="xs"
              variant="primary"
              data-testid="agent-sub-delivery-copy-btn"
              onClick={() => void handleCopy()}
            >
              {copied ? <CheckIcon className="h-3 w-3" /> : <CopyIcon className="h-3 w-3" />}
              <span>{copied ? t('sub.publish.copiedBtn') : t('sub.publish.copyLinkBtn')}</span>
            </Button>
            {onOpenProxy && (
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="agent-sub-delivery-open-proxy-btn"
                onClick={onOpenProxy}
              >
                <span>{t('sub.publish.goProxyManualUpdateBtn')}</span>
                <ArrowUpRightIcon className="h-3 w-3" aria-hidden="true" />
              </Button>
            )}
          </div>
        </div>
      </div>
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
  showRegenerate?: boolean;
  onCopy: (text: string) => void;
  onRegenerate?: (message: UIMessage) => void;
  onRewind: (message: UIMessage) => void;
  onFork: (messageId: string) => void;
  onJumpToHost?: (hostId: string) => boolean | void;
  onOpenSubscriptions?: () => void;
  onOpenProxy?: () => void;
  onOpenSpeedtest?: (nodeId?: string) => void;
  onOpenRouteTrace?: (targetId?: string) => void;
  onOpenConfigDrawer?: (req: ConfigDrawerOpenRequest) => void;
  onOpenSettingsAi?: () => void;
  onSelectQuickPrompt?: (prompt: string) => void;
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
  | { kind: 'system-init-check'; key: string; call: UIMessagePart; result?: UIMessagePart }
  | { kind: 'setup-wizard-card'; key: string; call: UIMessagePart; result?: UIMessagePart }
  | { kind: 'sub-delivery'; key: string; call: UIMessagePart; result?: UIMessagePart }
  | { kind: 'host-created'; key: string; call: UIMessagePart; result?: UIMessagePart }
  | { kind: 'runbook-sheet'; key: string; call: UIMessagePart; result?: UIMessagePart }
  | { kind: 'repair-diff'; key: string; call: UIMessagePart; result?: UIMessagePart }
  | { kind: 'speedtest-card'; key: string; call: UIMessagePart; result?: UIMessagePart }
  | { kind: 'routetrace-card'; key: string; call: UIMessagePart; result?: UIMessagePart }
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
  showRegenerate = false,
  onCopy,
  onRegenerate,
  onRewind,
  onFork,
  onJumpToHost,
  onOpenSubscriptions,
  onOpenProxy,
  onOpenSpeedtest,
  onOpenRouteTrace,
  onOpenConfigDrawer,
  onOpenSettingsAi,
  onSelectQuickPrompt,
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
      if (isSystemInitCheckPart(call, res)) {
        segments.push({
          kind: 'system-init-check',
          key: call.toolCallId || `init-${fallbackIdx}`,
          call,
          result: res,
        });
        return;
      }
      if (isSetupWizardCardPart(call, res)) {
        segments.push({
          kind: 'setup-wizard-card',
          key: call.toolCallId || `setup-card-${fallbackIdx}`,
          call,
          result: res,
        });
        return;
      }
      if (isSubPublishDeliveryPart(call, res)) {
        segments.push({
          kind: 'sub-delivery',
          key: call.toolCallId || `sub-delivery-${fallbackIdx}`,
          call,
          result: res,
        });
        return;
      }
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
      if (isChatSpeedtestPart(call)) {
        segments.push({
          kind: 'speedtest-card',
          key: call.toolCallId || `spd-${fallbackIdx}`,
          call,
          result: res,
        });
        return;
      }
      if (isChatRouteTracePart(call)) {
        segments.push({
          kind: 'routetrace-card',
          key: call.toolCallId || `rtr-${fallbackIdx}`,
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
          <div className="flex shrink-0 items-center gap-0.5">
            <UserCopyLeafButton
              msgId={msg.id}
              text={displayUserText}
              locale={locale}
              onCopy={onCopy}
            />
            <UserRewindLeafButton msg={msg} locale={locale} onRewind={onRewind} />
          </div>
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
          case 'system-init-check':
            return (
              <SystemInitCheckCard
                key={seg.key}
                resultPart={seg.result}
                locale={locale}
                onOpenConfigDrawer={onOpenConfigDrawer}
                onOpenSettingsAi={onOpenSettingsAi}
              />
            );
          case 'setup-wizard-card':
            return (
              <Suspense key={seg.key} fallback={null}>
                <LazyInlineSetupWizardCard
                  resultPart={seg.result}
                  sessionId={msg.sessionId}
                  locale={locale}
                  onOpenSetupSession={onOpenConfigDrawer}
                  onSendQuickPrompt={onSelectQuickPrompt}
                />
              </Suspense>
            );
          case 'sub-delivery':
            return (
              <SubscriptionDeliveryCard
                key={seg.key}
                callPart={seg.call}
                resultPart={seg.result}
                locale={locale}
                onOpenProxy={onOpenProxy}
              />
            );
          case 'host-created':
            return (
              <Suspense key={seg.key} fallback={null}>
                <LazyHostCreatedInlinePill
                  callPart={seg.call}
                  resultPart={seg.result}
                  locale={locale}
                  onJumpToHost={onJumpToHost}
                />
              </Suspense>
            );
          case 'runbook-sheet':
            return (
              <Suspense key={seg.key} fallback={null}>
                <LazyRunbookSheetCard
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
              </Suspense>
            );
          case 'repair-diff':
            return (
              <Suspense key={seg.key} fallback={null}>
                <LazyRepairDiffCard
                  callPart={seg.call}
                  resultPart={seg.result}
                  locale={locale}
                />
              </Suspense>
            );
          case 'speedtest-card':
            return (
              <Suspense key={seg.key} fallback={null}>
                <LazyChatSpeedtestCard
                  callPart={seg.call}
                  resultPart={seg.result}
                  locale={locale}
                  onOpenSpeedtest={onOpenSpeedtest}
                  onOpenRouteTrace={onOpenRouteTrace}
                />
              </Suspense>
            );
          case 'routetrace-card':
            return (
              <Suspense key={seg.key} fallback={null}>
                <LazyChatRouteTraceCard
                  callPart={seg.call}
                  resultPart={seg.result}
                  locale={locale}
                  onOpenRouteTrace={onOpenRouteTrace}
                />
              </Suspense>
            );
          case 'tool-trace':
            return (
              <Suspense key={seg.key} fallback={null}>
                <LazyToolTraceCollapsible
                  toolCalls={seg.calls}
                  toolResults={seg.results}
                  locale={locale}
                  isOlderTurn={isOlderTurn}
                  isStreaming={isTurnStreaming && isLastSeg}
                />
              </Suspense>
            );
          case 'approval':
            return (
              <Suspense key={seg.key} fallback={null}>
                <LazyHitlApprovalCard
                  part={seg.part}
                  locale={locale}
                  onApprove={onApproveHitl}
                  onReject={onRejectHitl}
                  onRetryHost={onRetryHost}
                />
              </Suspense>
            );
          case 'secret-input':
            return seg.part.secretPrompt && hasSecretResolver ? (
              <Suspense key={seg.key} fallback={null}>
                <LazyInlineVaultInputCard
                  prompt={seg.part.secretPrompt}
                  locale={locale}
                  credentials={credentials}
                  onResolve={onResolveSecretInput}
                />
              </Suspense>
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
          showRegenerate={showRegenerate}
          onCopy={onCopy}
          onRegenerate={onRegenerate}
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
  restoreScrollNonce,
  initialScrollTop,
}: {
  sessionId?: string;
  userMsgCount: number;
  messageCount: number;
  lastMsgFingerprint: string;
  streaming: boolean;
  restoreScrollNonce?: number;
  initialScrollTop?: number;
}): null {
  const { isAtBottom, escapedFromLock, scrollToBottom, scrollElementRef } =
    useChatContainerContext();
  const prevSessionIdRef = useRef<string | undefined>(sessionId);
  const prevUserCountRef = useRef<number>(userMsgCount);
  const prevRestoreNonceRef = useRef<number | undefined>(restoreScrollNonce);

  useEffect(() => {
    if (
      restoreScrollNonce !== undefined &&
      restoreScrollNonce !== prevRestoreNonceRef.current
    ) {
      prevRestoreNonceRef.current = restoreScrollNonce;
      if (typeof initialScrollTop === 'number' && initialScrollTop >= 0 && scrollElementRef.current) {
        scrollElementRef.current.scrollTop = initialScrollTop;
      }
    }
  }, [initialScrollTop, restoreScrollNonce, scrollElementRef]);

  useEffect(() => {
    const switchedSession = prevSessionIdRef.current !== sessionId;
    const sentNewUserPrompt = userMsgCount > prevUserCountRef.current;
    prevSessionIdRef.current = sessionId;
    prevUserCountRef.current = userMsgCount;

    if (switchedSession || sentNewUserPrompt || messageCount === 0) {
      void scrollToBottom('instant');
      return;
    }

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
  restoreScrollNonce,
  initialScrollTop,
  onScrollSnapshot,
  locale,
  onCopy,
  onRegenerate,
  onDismissStreamError,
  onRetryLastTurn,
  onRewind,
  onRetry,
  onFork,
  onSelectQuickPrompt,
  onJumpToHost,
  onOpenSubscriptions,
  onOpenProxy,
  onOpenSpeedtest,
  onOpenRouteTrace,
  onOpenConfigDrawer,
  onOpenSettingsAi,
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

  const callbacksRef = useRef({
    onCopy,
    onRegenerate,
    onRewind,
    onRetry,
    onFork,
    onSelectQuickPrompt,
    onJumpToHost,
    onOpenSubscriptions,
    onOpenProxy,
    onOpenSpeedtest,
    onOpenRouteTrace,
    onOpenConfigDrawer,
    onOpenSettingsAi,
    onChoiceResolved,
    onResolveSecretInput,
    onApproveHitl,
    onRejectHitl,
    onRetryHost,
  });
  callbacksRef.current = {
    onCopy,
    onRegenerate,
    onRewind,
    onRetry,
    onFork,
    onSelectQuickPrompt,
    onJumpToHost,
    onOpenSubscriptions,
    onOpenProxy,
    onOpenSpeedtest,
    onOpenRouteTrace,
    onOpenConfigDrawer,
    onOpenSettingsAi,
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

  const stableOnOpenProxy = useCallback(() => {
    callbacksRef.current.onOpenProxy?.();
  }, []);

  const stableOnOpenSpeedtest = useCallback((nodeId?: string) => {
    callbacksRef.current.onOpenSpeedtest?.(nodeId);
  }, []);

  const stableOnOpenRouteTrace = useCallback((targetId?: string) => {
    callbacksRef.current.onOpenRouteTrace?.(targetId);
  }, []);

  const stableOnOpenConfigDrawer = useCallback((req: ConfigDrawerOpenRequest) => {
    callbacksRef.current.onOpenConfigDrawer?.(req);
  }, []);

  const stableOnOpenSettingsAi = useCallback(() => {
    callbacksRef.current.onOpenSettingsAi?.();
  }, []);

  const stableOnSelectQuickPrompt = useCallback((prompt: string) => {
    callbacksRef.current.onSelectQuickPrompt?.(prompt);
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
  const stableOnRegenerate = useCallback((message: UIMessage) => {
    if (anyStreamingRef.current) return;
    callbacksRef.current.onRegenerate?.(message);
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
      <ChatContainerRoot
        settleKey={sessionId}
        onScrollSnapshot={onScrollSnapshot}
        className="flex min-h-0 flex-1 flex-col overflow-hidden"
      >
      <ChatScrollSynchronizer
        sessionId={sessionId}
        userMsgCount={userMsgCount}
        messageCount={messages.length}
        lastMsgFingerprint={lastMsgFingerprint}
        streaming={streaming}
        restoreScrollNonce={restoreScrollNonce}
        initialScrollTop={initialScrollTop}
      />

      <ChatContainerContent
        viewportTestId="agent-message-scroll"
        className={
          isWorkspace
            ? 'mx-auto w-full max-w-[780px] gap-6 px-5 pt-7 pb-6'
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
              showRegenerate={!isOlderTurn && msg.role === 'assistant' && Boolean(onRegenerate)}
              onCopy={stableOnCopy}
              onRegenerate={onRegenerate ? stableOnRegenerate : undefined}
              onRewind={stableOnRewind}
              onFork={stableOnFork}
              onJumpToHost={onJumpToHost ? stableOnJumpToHost : undefined}
              onOpenSubscriptions={onOpenSubscriptions ? stableOnOpenSubscriptions : undefined}
              onOpenProxy={onOpenProxy ? stableOnOpenProxy : undefined}
              onOpenSpeedtest={onOpenSpeedtest ? stableOnOpenSpeedtest : undefined}
              onOpenRouteTrace={onOpenRouteTrace ? stableOnOpenRouteTrace : undefined}
              onOpenConfigDrawer={onOpenConfigDrawer ? stableOnOpenConfigDrawer : undefined}
              onOpenSettingsAi={onOpenSettingsAi ? stableOnOpenSettingsAi : undefined}
              onSelectQuickPrompt={onSelectQuickPrompt ? stableOnSelectQuickPrompt : undefined}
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
            <span className="min-w-0 flex-1 break-words">{streamError}</span>
            <div className="flex shrink-0 items-center gap-1">
              {onRetryLastTurn && !streaming && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="agent-stream-error-retry-btn"
                  onClick={onRetryLastTurn}
                  className="h-6 gap-1 border-[var(--rh-danger-border)] bg-[var(--rh-bg-surface)] px-2 text-[11px] text-[var(--rh-danger)] hover:bg-[var(--rh-danger-soft)]"
                >
                  <RefreshCwIcon className="h-3 w-3" aria-hidden="true" />
                  <span>{t('agent.drawer.retryAction')}</span>
                </Button>
              )}
              {onDismissStreamError && (
                <button
                  type="button"
                  aria-label={t('agent.drawer.dismiss')}
                  data-testid="agent-stream-error-dismiss-btn"
                  onClick={onDismissStreamError}
                  className="inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded hover:bg-black/10"
                >
                  <XIcon className="h-3.5 w-3.5" aria-hidden="true" />
                </button>
              )}
            </div>
          </div>
        )}

        <ChatContainerScrollAnchor />
      </ChatContainerContent>

      <ScrollButton
        label={t('core.agent.scrollToBottom')}
        aria-label={t('core.agent.scrollToBottom')}
        streaming={streaming}
        streamingLabel={t('agent.scroll.newOutput')}
        data-testid="agent-scroll-to-bottom-btn"
      />
    </ChatContainerRoot>
    </AnyStreamingStoreContext.Provider>
  );
}

export const AgentMessageList = memo(AgentMessageListImpl);
AgentMessageList.displayName = 'AgentMessageList';
