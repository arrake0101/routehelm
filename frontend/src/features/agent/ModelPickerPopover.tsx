import { ChevronUpIcon, CpuIcon, SearchIcon } from 'lucide-react';
import type * as React from 'react';
import { useMemo, useState } from 'react';
import {
  Badge,
  Button,
  Input,
  Popover,
  PopoverPopup,
  PopoverTrigger,
  ScrollArea,
} from '@/components/ui';
import type { MagpieStatus, ModelsDevCatalog } from '@/lib/agent-types';
import { translate } from '@/lib/i18n';
import type { Settings } from '@/lib/settings-schema';

export interface ModelPickerPopoverProps {
  settings: Settings;
  magpie: MagpieStatus | null;
  catalog: ModelsDevCatalog | null;
  selectedProviderId: string;
  selectedModelId: string;
  locale: string;
  onSelectModel: (providerId: string, modelId: string) => void;
  onConfigureInSettings?: () => void;
}

interface PickerRow {
  providerId: string;
  providerLabel: string;
  modelId: string;
  contextLabel: string;
  toolCall: boolean;
  isLocal: boolean;
  configured: boolean;
  enabled: boolean;
}

export function ModelPickerPopover({
  settings,
  magpie,
  catalog,
  selectedProviderId,
  selectedModelId,
  locale,
  onSelectModel,
  onConfigureInSettings,
}: ModelPickerPopoverProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState('');

  const rows = useMemo<PickerRow[]>(() => {
    const out: PickerRow[] = [];
    const seen = new Set<string>();

    // 1. Pin local Magpie first when detected
    if (magpie?.detected) {
      const mModels = magpie.models.length > 0 ? magpie.models : ['magpie/qwen3-32b'];
      for (const mid of mModels) {
        const key = `magpie-local:${mid}`;
        seen.add(key);
        out.push({
          providerId: 'magpie-local',
          providerLabel: t('core.agent.model.magpieLocal'),
          modelId: mid,
          contextLabel: 'LOCAL',
          toolCall: true,
          isLocal: true,
          configured: true,
          enabled: true,
        });
      }
    }

    // 2. Configured providers
    for (const [pid, p] of Object.entries(settings.agent.providers)) {
      for (const mid of p.models ?? []) {
        const key = `${pid}:${mid}`;
        if (seen.has(key)) continue;
        seen.add(key);
        out.push({
          providerId: pid,
          providerLabel: pid,
          modelId: mid,
          contextLabel: p.kind === 'magpie' ? 'LOCAL' : p.enabled ? 'ON' : '',
          toolCall: true,
          isLocal: p.kind === 'magpie',
          configured: true,
          enabled: p.enabled,
        });
      }
    }

    // 3. models.dev catalog models
    for (const cp of catalog?.providers ?? []) {
      const cfgProv = settings.agent.providers[cp.id];
      const configured = Boolean(cfgProv);
      const enabled = Boolean(cfgProv?.enabled);
      for (const cm of cp.models) {
        const key = `${cp.id}:${cm.id}`;
        if (seen.has(key)) continue;
        seen.add(key);
        const ctxK = cm.contextLen >= 1000 ? `${Math.round(cm.contextLen / 1000)}K` : String(cm.contextLen || '');
        out.push({
          providerId: cp.id,
          providerLabel: cp.name || cp.id,
          modelId: cm.id,
          contextLabel: ctxK,
          toolCall: cm.toolCall,
          isLocal: false,
          configured,
          enabled,
        });
      }
    }

    const q = search.trim().toLowerCase();
    if (!q) return out;
    return out.filter(
      (r) =>
        r.modelId.toLowerCase().includes(q) ||
        r.providerId.toLowerCase().includes(q) ||
        r.providerLabel.toLowerCase().includes(q),
    );
  }, [magpie, settings.agent.providers, catalog, search, locale]);

  const activeLabel = selectedModelId || selectedProviderId || 'magpie-local';
  const selectedProvCfg = settings.agent.providers[selectedProviderId];
  const selectedIsUnconfigured = !selectedProvCfg || !selectedProvCfg.enabled;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        aria-label={`${t('core.agent.model.selectModel')} ${activeLabel}`}
        data-testid="agent-model-picker-trigger"
        render={
          <Button size="xs" variant="outline" className="max-w-[140px]">
            <CpuIcon className="h-3 w-3 shrink-0 text-[var(--rh-agent-text)]" />
            <span className="mono truncate text-[11px]">{activeLabel}</span>
            <ChevronUpIcon className="h-3 w-3 shrink-0" />
          </Button>
        }
      />
      <PopoverPopup
        side="top"
        align="start"
        sideOffset={8}
        className="w-[332px] p-2"
        data-testid="agent-model-picker-popover"
      >
        <div className="flex flex-col gap-2">
          <div className="relative flex items-center">
            <SearchIcon className="pointer-events-none absolute left-2 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
            <Input
              aria-label={t('core.agent.model.searchPlaceholder')}
              data-testid="agent-model-search-input"
              placeholder={t('core.agent.model.searchPlaceholder')}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              className="h-7 pl-7 text-[11.5px]"
            />
          </div>
          <ScrollArea className="max-h-[220px]">
            <div className="flex flex-col gap-1 pr-1">
              {rows.map((r) => {
                const isSel = r.providerId === selectedProviderId && r.modelId === selectedModelId;
                return (
                  <button
                    key={`${r.providerId}:${r.modelId}`}
                    type="button"
                    aria-label={`${t('core.agent.model.selectOption')} ${r.providerId} ${r.modelId}`}
                    data-testid={`agent-model-option-${r.providerId}-${r.modelId}`}
                    data-unconfigured={!r.enabled ? 'true' : 'false'}
                    className={`flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-left text-[11.5px] transition-colors ${
                      isSel
                        ? 'bg-[var(--rh-agent-soft)] text-[var(--rh-text-primary)]'
                        : 'hover:bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)]'
                    }`}
                    onClick={() => {
                      onSelectModel(r.providerId, r.modelId);
                      setOpen(false);
                    }}
                  >
                    <div className="min-w-0">
                      <div className="mono truncate font-medium text-[var(--rh-text-primary)]">
                        {r.modelId}
                      </div>
                      <div className="truncate text-[10.5px] text-[var(--rh-text-muted)]">
                        {r.providerLabel}
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      {r.isLocal && (
                        <Badge variant="agent" className="mono text-[10px]">
                          {t('core.agent.model.localPin')}
                        </Badge>
                      )}
                      {!r.isLocal && !r.enabled && (
                        <Badge
                          variant="warning"
                          className="text-[10px]"
                          data-testid={`agent-model-unconfigured-${r.providerId}-${r.modelId}`}
                        >
                          {t('core.agent.model.unconfiguredBadge')}
                        </Badge>
                      )}
                      {!r.isLocal && r.contextLabel && (
                        <Badge variant="neutral" className="mono text-[10px]">
                          {r.contextLabel}
                        </Badge>
                      )}
                      {r.toolCall && (
                        <Badge variant="success" className="mono text-[10px]">
                          {t('core.agent.model.toolsBadge')}
                        </Badge>
                      )}
                    </div>
                  </button>
                );
              })}
            </div>
          </ScrollArea>
          {selectedIsUnconfigured && onConfigureInSettings && (
            <div
              className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] px-2 py-1.5 text-[11px] text-[var(--rh-warning-text)]"
              data-testid="agent-model-unconfigured-notice"
            >
              <span className="min-w-0">{t('core.agent.model.unconfiguredHint')}</span>
              <Button
                size="xs"
                variant="outline"
                data-testid="agent-model-configure-settings-btn"
                onClick={() => {
                  setOpen(false);
                  onConfigureInSettings();
                }}
              >
                {t('core.agent.model.configureInSettings')}
              </Button>
            </div>
          )}
        </div>
      </PopoverPopup>
    </Popover>
  );
}
