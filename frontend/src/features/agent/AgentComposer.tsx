import { ArrowUpIcon, PlusIcon, ShieldCheckIcon, SquareIcon, XIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Badge,
  Button,
  Popover,
  PopoverPopup,
  PopoverTrigger,
  ScrollArea,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
} from '@/components/ui';
import type { AgentContextRef, MagpieStatus, ModelsDevCatalog } from '@/lib/agent-types';
import type { HostRecord } from '@/lib/bridge';
import { translate } from '@/lib/i18n';
import type { Settings } from '@/lib/settings-schema';
import { ModelPickerPopover } from './ModelPickerPopover';

export interface AgentComposerProps {
  settings: Settings;
  locale: string;
  draft: string;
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
  onDraftChange: (val: string) => void;
  onAddContextRef: (ref: AgentContextRef) => void;
  onRemoveContextRef: (id: string) => void;
  onDismissActiveHost?: (hostId: string) => void;
  onSelectModel: (providerId: string, modelId: string) => void;
  onChangeAutonomy: (next: 'controlled' | 'hot-preview') => void;
  onOpenCapabilitiesModal: () => void;
  onOpenAgentSettings: () => void;
  onSend: () => void;
  onStop: () => void;
}

interface MentionCandidate {
  ref: AgentContextRef;
  display: string;
  meta: string;
  searchKey: string;
}

