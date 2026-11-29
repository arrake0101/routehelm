import { ChevronDownIcon, SearchIcon, Settings2Icon } from 'lucide-react';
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
  ready: boolean;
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
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState('');
  const [clickedCatalogRow, setClickedCatalogRow] = useState<PickerRow | null>(null);

  const { readyRows, catalogRows, totalReadyCount } = useMemo(() => {
    const all: PickerRow[] = [];
    const seen = new Set<string>();

    // 1. Pin local Magpie first ONLY when actually detected online
    if (magpie?.detected) {
      const mModels = magpie.models.length > 0 ? magpie.models : ['magpie/qwen3-32b'];
      for (const mid of mModels) {
        const key = `magpie-local:${mid}`;
        seen.add(key);
        all.push({
          providerId: 'magpie-local',
          providerLabel: t('core.agent.model.magpieLocal'),
          modelId: mid,
          contextLabel: 'LOCAL',
          toolCall: true,
          isLocal: true,
          configured: true,
          enabled: true,
          ready: true,
        });
      }
    }

    // 2. Configured providers (skip phantom 'magpie-default' placeholder for Magpie providers)
    for (const [pid, p] of Object.entries(settings.agent.providers)) {
      const isMagpie = p.kind === 'magpie';
      const isReady = isMagpie ? Boolean(magpie?.detected) : Boolean(p.enabled);
      for (const mid of p.models ?? []) {
        if (isMagpie && mid === 'magpie-default') continue;
        const key = `${pid}:${mid}`;
        if (seen.has(key)) continue;
        seen.add(key);
        all.push({
          providerId: pid,
          providerLabel: isMagpie ? t('core.agent.model.magpieLocal') : pid,
          modelId: mid,
          contextLabel: isMagpie ? 'LOCAL' : p.enabled ? 'ON' : '',
          toolCall: true,
          isLocal: isMagpie,
          configured: true,
          enabled: isReady,
          ready: isReady,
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
        all.push({
          providerId: cp.id,
          providerLabel: cp.name || cp.id,
          modelId: cm.id,
          contextLabel: ctxK,
          toolCall: cm.toolCall,
          isLocal: false,
          configured,
          enabled,
          ready: enabled,
        });
      }
    }

    const totalReady = all.filter((r) => r.ready).length;
    const q = search.trim().toLowerCase();
    const filtered = q
      ? all.filter(
          (r) =>
            r.modelId.toLowerCase().includes(q) ||
            r.providerId.toLowerCase().includes(q) ||
            r.providerLabel.toLowerCase().includes(q),
        )
      : all;

    return {
      readyRows: filtered.filter((r) => r.ready),
      catalogRows: filtered.filter((r) => !r.ready),
      totalReadyCount: totalReady,
    };
  }, [magpie, settings.agent.providers, catalog, search, locale]);

  const selectedProvCfg = settings.agent.providers[selectedProviderId];
  const magpieKnownOffline = Boolean(magpie && !magpie.detected);
  const selectedIsMagpie = selectedProviderId === 'magpie-local' || selectedProvCfg?.kind === 'magpie';
  const selectedIsReady = selectedIsMagpie
    ? magpie === null || Boolean(magpie.detected)
    : Boolean(selectedProvCfg?.enabled);

  const showWarningState = !selectedIsReady;
  const isOfflineZeroReady = magpieKnownOffline && !selectedIsReady && totalReadyCount === 0;
  const activeLabel = isOfflineZeroReady
    ? t('core.agent.model.offlineLabel')
    : selectedModelId || selectedProviderId || 'magpie-local';
  const showAsciiLabel = !isOfflineZeroReady;

  const renderRow = (r: PickerRow) => {
    const isSel = r.providerId === selectedProviderId && r.modelId === selectedModelId;
    return (
      <button
        key={`${r.providerId}:${r.modelId}`}
        type="button"
        aria-label={`${t('core.agent.model.selectOption')} ${r.providerId} ${r.modelId}`}
        data-testid={`agent-model-option-${r.providerId}-${r.modelId}`}
        data-unconfigured={!r.ready ? 'true' : 'false'}
        className={`flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-left text-[11.5px] transition-colors ${
          isSel
            ? 'bg-[var(--rh-agent-soft)] text-[var(--rh-text-primary)]'
            : 'text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)]'
        }`}
        onClick={() => {
          if (r.ready) {
            onSelectModel(r.providerId, r.modelId);
            setClickedCatalogRow(null);
            setOpen(false);
          } else {
            // Keep active working model intact; surface inline setup guidance instead
            setClickedCatalogRow(r);
          }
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
          {r.isLocal && r.ready && (
            <Badge variant="agent" className="mono text-[10px]">
              {t('core.agent.model.localPin')}
            </Badge>
          )}
          {!r.ready && (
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
  };

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setClickedCatalogRow(null);
      }}
    >
      <PopoverTrigger
        aria-label={`${t('core.agent.model.selectModel')} ${activeLabel}`}
        data-testid="agent-model-picker-trigger"
        render={
          <Button
            size="xs"
            variant="ghost"
            title={activeLabel}
            className={`h-6 min-w-0 max-w-[122px] shrink rounded-full px-2 text-[11px] font-medium ${
              showWarningState
                ? 'bg-[var(--rh-warning-soft)] text-[var(--rh-warning)] hover:bg-[var(--rh-warning-soft)]'
                : 'bg-[var(--rh-bg-subtle)] text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-muted)]'
            }`}
          >
            <span
              className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                showWarningState ? 'bg-[var(--rh-warning)]' : 'bg-[var(--rh-success)]'
              }`}
              aria-hidden="true"
            />
            <span className={showAsciiLabel ? 'mono truncate text-[11px]' : 'truncate text-[11px]'}>
              {activeLabel}
            </span>
            <ChevronDownIcon className="h-3 w-3 shrink-0 opacity-70" />
          </Button>
        }
      />
      <PopoverPopup
        side="top"
        align="start"
        sideOffset={8}
        className="w-[336px] p-2.5"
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
          <ScrollArea className="max-h-[240px]">
            <div className="flex flex-col gap-2 pr-1">
              {readyRows.length > 0 && (
                <div className="flex flex-col gap-0.5" data-testid="agent-model-group-ready">
                  <div className="px-2 py-0.5 text-[10.5px] font-semibold text-[var(--rh-success)]">
                    {t('core.agent.model.groupReady')}
                  </div>
                  {readyRows.map(renderRow)}
                </div>
              )}

              {catalogRows.length > 0 && (
                <div className="flex flex-col gap-0.5" data-testid="agent-model-group-catalog">
                  <div className="px-2 py-0.5 text-[10.5px] font-semibold text-[var(--rh-text-muted)]">
                    {t('core.agent.model.groupCatalog')}
                  </div>
                  {catalogRows.map(renderRow)}
                </div>
              )}

              {readyRows.length === 0 && catalogRows.length === 0 && (
                <div
                  className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-3 py-4 text-center text-[11.5px] text-[var(--rh-text-muted)]"
                  data-testid="agent-model-empty-search"
                >
                  {t('core.agent.model.noResults')}
                </div>
              )}
            </div>
          </ScrollArea>

          {(clickedCatalogRow || !selectedIsReady) && onConfigureInSettings && (
            <div
              className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] p-2 text-[11px] text-[var(--rh-warning)]"
              data-testid="agent-model-unconfigured-notice"
            >
              <span className="min-w-0 leading-snug">
                {clickedCatalogRow
                  ? t('core.agent.model.catalogSelectHint', {
                      provider: clickedCatalogRow.providerLabel,
                    })
                  : selectedIsMagpie && magpieKnownOffline
                    ? t('core.agent.model.magpieOfflineHint')
                    : t('core.agent.model.unconfiguredHint')}
              </span>
              <div className="flex justify-end">
                <Button
                  size="xs"
                  variant="default"
                  data-testid="agent-model-configure-settings-btn"
                  onClick={() => {
                    setOpen(false);
                    setClickedCatalogRow(null);
                    onConfigureInSettings();
                  }}
                >
                  <Settings2Icon className="h-3 w-3" />
                  <span>{t('core.agent.model.configureInSettings')}</span>
                </Button>
              </div>
            </div>
          )}
        </div>
      </PopoverPopup>
    </Popover>
  );
}
