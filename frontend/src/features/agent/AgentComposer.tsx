import {
  AlertTriangleIcon,
  ArrowUpIcon,
  ChevronDownIcon,
  ChevronUpIcon,
  ListOrderedIcon,
  ListPlusIcon,
  Loader2Icon,
  LockIcon,
  PencilIcon,
  PlusIcon,
  ShieldCheckIcon,
  SparklesIcon,
  SquareIcon,
  XIcon,
  ZapIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import {
  Badge,
  Button,
  Popover,
  PopoverPopup,
  PopoverTrigger,
  PromptInput,
  PromptInputAction,
  PromptInputActions,
  PromptInputTextarea,
  ScrollArea,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
} from '@/components/ui';
import type {
  AgentContextRef,
  AirlockHit,
  AirlockPreviewResult,
  MagpieStatus,
  ModelsDevCatalog,
} from '@/lib/agent-types';
import {
  AgentApi,
  detectRuntimeMode,
  previewPromptAirlockStandalone,
  type HostRecord,
} from '@/lib/bridge';
import { translate, translateWithFallback } from '@/lib/i18n';
import {
  normalizeAgentAutonomy,
  type AgentAutonomyMode,
  type Settings,
} from '@/lib/settings-schema';
import { ModelPickerPopover } from './ModelPickerPopover';
import { toStrictAsciiMono } from '@/lib/runbook-utils';

export type CanonicalAutonomyMode = AgentAutonomyMode;
export { normalizeAgentAutonomy };

export interface AgentComposerSendOptions {
  sealSuspicious?: boolean;
  previewDisplayText?: string;
  previewAirlockHits?: AirlockHit[];
}

export interface AgentQueuedPrompt {
  id: string;
  text: string;
  displayText?: string;
  sealSuspicious?: boolean;
  airlockHits?: AirlockHit[];
  contextRefs: AgentContextRef[];
  createdAt: number;
}

export interface AgentComposerProps {
  settings: Settings;
  locale: string;
  mode?: 'drawer' | 'workspace';
  /** Optional controlled draft (used by isolated unit tests); omit to isolate typing state locally */
  draft?: string;
  /** External prompt seed to prefill or clear local draft without lifting keystrokes into AgentDrawer */
  draftSeed?: { nonce: number; text: string } | null;
  contextRefs: AgentContextRef[];
  activeHost?: HostRecord | null;
  hosts: HostRecord[];
  workflows?: Array<{ id: string; name: string }>;
  magpie: MagpieStatus | null;
  catalog: ModelsDevCatalog | null;
  selectedProviderId: string;
  selectedModelId: string;
  streaming: boolean;
  sending?: boolean;
  focusTick?: number;
  /** Show lightweight `/flow` distill pill when current session has successful ops tools */
  canDistillSession?: boolean;
  /** Per-session FIFO queued prompts awaiting dispatch */
  queuedPrompts?: AgentQueuedPrompt[];
  /** True when auto-dispatch is paused (e.g. awaiting approval/error/abort) while items remain */
  queuePaused?: boolean;
  onDraftChange?: (val: string) => void;
  onAddContextRef: (ref: AgentContextRef) => void;
  onRemoveContextRef: (id: string) => void;
  onDismissActiveHost?: (hostId: string) => void;
  onSelectModel: (providerId: string, modelId: string) => void;
  onChangeAutonomy: (next: CanonicalAutonomyMode) => void;
  onOpenCapabilitiesModal: () => void;
  onOpenAgentSettings: () => void;
  onSend: (draftText?: string, opts?: AgentComposerSendOptions) => void;
  onStop: () => void;
  /** Enqueue a prompt while the Agent is running (default Enter while running) */
  onQueuePrompt?: (draftText: string, opts?: AgentComposerSendOptions) => void;
  /** Atomically interrupt current run & immediately steer (Ctrl/Cmd+Enter while running) */
  onSteerNow?: (draftText: string, opts?: AgentComposerSendOptions) => void;
  /** Immediately interrupt & send a specific queued item */
  onSendQueuedNow?: (queueId: string) => void;
  /** Pull a queued item back into the composer for editing */
  onEditQueued?: (queueId: string) => void;
  onMoveQueued?: (queueId: string, direction: 'up' | 'down') => void;
  onRemoveQueued?: (queueId: string) => void;
  onClearQueue?: () => void;
  /** Manually send the head queued item when idle/paused */
  onSendNextQueued?: () => void;
}

interface MentionCandidate {
  ref: AgentContextRef;
  display: string;
  meta: string;
  searchKey: string;
}

function AgentComposerImpl({
  settings,
  locale,
  mode = 'drawer',
  draft: controlledDraft,
  draftSeed = null,
  contextRefs,
  activeHost,
  hosts,
  workflows = [],
  magpie,
  catalog,
  selectedProviderId,
  selectedModelId,
  streaming,
  sending = false,
  focusTick = 0,
  canDistillSession = false,
  queuedPrompts = [],
  queuePaused = false,
  onDraftChange,
  onAddContextRef,
  onRemoveContextRef,
  onDismissActiveHost,
  onSelectModel,
  onChangeAutonomy,
  onOpenCapabilitiesModal,
  onOpenAgentSettings,
  onSend,
  onStop,
  onQueuePrompt,
  onSteerNow,
  onSendQueuedNow,
  onEditQueued,
  onMoveQueued,
  onRemoveQueued,
  onClearQueue,
  onSendNextQueued,
}: AgentComposerProps): React.ReactElement {
  const isWorkspace = mode === 'workspace';
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const isControlled = controlledDraft !== undefined;
  const [localDraft, setLocalDraft] = useState<string>(() => draftSeed?.text ?? '');
  const lastSeedNonceRef = useRef<number | null>(draftSeed?.nonce ?? null);
  const draft = isControlled ? controlledDraft : localDraft;

  const [ctxOpen, setCtxOpen] = useState(false);
  const [mentionQuery, setMentionQuery] = useState<string | null>(null);
  const [mentionRange, setMentionRange] = useState<{ start: number; end: number } | null>(null);
  const [mentionIndex, setMentionIndex] = useState(0);
  const [slashDismissed, setSlashDismissed] = useState(false);
  const [slashIndex, setSlashIndex] = useState(0);
  const [suspiciousGateOpen, setSuspiciousGateOpen] = useState(false);
  const [pendingSuspiciousAction, setPendingSuspiciousAction] = useState<'send' | 'queue' | 'steer'>(
    'send',
  );
  const [remoteAirlock, setRemoteAirlock] = useState<{
    raw: string;
    result: AirlockPreviewResult;
  } | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const mentionOptionRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const isComposingRef = useRef(false);
  const blurTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    if (isControlled || !draftSeed) return;
    if (lastSeedNonceRef.current === draftSeed.nonce) return;
    lastSeedNonceRef.current = draftSeed.nonce;
    setLocalDraft(draftSeed.text);
  }, [isControlled, draftSeed]);

  const localAirlockPreview = useMemo<AirlockPreviewResult>(
    () => previewPromptAirlockStandalone(draft),
    [draft],
  );

  useEffect(() => {
    setSuspiciousGateOpen(false);
    if (!draft.trim()) {
      setRemoteAirlock(null);
      return;
    }
    if (detectRuntimeMode() === 'standalone') {
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(() => {
      void AgentApi.previewPromptSecrets(draft)
        .then((res) => {
          if (!cancelled) {
            setRemoteAirlock({ raw: draft, result: res });
          }
        })
        .catch(() => {
        });
    }, 180);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [draft]);

  const airlockPreview =
    remoteAirlock && remoteAirlock.raw === draft ? remoteAirlock.result : localAirlockPreview;
  const highConfidenceHits = useMemo(
    () => airlockPreview.hits.filter((h) => h.confidence === 'high'),
    [airlockPreview],
  );
  const suspiciousHits = useMemo(
    () => airlockPreview.hits.filter((h) => h.confidence === 'suspicious'),
    [airlockPreview],
  );
  const needsSuspiciousIntercept = Boolean(airlockPreview.hasSuspicious);

  const cancelMentionBlurTimer = () => {
    if (blurTimerRef.current !== null) {
      clearTimeout(blurTimerRef.current);
      blurTimerRef.current = null;
    }
  };

  useEffect(() => () => cancelMentionBlurTimer(), []);

  const updateDraft = (nextVal: string) => {
    if (!isControlled) {
      setLocalDraft(nextVal);
    }
    onDraftChange?.(nextVal);
  };

  const capabilityEntries = Object.values(settings.agent.capabilities);
  const totalCaps = capabilityEntries.length;
  const activeCaps = capabilityEntries.filter(Boolean).length;

  useEffect(() => {
    if (focusTick > 0) {
      textareaRef.current?.focus();
    }
  }, [focusTick]);

  const baseMentionCandidates = useMemo<MentionCandidate[]>(() => {
    const items: MentionCandidate[] = [];
    for (const h of hosts) {
      items.push({
        ref: { type: 'host', id: `host:${h.id}`, label: h.name, hostId: h.id },
        display: `@${h.name}`,
        meta: toStrictAsciiMono(h.host),
        searchKey: `${h.name} ${h.id} ${h.host} ${h.region}`.toLowerCase(),
      });
    }
    for (const wf of workflows) {
      items.push({
        ref: {
          type: 'flow',
          id: `flow:${wf.id}`,
          label: `flow:${wf.id}`,
          slug: wf.id,
          path: wf.id,
        },
        display: `@flow:${wf.id}`,
        meta: 'flow',
        searchKey: `${wf.name} ${wf.id} flow workflow`.toLowerCase(),
      });
    }
    items.push({
      ref: {
        type: 'settings',
        id: 'settings.json',
        label: 'settings.json',
        path: '~/.routehelm/settings.json',
      },
      display: '@settings.json',
      meta: 'config',
      searchKey: 'settings.json config settings',
    });
    return items;
  }, [hosts, workflows]);

  const mentionCandidates = useMemo<MentionCandidate[]>(() => {
    if (mentionQuery === null) return [];
    const q = mentionQuery.trim().toLowerCase();
    if (!q) return baseMentionCandidates;
    return baseMentionCandidates.filter((item) => item.searchKey.includes(q));
  }, [baseMentionCandidates, mentionQuery]);

  const clampedMentionIdx =
    mentionCandidates.length > 0 ? Math.min(mentionIndex, mentionCandidates.length - 1) : 0;

  const updateMentionFromText = (val: string, caret: number) => {
    const before = val.slice(0, caret);
    if (before.indexOf('@') < 0) {
      if (mentionQuery !== null) {
        setMentionQuery(null);
        setMentionRange(null);
      }
      return;
    }
    const m = before.match(/(?:^|[^a-zA-Z0-9._-])@([^\s@]*)$/);
    if (m) {
      const tokenLen = m[1].length + 1;
      setMentionQuery(m[1]);
      setMentionRange({ start: caret - tokenLen, end: caret });
      setMentionIndex(0);
    } else if (mentionQuery !== null) {
      setMentionQuery(null);
      setMentionRange(null);
    }
  };

  const applyMention = (candidate: MentionCandidate) => {
    onAddContextRef(candidate.ref);
    if (mentionRange) {
      const prefix = draft.slice(0, mentionRange.start);
      const suffix = draft.slice(mentionRange.end);
      const nextDraft = `${prefix}${suffix}`.replace(/[^\S\r\n]{2,}/g, ' ');
      updateDraft(nextDraft);
    }
    setMentionQuery(null);
    setMentionRange(null);
    requestAnimationFrame(() => {
      textareaRef.current?.focus();
    });
  };

  const isActiveRun = streaming || sending;
  const hasDraftText = draft.trim().length > 0;
  const canQueueOrSteer = Boolean(onQueuePrompt || onSteerNow);

  const clearComposerAfterSubmit = () => {
    if (!isControlled) {
      setLocalDraft('');
    }
    setMentionQuery(null);
    setMentionRange(null);
    setSlashDismissed(false);
    setSuspiciousGateOpen(false);
    setRemoteAirlock(null);
  };

  const buildAirlockSendOpts = (
    sealSuspicious?: boolean,
  ): AgentComposerSendOptions | undefined => {
    const hasPreviewSecrets = Boolean(
      airlockPreview.hasSecrets && airlockPreview.displayText && airlockPreview.displayText !== draft,
    );
    if (sealSuspicious === undefined && !hasPreviewSecrets) {
      return undefined;
    }
    const opts: AgentComposerSendOptions = {};
    if (sealSuspicious !== undefined) {
      opts.sealSuspicious = sealSuspicious;
    }
    if (hasPreviewSecrets) {
      opts.previewDisplayText = airlockPreview.displayText.trim();
      if (highConfidenceHits.length > 0) {
        opts.previewAirlockHits = highConfidenceHits;
      }
    }
    return opts;
  };

  const dispatchSubmitAction = (
    trimmed: string,
    action: 'send' | 'queue' | 'steer',
    sendOpts?: AgentComposerSendOptions,
  ) => {
    clearComposerAfterSubmit();
    if (action === 'queue' && isActiveRun && onQueuePrompt) {
      if (sendOpts) onQueuePrompt(trimmed, sendOpts);
      else onQueuePrompt(trimmed);
      return;
    }
    if (action === 'steer' && isActiveRun && onSteerNow) {
      if (sendOpts) onSteerNow(trimmed, sendOpts);
      else onSteerNow(trimmed);
      return;
    }
    if (sendOpts) onSend(trimmed, sendOpts);
    else onSend(trimmed);
  };

  const handleConfirmSuspiciousSend = (sealSuspicious: boolean) => {
    const trimmed = draft.trim();
    if (!trimmed) return;
    const action = isActiveRun ? pendingSuspiciousAction : 'send';
    dispatchSubmitAction(trimmed, action, buildAirlockSendOpts(sealSuspicious));
  };

  const triggerSend = () => {
    const trimmed = draft.trim();
    if (!trimmed) return;
    const action: 'send' | 'queue' | 'steer' = isActiveRun
      ? onQueuePrompt
        ? 'queue'
        : onSteerNow
          ? 'steer'
          : 'send'
      : 'send';
    if (isActiveRun && action === 'send') return;
    if (needsSuspiciousIntercept) {
      setPendingSuspiciousAction(action);
      setSuspiciousGateOpen(true);
      return;
    }
    dispatchSubmitAction(trimmed, action, buildAirlockSendOpts(undefined));
  };

  const triggerSteerNow = () => {
    const trimmed = draft.trim();
    if (!trimmed) return;
    const action: 'send' | 'queue' | 'steer' = isActiveRun
      ? onSteerNow
        ? 'steer'
        : onQueuePrompt
          ? 'queue'
          : 'send'
      : 'send';
    if (isActiveRun && action === 'send') return;
    if (needsSuspiciousIntercept) {
      setPendingSuspiciousAction(action);
      setSuspiciousGateOpen(true);
      return;
    }
    dispatchSubmitAction(trimmed, action, buildAirlockSendOpts(undefined));
  };

  const trimmedSlashDraft = draft.trimStart();
  const slashQuery =
    !slashDismissed &&
    mentionQuery === null &&
    trimmedSlashDraft.startsWith('/') &&
    !trimmedSlashDraft.includes(' ') &&
    !trimmedSlashDraft.includes('\n')
      ? trimmedSlashDraft.toLowerCase()
      : null;

  const slashCandidates = useMemo(() => {
    if (slashQuery === null) return [];
    const all = [
      {
        id: 'flow',
        command: '/flow',
        testId: 'agent-slash-option-flow',
        desc: translate(locale, 'agent.flow.slashDesc'),
      },
      {
        id: 'init',
        command: '/init',
        testId: 'agent-slash-option-init',
        desc: translateWithFallback(
          locale,
          'core.agent.slash.initDesc',
          '只读检查外部服务连接器与探针面板就绪状态（不消耗模型 Token）',
          'Read-only check of external connectors and Probe Panel status (0 LLM tokens)',
        ),
      },
    ];
    return all.filter((item) => item.command.startsWith(slashQuery));
  }, [locale, slashQuery]);

  const showSlashMenu = slashCandidates.length > 0;
  const clampedSlashIdx =
    slashCandidates.length > 0 ? Math.min(slashIndex, slashCandidates.length - 1) : 0;

  useEffect(() => {
    if (mentionQuery === null || mentionCandidates.length === 0) return;
    mentionOptionRefs.current[clampedMentionIdx]?.scrollIntoView?.({ block: 'nearest' });
  }, [mentionQuery, clampedMentionIdx, mentionCandidates.length]);

  const executeSlashCommand = (cmd: string) => {
    if (streaming || sending) return;
    if (!isControlled) {
      setLocalDraft('');
    }
    setSlashDismissed(false);
    setSlashIndex(0);
    setMentionQuery(null);
    setMentionRange(null);
    onSend(cmd);
  };

  const executeSlashFlow = () => executeSlashCommand('/flow');

  const showActiveHostPill = Boolean(
    activeHost && !contextRefs.some((r) => r.hostId === activeHost.id || r.id === `host:${activeHost.id}`),
  );
  const hasContextChips = showActiveHostPill || contextRefs.length > 0;
  const addCtxLabel = t('core.agent.composer.addContext').replace(/^\+\s*/, '');
  const normalizedAutonomy = normalizeAgentAutonomy(settings.agent.autonomy);
  const autonomyLabel = (mode: CanonicalAutonomyMode): string => {
    if (mode === 'auto_ops') {
      return translateWithFallback(locale, 'core.agent.autonomy.autoOps', '自动运维', 'Auto Ops');
    }
    if (mode === 'strict') {
      return translateWithFallback(locale, 'core.agent.autonomy.strict', '严格确认', 'Strict');
    }
    return translateWithFallback(locale, 'core.agent.autonomy.smart', '智能免打扰', 'Smart');
  };
  const autonomyTooltip =
    normalizedAutonomy === 'auto_ops'
      ? translateWithFallback(
          locale,
          'core.agent.autonomy.autoOpsDesc',
          '只读检查与常规可逆单机变更全自动执行并留痕备份；高危删除、凭据安全与多机批量写入依然严格拦截确认。',
          'Auto-runs read-only checks and routine reversible single-host ops with backups; destructive, credential, security, and multi-host writes still require confirmation.',
        )
      : normalizedAutonomy === 'strict'
        ? translateWithFallback(
            locale,
            'core.agent.autonomy.strictDesc',
            '只读检查自动放行；常规单机写入先弹窗确认（支持批准后本会话免批该主机）；高危操作始终严格确认。',
            'Auto-runs read-only checks; asks before routine single-host writes (with optional session grant for that host); always confirms high-risk operations.',
          )
        : translateWithFallback(
            locale,
            'core.agent.autonomy.smartDesc',
            '只读检查与常规可逆单机操作自动放行免打扰（文件写入自动留 .bak 备份）；仅高危删除、凭据安全、重启断网与多机批量写入弹窗确认。',
            'Auto-runs read-only checks and routine reversible single-host ops (with .bak backups); only confirms destructive, credential, power/firewall, or multi-host writes.',
          );

  return (
    <div
      className={
        isWorkspace
          ? 'relative shrink-0 border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] px-5 pt-2.5 pb-5'
          : 'relative shrink-0 bg-[var(--rh-bg-surface)] px-2.5 pt-1.5 pb-2.5'
      }
      data-testid="agent-composer"
    >
      <div className={isWorkspace ? 'relative mx-auto w-full max-w-[780px]' : 'relative'}>
      {canDistillSession && !streaming && !sending && (
        <div className="mb-1.5 flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            data-testid="agent-distill-flow-pill"
            onClick={executeSlashFlow}
            className="inline-flex max-w-full cursor-pointer items-center gap-1.5 rounded-full border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]/55 px-2.5 py-0.5 text-[11px] font-medium text-[var(--rh-brand-text)] transition-colors hover:bg-[var(--rh-primary-soft)] motion-reduce:transition-none"
          >
            <SparklesIcon className="h-3 w-3 shrink-0" />
            <span className="mono shrink-0 font-semibold">/flow</span>
            <span className="truncate">
              {translateWithFallback(
                locale,
                'core.agent.slash.distillPill',
                '固化本次对话为流程',
                'Save session as playbook',
              ).replace(/^\/flow\s*/i, '')}
            </span>
          </button>
        </div>
      )}

      {showSlashMenu && (
        <div
          role="listbox"
          aria-label={translateWithFallback(locale, 'core.agent.slash.title', '快捷命令', 'Slash command')}
          data-testid="agent-slash-popover"
          onMouseDown={(e) => {
            e.preventDefault();
            cancelMentionBlurTimer();
          }}
          className="absolute right-0 bottom-full left-0 z-40 mb-1.5 overflow-hidden rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-1.5 shadow-[var(--rh-shadow-modal)]"
        >
          <div className="flex items-center justify-between gap-2 px-2 py-1 text-[11px] font-medium text-[var(--rh-text-muted)]">
            <span>{translateWithFallback(locale, 'core.agent.slash.title', '快捷命令', 'Slash command')}</span>
            {isActiveRun && (
              <span
                data-testid="agent-slash-busy-hint"
                className="text-[10.5px] text-[var(--rh-warning)]"
              >
                {t('agent.composer.slashBusyHint')}
              </span>
            )}
          </div>
          <div className="flex flex-col gap-0.5">
            {slashCandidates.map((cand, idx) => {
              const highlighted = idx === clampedSlashIdx;
              return (
                <button
                  key={cand.id}
                  type="button"
                  role="option"
                  aria-selected={highlighted}
                  aria-disabled={isActiveRun}
                  disabled={isActiveRun}
                  data-testid={cand.testId}
                  onMouseEnter={() => setSlashIndex(idx)}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    if (!isActiveRun) {
                      executeSlashCommand(cand.command);
                    }
                  }}
                  className={`flex w-full items-start gap-2 rounded-[var(--rh-radius-sm)] px-2.5 py-2 text-left text-[12px] transition-colors motion-reduce:transition-none ${
                    isActiveRun
                      ? 'cursor-not-allowed opacity-55'
                      : highlighted
                        ? 'cursor-pointer bg-[var(--rh-primary-soft)]'
                        : 'cursor-pointer hover:bg-[var(--rh-bg-subtle)]'
                  }`}
                >
                  <span className="mono shrink-0 font-semibold text-[var(--rh-brand-text)]">
                    {cand.command}
                  </span>
                  <span className="min-w-0 flex-1 text-[var(--rh-text-secondary)]">
                    {cand.desc}
                  </span>
                </button>
              );
            })}
          </div>
        </div>
      )}
      {mentionQuery !== null && (
        <div
          role="listbox"
          aria-label={t('core.agent.composer.mentionTitle')}
          data-testid="agent-mention-popover"
          onMouseDown={(e) => {
            e.preventDefault();
            cancelMentionBlurTimer();
          }}
          className="absolute right-0 bottom-full left-0 z-40 mb-1.5 overflow-hidden rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-1.5 shadow-[var(--rh-shadow-modal)]"
        >
          <div className="px-2 py-1 text-[11px] font-medium text-[var(--rh-text-muted)]">
            {t('core.agent.composer.mentionTitle')}
          </div>
          {mentionCandidates.length === 0 ? (
            <div className="px-2 py-2 text-[12px] text-[var(--rh-text-muted)]">
              {t('core.agent.composer.mentionEmpty')}
            </div>
          ) : (
            <div className="flex max-h-[212px] flex-col gap-0.5 overflow-y-auto pr-1">
              {mentionCandidates.map((cand, idx) => {
                const highlighted = idx === clampedMentionIdx;
                return (
                  <button
                    key={cand.ref.id}
                    ref={(el) => {
                      mentionOptionRefs.current[idx] = el;
                    }}
                    type="button"
                    role="option"
                    aria-selected={highlighted}
                    aria-label={`${t('core.agent.composer.attachHost')} ${cand.ref.label}`}
                    data-testid={`agent-mention-option-${cand.ref.id}`}
                    onMouseEnter={() => setMentionIndex(idx)}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      applyMention(cand);
                    }}
                    className={`flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2.5 py-1.5 text-left text-[12px] transition-colors motion-reduce:transition-none ${
                      highlighted
                        ? 'bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                        : 'text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-subtle)]'
                    }`}
                  >
                    <span className="truncate font-medium">{cand.display}</span>
                    <span className="mono shrink-0 text-[11px] text-[var(--rh-text-muted)]">
                      {cand.meta}
                    </span>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      )}

      {queuedPrompts.length > 0 && (
        <div
          data-testid="agent-queue-bar"
          className="mb-1.5 flex min-w-0 max-w-full flex-col gap-1 overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 p-1.5 text-[11px]"
        >
          <div className="flex min-w-0 items-center justify-between gap-1.5 px-1">
            <div className="flex min-w-0 items-center gap-1.5 font-medium text-[var(--rh-text-secondary)]">
              <ListOrderedIcon className="h-3 w-3 shrink-0 text-[var(--rh-agent-text)]" aria-hidden="true" />
              <span className="truncate">
                {t('agent.queue.title', { count: queuedPrompts.length })}
              </span>
            </div>
            <div className="flex shrink-0 items-center gap-1">
              {!isActiveRun && onSendNextQueued && (
                <Button
                  type="button"
                  size="xs"
                  variant="primary"
                  data-testid="agent-queue-send-next-btn"
                  onClick={onSendNextQueued}
                  className="h-5 px-1.5 text-[10px]"
                >
                  <ArrowUpIcon className="h-2.5 w-2.5" />
                  <span>{t('agent.queue.sendNextBtn')}</span>
                </Button>
              )}
              {onClearQueue && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid="agent-queue-clear-btn"
                  onClick={onClearQueue}
                  className="h-5 px-1.5 text-[10px] text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                >
                  {t('agent.queue.clearAll')}
                </Button>
              )}
            </div>
          </div>

          {queuePaused && !isActiveRun && (
            <div
              data-testid="agent-queue-paused-hint"
              className="rounded-[var(--rh-radius-sm)] bg-[var(--rh-warning-soft)]/55 px-2 py-0.5 text-[11px] leading-snug text-[var(--rh-warning-text)]"
            >
              {t('agent.queue.pausedHint')}
            </div>
          )}

          <div className="flex max-h-[120px] flex-col gap-1 overflow-y-auto">
            {queuedPrompts.map((item, idx) => {
              const queuePreviewText = item.displayText || item.text;
              return (
              <div
                key={item.id}
                data-testid={`agent-queue-item-${item.id}`}
                className="flex min-w-0 items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]/80 bg-[var(--rh-bg-surface)] px-2 py-1"
              >
                <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                  {idx + 1}.
                </span>
                <span
                  className="min-w-0 flex-1 truncate text-[11px] text-[var(--rh-text-primary)]"
                  title={queuePreviewText}
                >
                  {queuePreviewText}
                </span>
                {item.contextRefs.length > 0 && (
                  <Badge
                    variant="neutral"
                    title={t('agent.queue.refsCount', { count: item.contextRefs.length })}
                    aria-label={t('agent.queue.refsCount', { count: item.contextRefs.length })}
                    className="mono shrink-0 px-1 py-0 text-[10px]"
                  >
                    @{item.contextRefs.length}
                  </Badge>
                )}
                <div className="flex shrink-0 items-center gap-0.5">
                  {onMoveQueued && queuedPrompts.length > 1 && (
                    <>
                      <PromptInputAction tooltip={t('agent.queue.moveUp')}>
                        <Button
                          type="button"
                          size="icon"
                          variant="ghost"
                          disabled={idx === 0}
                          aria-label={t('agent.queue.moveUp')}
                          data-testid={`agent-queue-move-up-${item.id}`}
                          onClick={() => onMoveQueued(item.id, 'up')}
                          className="h-5 w-5 text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                        >
                          <ChevronUpIcon className="h-3 w-3" />
                        </Button>
                      </PromptInputAction>
                      <PromptInputAction tooltip={t('agent.queue.moveDown')}>
                        <Button
                          type="button"
                          size="icon"
                          variant="ghost"
                          disabled={idx === queuedPrompts.length - 1}
                          aria-label={t('agent.queue.moveDown')}
                          data-testid={`agent-queue-move-down-${item.id}`}
                          onClick={() => onMoveQueued(item.id, 'down')}
                          className="h-5 w-5 text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                        >
                          <ChevronDownIcon className="h-3 w-3" />
                        </Button>
                      </PromptInputAction>
                    </>
                  )}
                  {onSendQueuedNow && (
                    <PromptInputAction tooltip={t('agent.queue.sendNowTooltip')}>
                      <Button
                        type="button"
                        size="icon"
                        variant="ghost"
                        aria-label={t('agent.queue.sendNowTooltip')}
                        data-testid={`agent-queue-send-now-${item.id}`}
                        onClick={() => onSendQueuedNow(item.id)}
                        className="h-5 w-5 text-[var(--rh-brand-text)] hover:bg-[var(--rh-primary-soft)]"
                      >
                        <ZapIcon className="h-3 w-3" />
                      </Button>
                    </PromptInputAction>
                  )}
                  {onEditQueued && (
                    <PromptInputAction tooltip={t('agent.queue.editTooltip')}>
                      <Button
                        type="button"
                        size="icon"
                        variant="ghost"
                        aria-label={t('agent.queue.editTooltip')}
                        data-testid={`agent-queue-edit-${item.id}`}
                        onClick={() => onEditQueued(item.id)}
                        className="h-5 w-5 text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                      >
                        <PencilIcon className="h-2.5 w-2.5" />
                      </Button>
                    </PromptInputAction>
                  )}
                  {onRemoveQueued && (
                    <PromptInputAction tooltip={t('agent.queue.removeTooltip')}>
                      <Button
                        type="button"
                        size="icon"
                        variant="ghost"
                        aria-label={t('agent.queue.removeTooltip')}
                        data-testid={`agent-queue-remove-${item.id}`}
                        onClick={() => onRemoveQueued(item.id)}
                        className="h-5 w-5 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
                      >
                        <XIcon className="h-3 w-3" />
                      </Button>
                    </PromptInputAction>
                  )}
                </div>
              </div>
              );
            })}
          </div>
        </div>
      )}

      {airlockPreview.hasSecrets && (
        <div
          data-testid="agent-composer-airlock-bar"
          className="rh-airlock-bar mb-1.5 flex-wrap"
        >
          <div className="flex min-w-0 flex-1 items-center gap-1.5">
            <LockIcon
              className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]"
              aria-hidden="true"
            />
            <span className="min-w-0 leading-snug text-[var(--rh-text-secondary)]">
              {t('agent.airlock.previewSealed')}
            </span>
          </div>
          {highConfidenceHits.length > 0 && (
            <div className="flex shrink-0 flex-wrap items-center gap-1">
              {highConfidenceHits.map((hit, idx) => (
                <span
                  key={idx}
                  className="mono rounded border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-1.5 py-0 text-[11px] text-[var(--rh-text-muted)]"
                >
                  {toStrictAsciiMono(hit.hint || '****')}
                </span>
              ))}
            </div>
          )}
        </div>
      )}

      {suspiciousGateOpen && needsSuspiciousIntercept && (
        <div
          role="alert"
          data-testid="agent-composer-airlock-suspicious"
          className="rh-airlock-bar is-suspicious mb-1.5 flex-col items-stretch gap-2"
        >
          <div className="flex min-w-0 items-start justify-between gap-2">
            <div className="flex min-w-0 flex-1 items-start gap-1.5">
              <AlertTriangleIcon
                className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]"
                aria-hidden="true"
              />
              <span className="min-w-0 flex-1 leading-snug text-[var(--rh-text-primary)]">
                {t('agent.airlock.suspiciousWarn')}
              </span>
            </div>
            {suspiciousHits.length > 0 && (
              <div className="flex shrink-0 flex-wrap items-center gap-1">
                {suspiciousHits.map((hit, idx) => (
                  <span
                    key={idx}
                    className="mono rounded border border-[var(--rh-warning-border)] bg-[var(--rh-bg-surface)] px-1.5 py-0 text-[11px] text-[var(--rh-warning)]"
                  >
                    {toStrictAsciiMono(hit.hint || '****')}
                  </span>
                ))}
              </div>
            )}
          </div>
          <div className="flex flex-wrap items-center justify-end gap-1.5">
            <Button
              type="button"
              size="xs"
              variant="ghost"
              data-testid="agent-airlock-edit-btn"
              onClick={() => {
                setSuspiciousGateOpen(false);
                textareaRef.current?.focus();
              }}
              className="h-7 px-2.5 text-[12px]"
            >
              {translateWithFallback(locale, 'agent.airlock.editPromptBtn', '返回修改', 'Edit Message')}
            </Button>
            <Button
              type="button"
              size="xs"
              variant="outline"
              data-testid="agent-airlock-plain-send-btn"
              onClick={() => handleConfirmSuspiciousSend(false)}
              className="h-7 px-2.5 text-[12px]"
            >
              {translateWithFallback(
                locale,
                'agent.airlock.sendPlainBtn',
                '普通内容，原样发送',
                'Send as Plain Text',
              )}
            </Button>
            <Button
              type="button"
              size="xs"
              variant="primary"
              data-testid="agent-airlock-seal-send-btn"
              onClick={() => handleConfirmSuspiciousSend(true)}
              className="h-7 gap-1 px-3 text-[12px]"
            >
              <LockIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
              <span>
                {translateWithFallback(
                  locale,
                  'agent.airlock.sealAndSendBtn',
                  '设为密码封存并发送',
                  'Seal as Password & Send',
                )}
              </span>
            </Button>
          </div>
        </div>
      )}

      <PromptInput
        isLoading={isActiveRun}
        allowSubmitWhileLoading={canQueueOrSteer}
        onSubmit={triggerSend}
        onCtrlEnter={triggerSteerNow}
        className={
          isWorkspace
            ? 'rounded-2xl border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-3.5 py-2.5 shadow-none'
            : undefined
        }
      >
        {hasContextChips && (
          <div
            className="flex flex-wrap items-center gap-1.5 px-1.5 pt-0.5 pb-1"
            data-testid="agent-context-row"
          >
            {showActiveHostPill && activeHost && (
              <Badge
                variant="primary"
                className="max-w-[216px] gap-1 rounded-full py-0.5 pr-1 pl-2 text-[11px]"
                style={{ fontFamily: 'var(--rh-font-sans)' }}
                data-testid="agent-context-capsule-active-host"
              >
                <span className="truncate">
                  @{activeHost.name} · {t('core.agent.composer.activeHostTag')}
                </span>
                {onDismissActiveHost && (
                  <button
                    type="button"
                    aria-label={`${t('core.agent.composer.removeContext')} ${activeHost.name}`}
                    className="inline-flex h-3.5 w-3.5 shrink-0 cursor-pointer items-center justify-center rounded-full transition-colors hover:bg-black/10 motion-reduce:transition-none"
                    onClick={() => onDismissActiveHost(activeHost.id)}
                  >
                    <XIcon className="h-2.5 w-2.5" />
                  </button>
                )}
              </Badge>
            )}

            {contextRefs.map((ref) => (
              <Badge
                key={ref.id}
                variant="neutral"
                className="max-w-[216px] gap-1 rounded-full py-0.5 pr-1 pl-2 text-[11px]"
                style={{ fontFamily: 'var(--rh-font-sans)' }}
                data-testid={`agent-context-capsule-${ref.id}`}
              >
                <span className="truncate">@{ref.label}</span>
                <button
                  type="button"
                  aria-label={`${t('core.agent.composer.removeContext')} ${ref.label}`}
                  className="inline-flex h-3.5 w-3.5 shrink-0 cursor-pointer items-center justify-center rounded-full transition-colors hover:bg-[var(--rh-bg-muted)] motion-reduce:transition-none"
                  onClick={() => onRemoveContextRef(ref.id)}
                >
                  <XIcon className="h-2.5 w-2.5" />
                </button>
              </Badge>
            ))}
          </div>
        )}

        <PromptInputTextarea
          ref={textareaRef}
          composingRef={isComposingRef}
          rows={isWorkspace ? 3 : 2}
          aria-label={t('core.agent.composer.inputLabel')}
          data-testid="agent-composer-textarea"
          className={
            isWorkspace ? 'px-0 py-0 text-[14px] font-normal leading-[1.55]' : undefined
          }
          placeholder={
            isActiveRun && canQueueOrSteer
              ? t('agent.composer.runningPlaceholder')
              : t('core.agent.composer.placeholder')
          }
          value={draft}
          onFocus={() => {
            cancelMentionBlurTimer();
          }}
          onChange={(e) => {
            cancelMentionBlurTimer();
            const val = e.target.value;
            setSlashDismissed(false);
            setSlashIndex(0);
            updateDraft(val);
            if (isComposingRef.current || (e.nativeEvent as InputEvent).isComposing) {
              return;
            }
            updateMentionFromText(val, e.target.selectionStart ?? val.length);
          }}
          onCompositionEnd={(e) => {
            const el = e.currentTarget;
            updateMentionFromText(el.value, el.selectionStart ?? el.value.length);
          }}
          onClick={(e) => {
            cancelMentionBlurTimer();
            if (isComposingRef.current) return;
            const el = e.currentTarget;
            updateMentionFromText(el.value, el.selectionStart ?? el.value.length);
          }}
          onBlur={() => {
            cancelMentionBlurTimer();
            blurTimerRef.current = setTimeout(() => {
              blurTimerRef.current = null;
              if (document.activeElement === textareaRef.current) return;
              setMentionQuery(null);
              setMentionRange(null);
              setSlashDismissed(true);
            }, 120);
          }}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing || e.keyCode === 229 || isComposingRef.current) {
              return;
            }
            if (suspiciousGateOpen && e.key === 'Escape') {
              e.preventDefault();
              setSuspiciousGateOpen(false);
              return;
            }
            if (showSlashMenu) {
              if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                setSlashDismissed(true);
                return;
              }
              if (e.key === 'ArrowDown') {
                e.preventDefault();
                setSlashIndex((idx) => (idx + 1) % slashCandidates.length);
                return;
              }
              if (e.key === 'ArrowUp') {
                e.preventDefault();
                setSlashIndex(
                  (idx) => (idx - 1 + slashCandidates.length) % slashCandidates.length,
                );
                return;
              }
              if (e.key === 'Enter' || e.key === 'Tab') {
                e.preventDefault();
                if (isActiveRun) {
                  setSlashDismissed(true);
                  return;
                }
                const chosen = slashCandidates[clampedSlashIdx];
                if (chosen) {
                  executeSlashCommand(chosen.command);
                }
                return;
              }
            }
            if (mentionQuery !== null) {
              if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                setMentionQuery(null);
                setMentionRange(null);
                return;
              }
              if (mentionCandidates.length > 0) {
                if (e.key === 'ArrowDown') {
                  e.preventDefault();
                  setMentionIndex((idx) => (idx + 1) % mentionCandidates.length);
                  return;
                }
                if (e.key === 'ArrowUp') {
                  e.preventDefault();
                  setMentionIndex(
                    (idx) => (idx - 1 + mentionCandidates.length) % mentionCandidates.length,
                  );
                  return;
                }
                if (e.key === 'Enter' || e.key === 'Tab') {
                  e.preventDefault();
                  applyMention(mentionCandidates[clampedMentionIdx]);
                  return;
                }
              }
            }
          }}
        />

        {isActiveRun && hasDraftText && canQueueOrSteer && (
          <div
            data-testid="agent-composer-midrun-actions"
            className="flex min-w-0 flex-wrap items-center justify-end gap-1.5 border-t border-[var(--rh-border-subtle)]/60 px-1.5 pt-1.5 pb-0.5"
          >
            {onQueuePrompt && (
              <PromptInputAction tooltip={t('agent.composer.queueShortcutHint')}>
                <Button
                  type="button"
                  size="xs"
                  variant="primary"
                  data-testid="agent-composer-queue-btn"
                  onClick={triggerSend}
                  className="h-6 gap-1 rounded-full px-2.5 text-[11px]"
                >
                  <ListPlusIcon className="h-3 w-3 shrink-0" />
                  <span>{t('agent.composer.queueBtn')}</span>
                </Button>
              </PromptInputAction>
            )}
            {onSteerNow && (
              <PromptInputAction tooltip={t('agent.composer.sendNowShortcutHint')}>
                <Button
                  type="button"
                  size="xs"
                  variant="agent"
                  data-testid="agent-composer-steer-btn"
                  onClick={triggerSteerNow}
                  className="h-6 gap-1 rounded-full px-2.5 text-[11px]"
                >
                  <ZapIcon className="h-3 w-3 shrink-0" />
                  <span>{t('agent.composer.sendNowBtn')}</span>
                </Button>
              </PromptInputAction>
            )}
          </div>
        )}

        <PromptInputActions className="flex-wrap items-center justify-between gap-x-1.5 gap-y-1 px-1 pt-1">
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1">
            <PromptInputAction tooltip={ctxOpen ? undefined : t('core.agent.composer.addContextTooltip')}>
              <Popover open={ctxOpen} onOpenChange={setCtxOpen}>
                <PopoverTrigger
                  aria-label={addCtxLabel}
                  data-testid="agent-add-context-btn"
                  render={
                    <Button
                      size="icon"
                      variant="ghost"
                      className="h-6 w-6 shrink-0 rounded-full bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]"
                    >
                      <PlusIcon className="h-3.5 w-3.5" />
                    </Button>
                  }
                />
                <PopoverPopup side="top" align="start" sideOffset={8} className="w-[244px] p-1.5">
                  {ctxOpen && (
                    <ScrollArea className="max-h-[180px]">
                      <div className="flex flex-col gap-0.5">
                        {hosts.map((h) => (
                          <button
                            key={h.id}
                            type="button"
                            aria-label={`${t('core.agent.composer.attachHost')} ${h.name}`}
                            className="flex cursor-pointer items-center justify-between rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-left text-[12px] hover:bg-[var(--rh-bg-subtle)]"
                            onClick={() => {
                              onAddContextRef({
                                type: 'host',
                                id: `host:${h.id}`,
                                label: h.name,
                                hostId: h.id,
                              });
                              setCtxOpen(false);
                            }}
                          >
                            <span className="truncate font-medium">@{h.name}</span>
                            <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                              {toStrictAsciiMono(h.host)}
                            </span>
                          </button>
                        ))}
                        {workflows.map((wf) => (
                          <button
                            key={wf.id}
                            type="button"
                            aria-label={`${t('core.agent.composer.attachWorkflow')} ${wf.name}`}
                            className="flex cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-left text-[12px] hover:bg-[var(--rh-bg-subtle)]"
                            onClick={() => {
                              onAddContextRef({
                                type: 'flow',
                                id: `flow:${wf.id}`,
                                label: `flow:${wf.id}`,
                                slug: wf.id,
                                path: wf.id,
                              });
                              setCtxOpen(false);
                            }}
                          >
                            <span className="truncate font-medium">{wf.name}</span>
                            <span className="mono shrink-0 text-[11px] text-[var(--rh-text-muted)]">
                              @{toStrictAsciiMono(`flow:${wf.id}`)}
                            </span>
                          </button>
                        ))}
                        <button
                          type="button"
                          aria-label={t('core.agent.composer.attachSettings')}
                          className="flex cursor-pointer items-center justify-between rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-left text-[12px] hover:bg-[var(--rh-bg-subtle)]"
                          onClick={() => {
                            onAddContextRef({
                              type: 'settings',
                              id: 'settings.json',
                              label: 'settings.json',
                              path: '~/.routehelm/settings.json',
                            });
                            setCtxOpen(false);
                          }}
                        >
                          <span className="mono">@settings.json</span>
                        </button>
                      </div>
                    </ScrollArea>
                  )}
                </PopoverPopup>
              </Popover>
            </PromptInputAction>

            <ModelPickerPopover
              settings={settings}
              magpie={magpie}
              catalog={catalog}
              selectedProviderId={selectedProviderId}
              selectedModelId={selectedModelId}
              locale={locale}
              onSelectModel={onSelectModel}
              onConfigureInSettings={onOpenAgentSettings}
            />

            <PromptInputAction tooltip={autonomyTooltip}>
              <Select
                value={normalizedAutonomy}
                onValueChange={(v) => {
                  if (v === 'smart' || v === 'auto_ops' || v === 'strict') {
                    onChangeAutonomy(v);
                  }
                }}
              >
                <SelectTrigger
                  aria-label={t('core.agent.autonomy')}
                  data-testid="agent-composer-autonomy-select"
                  className="h-6 w-auto shrink-0 rounded-full border-transparent bg-[var(--rh-bg-subtle)] px-2 text-[11px] text-[var(--rh-text-secondary)] hover:border-transparent hover:bg-[var(--rh-bg-muted)]"
                >
                  <SelectValue>{autonomyLabel(normalizedAutonomy)}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="smart">{autonomyLabel('smart')}</SelectItem>
                  <SelectItem value="auto_ops">{autonomyLabel('auto_ops')}</SelectItem>
                  <SelectItem value="strict">{autonomyLabel('strict')}</SelectItem>
                </SelectPopup>
              </Select>
            </PromptInputAction>

            <PromptInputAction tooltip={t('core.agent.composer.capabilitiesTooltip')}>
              <Button
                size="xs"
                variant="ghost"
                aria-label={`${t('core.agent.composer.capabilitiesBadge')} ${activeCaps}/${totalCaps}`}
                data-testid="agent-composer-caps-btn"
                onClick={onOpenCapabilitiesModal}
                className="h-6 shrink-0 rounded-full bg-[var(--rh-agent-soft)] px-2 text-[11px] font-medium text-[var(--rh-agent-text)] hover:brightness-95"
              >
                <ShieldCheckIcon className="h-3 w-3 shrink-0" />
                {isWorkspace ? (
                  <span>
                    {t('core.agent.composer.capabilitiesBadge')} {activeCaps}/{totalCaps}
                  </span>
                ) : (
                  <span className="mono tnum">
                    {activeCaps}/{totalCaps}
                  </span>
                )}
              </Button>
            </PromptInputAction>
          </div>

          {isActiveRun ? (
            <PromptInputAction
              tooltip={
                streaming ? t('agent.composer.stopTooltip') : t('agent.composer.sendingTooltip')
              }
            >
              <Button
                size="icon"
                variant="danger"
                aria-label={t('core.agent.composer.stop')}
                data-testid="agent-composer-stop-btn"
                data-spinning="true"
                onClick={onStop}
                className="relative h-7 w-7 shrink-0 rounded-full shadow-[var(--rh-shadow-card)]"
              >
                <Loader2Icon
                  aria-hidden="true"
                  className="pointer-events-none absolute inset-0 m-auto h-6 w-6 animate-spin opacity-60 motion-reduce:animate-none"
                />
                <SquareIcon className="relative h-2.5 w-2.5 fill-current" />
              </Button>
            </PromptInputAction>
          ) : (
            <PromptInputAction tooltip={t('core.agent.composer.sendTooltip')}>
              <Button
                size="icon"
                variant="primary"
                disabled={!hasDraftText}
                aria-label={t('core.agent.composer.send')}
                data-testid="agent-composer-send-btn"
                onClick={triggerSend}
                className="h-7 w-7 shrink-0 rounded-full shadow-[var(--rh-shadow-card)]"
              >
                <ArrowUpIcon className="h-3.5 w-3.5" />
              </Button>
            </PromptInputAction>
          )}
        </PromptInputActions>
      </PromptInput>
      </div>
    </div>
  );
}

export const AgentComposer = memo(AgentComposerImpl);