export function AgentComposer({
  settings,
  locale,
  draft,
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
  const [ctxOpen, setCtxOpen] = useState(false);
  const [mentionQuery, setMentionQuery] = useState<string | null>(null);
  const [mentionRange, setMentionRange] = useState<{ start: number; end: number } | null>(null);
  const [mentionIndex, setMentionIndex] = useState(0);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const blurTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const cancelMentionBlurTimer = () => {
    if (blurTimerRef.current !== null) {
      clearTimeout(blurTimerRef.current);
      blurTimerRef.current = null;
    }
  };

  useEffect(() => () => cancelMentionBlurTimer(), []);

  const capabilityEntries = Object.values(settings.agent.capabilities);
  const totalCaps = capabilityEntries.length;
  const activeCaps = capabilityEntries.filter(Boolean).length;

  // Auto-focus composer when drawer opens or New Chat clicked
  useEffect(() => {
    if (focusTick > 0) {
      textareaRef.current?.focus();
    }
  }, [focusTick]);

  // Auto-grow textarea height cleanly between 44px and 156px
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    const nextHeight = Math.max(44, Math.min(156, el.scrollHeight));
    el.style.height = `${nextHeight}px`;
  }, [draft]);

  // Build mention autocomplete candidates (hosts, workflows, settings.json)
  const mentionCandidates = useMemo<MentionCandidate[]>(() => {
    const items: MentionCandidate[] = [];
    for (const h of hosts) {
      items.push({
        ref: { type: 'host', id: `host:${h.id}`, label: h.name, hostId: h.id },
        display: `@${h.name}`,
        meta: h.host,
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

    if (mentionQuery === null) return [];
    const q = mentionQuery.trim().toLowerCase();
    if (!q) return items;
    return items.filter((item) => item.searchKey.includes(q));
  }, [hosts, workflows, mentionQuery]);

  const clampedMentionIdx =
    mentionCandidates.length > 0 ? Math.min(mentionIndex, mentionCandidates.length - 1) : 0;

  const updateMentionFromText = (val: string, caret: number) => {
    const before = val.slice(0, caret);
    // Allow @ after start, whitespace, punctuation, or CJK characters (e.g. "检查@JP"),
    // while ignoring email addresses like "user@domain.com" (ASCII word char before @).
    const m = before.match(/(?:^|[^a-zA-Z0-9._-])@([^\s@]*)$/);
    if (m) {
      const tokenLen = m[1].length + 1; // "@" + query
      setMentionQuery(m[1]);
      setMentionRange({ start: caret - tokenLen, end: caret });
      setMentionIndex(0);
    } else {
      setMentionQuery(null);
      setMentionRange(null);
    }
  };

  const applyMention = (candidate: MentionCandidate) => {
    onAddContextRef(candidate.ref);
    if (mentionRange) {
      const prefix = draft.slice(0, mentionRange.start);
      const suffix = draft.slice(mentionRange.end);
      // Collapse duplicate horizontal spaces only — preserve paragraph newlines (\n / \n\n)
      const nextDraft = `${prefix}${suffix}`.replace(/[^\S\r\n]{2,}/g, ' ');
      onDraftChange(nextDraft);
    }
    setMentionQuery(null);
    setMentionRange(null);
    requestAnimationFrame(() => {
      textareaRef.current?.focus();
    });
  };

  const showActiveHostPill = Boolean(
    activeHost && !contextRefs.some((r) => r.hostId === activeHost.id || r.id === `host:${activeHost.id}`),
  );
  const addCtxLabel = t('core.agent.composer.addContext').replace(/^\+\s*/, '');

  return (
    <div
      className="relative shrink-0 border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5"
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

      {/* Unified AI Elements PromptInput Rounded Composer Surface */}
      <div className="flex flex-col rounded-[14px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-input)] shadow-[var(--rh-shadow-card)] transition-[border-color,box-shadow] duration-150 focus-within:border-[var(--rh-primary)] focus-within:ring-2 focus-within:ring-[var(--rh-primary-soft)] motion-reduce:transition-none">
        {/* Layer 1: @ Context Capsules + + Context trigger */}
        <div
          className="flex flex-wrap items-center gap-1.5 px-2.5 pt-2 pb-1"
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

          <Popover open={ctxOpen} onOpenChange={setCtxOpen}>
            <PopoverTrigger
              aria-label={addCtxLabel}
              data-testid="agent-add-context-btn"
              render={
                <Button
                  size="xs"
                  variant="ghost"
                  className="h-5 gap-0.5 rounded-full border border-dashed border-[var(--rh-border-subtle)] px-2 text-[10.5px] font-normal text-[var(--rh-text-muted)] hover:border-[var(--rh-border-default)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
                >
                  <PlusIcon className="h-3 w-3" />
                  <span>{addCtxLabel}</span>
                </Button>
              }
            />
            <PopoverPopup side="top" align="start" sideOffset={6} className="w-[244px] p-1.5">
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
                      <span className="mono text-[10px] text-[var(--rh-text-muted)]">{h.host}</span>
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
                      <span className="mono text-[10px] text-[var(--rh-text-muted)]">{wf.id}</span>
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
            </PopoverPopup>
          </Popover>
        </div>

        {/* Layer 2: Borderless Auto-Growing Textarea with IME Guard + @ Mentions */}
        <div className="px-2.5 py-0.5">
          <textarea
            ref={textareaRef}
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
              onDraftChange(val);
              updateMentionFromText(val, e.target.selectionStart ?? val.length);
            }}
            onClick={(e) => {
              cancelMentionBlurTimer();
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
              if (e.nativeEvent.isComposing || e.keyCode === 229) {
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
              if (e.key === 'Enter' && !e.shiftKey) {
                e.preventDefault();
                if (!streaming && !sending && draft.trim()) {
                  onSend();
                }
              }
            }}
            className="w-full resize-none border-0 bg-transparent py-1 text-[12.5px] leading-[1.5] text-[var(--rh-text-primary)] placeholder:text-[var(--rh-text-muted)] outline-none"
            style={{ minHeight: '44px', maxHeight: '156px' }}
          />
        </div>

        {/* Layer 3: Compact Pill Controls + Circular Send / Stop (guaranteed single row in 376px drawer) */}
        <div className="flex items-center justify-between gap-1 border-t border-[var(--rh-border-subtle)]/55 px-2 py-1.5">
          <div className="flex min-w-0 flex-1 flex-nowrap items-center gap-1">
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
                title={
                  settings.agent.autonomy === 'hot-preview'
                    ? t('core.agent.composer.autonomyHotPreview')
                    : t('core.agent.composer.autonomyControlled')
                }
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
          </div>

          {streaming ? (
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
          ) : (
            <Button
              size="icon"
              variant="primary"
              disabled={sending || !draft.trim()}
              aria-label={t('core.agent.composer.send')}
              data-testid="agent-composer-send-btn"
              onClick={onSend}
              className="h-7 w-7 shrink-0 rounded-full shadow-[var(--rh-shadow-card)]"
            >
              <ArrowUpIcon className="h-3.5 w-3.5" />
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}
