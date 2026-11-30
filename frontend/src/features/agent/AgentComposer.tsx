import { ArrowUpIcon, PlusIcon, ShieldCheckIcon, SquareIcon, XIcon } from 'lucide-react';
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
import type { AgentContextRef, MagpieStatus, ModelsDevCatalog } from '@/lib/agent-types';
import type { HostRecord } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';
import type { Settings } from '@/lib/settings-schema';
import { ModelPickerPopover } from './ModelPickerPopover';

export interface AgentComposerProps {
  settings: Settings;
  locale: string;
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
  onDraftChange?: (val: string) => void;
  onAddContextRef: (ref: AgentContextRef) => void;
  onRemoveContextRef: (id: string) => void;
  onDismissActiveHost?: (hostId: string) => void;
  onSelectModel: (providerId: string, modelId: string) => void;
  onChangeAutonomy: (next: 'controlled' | 'hot-preview') => void;
  onOpenCapabilitiesModal: () => void;
  onOpenAgentSettings: () => void;
  onSend: (draftText?: string) => void;
  onStop: () => void;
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
}: AgentComposerProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isControlled = controlledDraft !== undefined;
  const [localDraft, setLocalDraft] = useState<string>(() => draftSeed?.text ?? '');
  const lastSeedNonceRef = useRef<number | null>(draftSeed?.nonce ?? null);
  const draft = isControlled ? controlledDraft : localDraft;

  const [ctxOpen, setCtxOpen] = useState(false);
  const [mentionQuery, setMentionQuery] = useState<string | null>(null);
  const [mentionRange, setMentionRange] = useState<{ start: number; end: number } | null>(null);
  const [mentionIndex, setMentionIndex] = useState(0);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const isComposingRef = useRef(false);
  const blurTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  // Sync external draftSeed into local state when nonce advances
  useEffect(() => {
    if (isControlled || !draftSeed) return;
    if (lastSeedNonceRef.current === draftSeed.nonce) return;
    lastSeedNonceRef.current = draftSeed.nonce;
    setLocalDraft(draftSeed.text);
  }, [isControlled, draftSeed]);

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

  // Auto-focus composer when drawer opens, New Chat clicked, or turn rewound
  useEffect(() => {
    if (focusTick > 0) {
      textareaRef.current?.focus();
    }
  }, [focusTick]);

  // Pre-build mention index only when hosts/workflows change (not on keystrokes)
  const baseMentionCandidates = useMemo<MentionCandidate[]>(() => {
    const items: MentionCandidate[] = [];
    for (const h of hosts) {
      items.push({
        ref: { type: 'host', id: `host:${h.id}`, label: h.name, hostId: h.id },
        display: `@${h.name}`,
        meta: stripCjkInMono(h.host),
        searchKey: `${h.name} ${h.id} ${h.host} ${h.region}`.toLowerCase(),
      });
    }
    for (const wf of workflows) {
      items.push({
        ref: { type: 'workflow', id: `workflow:${wf.id}`, label: wf.name },
        display: `@wf:${wf.name}`,
        meta: 'workflow',
        searchKey: `${wf.name} ${wf.id} workflow`.toLowerCase(),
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

  const triggerSend = () => {
    if (streaming || sending) return;
    const trimmed = draft.trim();
    if (!trimmed) return;
    if (!isControlled) {
      setLocalDraft('');
    }
    setMentionQuery(null);
    setMentionRange(null);
    onSend(trimmed);
  };

  const showActiveHostPill = Boolean(
    activeHost && !contextRefs.some((r) => r.hostId === activeHost.id || r.id === `host:${activeHost.id}`),
  );
  const hasContextChips = showActiveHostPill || contextRefs.length > 0;
  const addCtxLabel = t('core.agent.composer.addContext').replace(/^\+\s*/, '');
  const autonomyTooltip =
    settings.agent.autonomy === 'hot-preview'
      ? t('core.agent.composer.autonomyHotPreview')
      : t('core.agent.composer.autonomyControlled');

  return (
    <div
      className="relative shrink-0 bg-[var(--rh-bg-surface)] px-2.5 pt-1.5 pb-2.5"
      data-testid="agent-composer"
    >
      {/* Live @ Mention Autocomplete Popover */}
      {mentionQuery !== null && (
        <div
          role="listbox"
          aria-label={t('core.agent.composer.mentionTitle')}
          data-testid="agent-mention-popover"
          className="absolute right-2.5 bottom-full left-2.5 z-40 mb-1.5 overflow-hidden rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-1.5 shadow-[var(--rh-shadow-modal)]"
        >
          <div className="px-2 py-1 text-[10.5px] font-medium text-[var(--rh-text-muted)]">
            {t('core.agent.composer.mentionTitle')}
          </div>
          {mentionCandidates.length === 0 ? (
            <div className="px-2 py-2 text-[11.5px] text-[var(--rh-text-muted)]">
              {t('core.agent.composer.mentionEmpty')}
            </div>
          ) : (
            <div className="flex max-h-[212px] flex-col gap-0.5 overflow-y-auto pr-1">
              {mentionCandidates.map((cand, idx) => {
                const highlighted = idx === clampedMentionIdx;
                return (
                  <button
                    key={cand.ref.id}
                    type="button"
                    role="option"
                    aria-selected={highlighted}
                    aria-label={`${t('core.agent.composer.attachHost')} ${cand.ref.label}`}
                    data-testid={`agent-mention-option-${cand.ref.id}`}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      applyMention(cand);
                    }}
                    className={`flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2.5 py-1.5 text-left text-[11.5px] transition-colors motion-reduce:transition-none ${
                      highlighted
                        ? 'bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                        : 'text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-subtle)]'
                    }`}
                  >
                    <span className="truncate font-medium">{cand.display}</span>
                    <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                      {cand.meta}
                    </span>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      )}

      {/* Sleek Authentic prompt-kit Floating Pill Composer (no hard divider, no empty top chip row) */}
      <PromptInput isLoading={streaming || sending} onSubmit={triggerSend}>
        {/* Optional compact @ Context strip — renders ONLY when chips are attached */}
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

        {/* Borderless Auto-Growing Textarea with IME Guard + rAF Resize + @ Mentions */}
        <PromptInputTextarea
          ref={textareaRef}
          composingRef={isComposingRef}
          rows={2}
          aria-label={t('core.agent.composer.inputLabel')}
          data-testid="agent-composer-textarea"
          placeholder={t('core.agent.composer.placeholder')}
          value={draft}
          onFocus={() => {
            cancelMentionBlurTimer();
          }}
          onChange={(e) => {
            cancelMentionBlurTimer();
            const val = e.target.value;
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
            }, 120);
          }}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing || e.keyCode === 229 || isComposingRef.current) {
              return;
            }
            if (mentionQuery !== null) {
              if (e.key === 'Escape') {
                e.preventDefault();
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

        {/* Single-Row Seamless PromptInputActions Bar (no border-t, authentic prompt-kit tooltips) */}
        <PromptInputActions className="justify-between px-1 pt-1">
          <div className="flex min-w-0 flex-1 flex-nowrap items-center gap-1">
            {/* Circular + Context button moved into bottom actions bar */}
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
                            className="flex cursor-pointer items-center justify-between rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-left text-[11.5px] hover:bg-[var(--rh-bg-subtle)]"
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
                            <span className="mono text-[10px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(h.host)}
                            </span>
                          </button>
                        ))}
                        {workflows.map((wf) => (
                          <button
                            key={wf.id}
                            type="button"
                            aria-label={`${t('core.agent.composer.attachWorkflow')} ${wf.name}`}
                            className="flex cursor-pointer items-center justify-between rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-left text-[11.5px] hover:bg-[var(--rh-bg-subtle)]"
                            onClick={() => {
                              onAddContextRef({
                                type: 'workflow',
                                id: `workflow:${wf.id}`,
                                label: wf.name,
                              });
                              setCtxOpen(false);
                            }}
                          >
                            <span className="truncate font-medium">@wf:{wf.name}</span>
                            <span className="mono text-[10px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(wf.id)}
                            </span>
                          </button>
                        ))}
                        <button
                          type="button"
                          aria-label={t('core.agent.composer.attachSettings')}
                          className="flex cursor-pointer items-center justify-between rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-left text-[11.5px] hover:bg-[var(--rh-bg-subtle)]"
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
                value={settings.agent.autonomy}
                onValueChange={(v) => {
                  if (v === 'controlled' || v === 'hot-preview') {
                    onChangeAutonomy(v);
                  }
                }}
              >
                <SelectTrigger
                  aria-label={t('core.agent.autonomy')}
                  data-testid="agent-composer-autonomy-select"
                  className="h-6 w-auto shrink-0 rounded-full border-transparent bg-[var(--rh-bg-subtle)] px-2 text-[11px] text-[var(--rh-text-secondary)] hover:border-transparent hover:bg-[var(--rh-bg-muted)]"
                >
                  <SelectValue>
                    {settings.agent.autonomy === 'hot-preview'
                      ? t('core.agent.composer.autonomyHotPreviewShort')
                      : t('core.agent.composer.autonomyControlledShort')}
                  </SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="controlled">{t('core.agent.composer.autonomyControlled')}</SelectItem>
                  <SelectItem value="hot-preview">{t('core.agent.composer.autonomyHotPreview')}</SelectItem>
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
                <span>
                  {t('core.agent.composer.capabilitiesBadge')} {activeCaps}/{totalCaps}
                </span>
              </Button>
            </PromptInputAction>
          </div>

          {streaming ? (
            <PromptInputAction tooltip={t('core.agent.composer.stopTooltip')}>
              <Button
                size="icon"
                variant="danger"
                aria-label={t('core.agent.composer.stop')}
                data-testid="agent-composer-stop-btn"
                onClick={onStop}
                className="h-7 w-7 shrink-0 rounded-full shadow-[var(--rh-shadow-card)]"
              >
                <SquareIcon className="h-3 w-3" />
              </Button>
            </PromptInputAction>
          ) : (
            <PromptInputAction tooltip={t('core.agent.composer.sendTooltip')}>
              <Button
                size="icon"
                variant="primary"
                disabled={sending || !draft.trim()}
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
  );
}

export const AgentComposer = memo(AgentComposerImpl);
