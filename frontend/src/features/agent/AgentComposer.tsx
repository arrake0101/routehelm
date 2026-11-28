import { ArrowUpIcon, PlusIcon, ShieldCheckIcon, SquareIcon, XIcon } from 'lucide-react';
import type * as React from 'react';
import { useState } from 'react';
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
  Textarea,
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
  hosts: HostRecord[];
  workflows?: Array<{ id: string; name: string }>;
  magpie: MagpieStatus | null;
  catalog: ModelsDevCatalog | null;
  selectedProviderId: string;
  selectedModelId: string;
  streaming: boolean;
  onDraftChange: (val: string) => void;
  onAddContextRef: (ref: AgentContextRef) => void;
  onRemoveContextRef: (id: string) => void;
  onSelectModel: (providerId: string, modelId: string) => void;
  onChangeAutonomy: (next: 'controlled' | 'hot-preview') => void;
  onOpenCapabilitiesSettings: () => void;
  onSend: () => void;
  onStop: () => void;
}

export function AgentComposer({
  settings,
  locale,
  draft,
  contextRefs,
  hosts,
  workflows = [],
  magpie,
  catalog,
  selectedProviderId,
  selectedModelId,
  streaming,
  onDraftChange,
  onAddContextRef,
  onRemoveContextRef,
  onSelectModel,
  onChangeAutonomy,
  onOpenCapabilitiesSettings,
  onSend,
  onStop,
}: AgentComposerProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [ctxOpen, setCtxOpen] = useState(false);

  const activeCaps = Object.values(settings.agent.capabilities).filter(Boolean).length;

  return (
    <div
      className="flex flex-col gap-1.5 border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5"
      data-testid="agent-composer"
    >
      {/* Layer 1: @ Context Capsules + + Context popover */}
      <div className="flex flex-wrap items-center gap-1" data-testid="agent-context-row">
        {contextRefs.map((ref) => (
          <Badge
            key={ref.id}
            variant="neutral"
            className="gap-1 pr-1 text-[11px]"
            style={{ fontFamily: 'var(--rh-font-sans)' }}
            data-testid={`agent-context-capsule-${ref.id}`}
          >
            <span>@{ref.label}</span>
            <button
              type="button"
              aria-label={`${t('core.agent.composer.removeContext')} ${ref.label}`}
              className="inline-flex h-3.5 w-3.5 items-center justify-center rounded-full hover:bg-[var(--rh-bg-muted)]"
              onClick={() => onRemoveContextRef(ref.id)}
            >
              <XIcon className="h-2.5 w-2.5" />
            </button>
          </Badge>
        ))}

        <Popover open={ctxOpen} onOpenChange={setCtxOpen}>
          <PopoverTrigger
            aria-label={t('core.agent.composer.addContext')}
            data-testid="agent-add-context-btn"
            render={
              <Button size="xs" variant="ghost" className="h-5 px-1.5 text-[11px]">
                <PlusIcon className="h-3 w-3" />
                {t('core.agent.composer.addContext')}
              </Button>
            }
          />
          <PopoverPopup side="top" align="start" sideOffset={6} className="w-[240px] p-1.5">
            <ScrollArea className="max-h-[180px]">
              <div className="flex flex-col gap-1">
                {hosts.map((h) => (
                  <button
                    key={h.id}
                    type="button"
                    aria-label={`${t('core.agent.composer.attachHost')} ${h.name}`}
                    className="flex items-center justify-between rounded-[var(--rh-radius-sm)] px-2 py-1 text-left text-[11.5px] hover:bg-[var(--rh-bg-subtle)]"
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
                    className="flex items-center justify-between rounded-[var(--rh-radius-sm)] px-2 py-1 text-left text-[11.5px] hover:bg-[var(--rh-bg-subtle)]"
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
                  className="flex items-center justify-between rounded-[var(--rh-radius-sm)] px-2 py-1 text-left text-[11.5px] hover:bg-[var(--rh-bg-subtle)]"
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

      {/* Layer 2: Multiline adaptive textarea */}
      <Textarea
        rows={2}
        aria-label={t('core.agent.composer.inputLabel')}
        data-testid="agent-composer-textarea"
        placeholder={t('core.agent.composer.placeholder')}
        value={draft}
        onChange={(e) => onDraftChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.shiftKey) {
            e.preventDefault();
            if (!streaming && draft.trim()) {
              onSend();
            }
          }
        }}
        className="min-h-[54px] resize-none text-[12px]"
      />

      {/* Layer 3: Model picker, Autonomy selector, Capabilities badge, Send/Stop */}
      <div className="flex items-center justify-between gap-1.5">
        <div className="flex min-w-0 items-center gap-1">
          <ModelPickerPopover
            settings={settings}
            magpie={magpie}
            catalog={catalog}
            selectedProviderId={selectedProviderId}
            selectedModelId={selectedModelId}
            locale={locale}
            onSelectModel={onSelectModel}
            onConfigureInSettings={onOpenCapabilitiesSettings}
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
              data-testid="agent-composer-autonomy-select"
              className="h-6 min-w-[78px] px-1.5 text-[11px]"
            >
              <SelectValue>
                {settings.agent.autonomy === 'hot-preview'
                  ? t('core.agent.composer.autonomyHotPreview')
                  : t('core.agent.composer.autonomyControlled')}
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
            aria-label={`${t('core.agent.composer.capabilitiesBadge')} ${activeCaps}/8`}
            data-testid="agent-composer-caps-btn"
            onClick={onOpenCapabilitiesSettings}
            className="h-6 px-1.5 text-[11px]"
          >
            <ShieldCheckIcon className="h-3 w-3 text-[var(--rh-primary)]" />
            <span>
              {t('core.agent.composer.capabilitiesBadge')} {activeCaps}/8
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
            className="h-7 w-7 shrink-0"
          >
            <SquareIcon className="h-3 w-3" />
          </Button>
        ) : (
          <Button
            size="icon"
            variant="agent"
            disabled={!draft.trim()}
            aria-label={t('core.agent.composer.send')}
            data-testid="agent-composer-send-btn"
            onClick={onSend}
            className="h-7 w-7 shrink-0"
          >
            <ArrowUpIcon className="h-3.5 w-3.5" />
          </Button>
        )}
      </div>
    </div>
  );
}
