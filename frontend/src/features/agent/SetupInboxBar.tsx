import { CheckCircle2Icon, ChevronDownIcon } from 'lucide-react';
import type * as React from 'react';
import { lazy, memo, Suspense, useCallback, useState } from 'react';
import { Popover, PopoverTrigger } from '@/components/ui';
import type { SetupInboxStatus } from '@/lib/bridge';
import { translate } from '@/lib/i18n';

const LazySetupInboxPopoverContent = lazy(() =>
  import('./SetupInboxPopoverContent').then((m) => ({
    default: m.SetupInboxPopoverContent,
  })),
);

export type ConfigDrawerMode = 'setup' | 'rotate' | 'deploy' | 'migrate' | 'use';

export interface ConfigDrawerOpenRequest {
  targetKind?: 'connector' | 'probe_panel';
  targetId: string;
  mode: ConfigDrawerMode;
  actionLabel?: string;
  actionPrompt?: string;
}

export interface SetupInboxBarProps {
  status: SetupInboxStatus | null;
  locale: string;
  refreshing?: boolean;
  onRefreshHealth: () => Promise<void> | void;
  onOpenSettingsAi: () => void;
  onOpenConfigDrawer: (req: ConfigDrawerOpenRequest) => void;
  onClearConnectorKey: (id: string) => Promise<void> | void;
}

function SetupInboxBarImpl({
  status,
  locale,
  refreshing = false,
  onRefreshHealth,
  onOpenSettingsAi,
  onOpenConfigDrawer,
  onClearConnectorKey,
}: SetupInboxBarProps): React.ReactElement | null {
  const [open, setOpen] = useState(false);

  const t = useCallback(
    (key: string, vars?: Record<string, string | number>) => translate(locale, key, vars),
    [locale],
  );

  const handleOpenSettingsAi = useCallback(() => {
    setOpen(false);
    onOpenSettingsAi();
  }, [onOpenSettingsAi]);

  const handleOpenDrawer = useCallback(
    (req: ConfigDrawerOpenRequest) => {
      setOpen(false);
      onOpenConfigDrawer(req);
    },
    [onOpenConfigDrawer],
  );

  if (!status) {
    return null;
  }

  const llmReady = Boolean(status.llmReady);
  const pendingCount = status.pendingCount;
  const expiredCount = status.expiredCount;

  const isErrorTone = !llmReady || expiredCount > 0;
  const isAllClear = llmReady && pendingCount === 0 && expiredCount === 0;

  const pillLabel = !llmReady
    ? t('setup.inbox.pillLlmMissing')
    : expiredCount > 0
      ? t('setup.inbox.pillExpired', { expired: expiredCount, pending: pendingCount })
      : pendingCount > 0
        ? t('setup.inbox.pillPending', { count: pendingCount })
        : t('setup.inbox.pillAllClear');

  const pillToneClass = isErrorTone
    ? 'border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] text-[var(--rh-danger)]'
    : isAllClear
      ? 'border-[var(--rh-success-border)] bg-[var(--rh-success-soft)] text-[var(--rh-success)]'
      : 'border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] text-[var(--rh-warning)]';

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <button
            type="button"
            title={pillLabel}
            aria-label={pillLabel}
            aria-haspopup="dialog"
            aria-expanded={open}
            data-testid="setup-inbox-trigger"
            data-setup-state={
              !llmReady
                ? 'llm-missing'
                : expiredCount > 0
                  ? 'expired'
                  : pendingCount > 0
                    ? 'pending'
                    : 'all-clear'
            }
            className={
              isAllClear
                ? 'inline-flex h-[24px] w-[24px] shrink-0 cursor-pointer items-center justify-center rounded-full border border-[var(--rh-border-subtle)] bg-transparent text-[var(--rh-text-muted)] transition-colors outline-none hover:border-[var(--rh-border-default)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)] focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]'
                : `inline-flex h-[22px] max-w-[240px] shrink-0 cursor-pointer items-center gap-1.5 rounded-full border px-2 text-[11px] leading-none font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] ${pillToneClass}`
            }
          >
            {isAllClear ? (
              <CheckCircle2Icon className="h-3.5 w-3.5 text-[var(--rh-success)]" aria-hidden="true" />
            ) : (
              <>
                <span className="relative inline-flex h-1.5 w-1.5 shrink-0 rounded-full bg-current">
                  <span
                    aria-hidden="true"
                    className="absolute -inset-[2px] animate-ping rounded-full bg-current opacity-45 motion-reduce:animate-none"
                  />
                </span>
                <span className="truncate whitespace-nowrap">{pillLabel}</span>
                <ChevronDownIcon className="h-3 w-3 shrink-0 opacity-80" aria-hidden="true" />
              </>
            )}
          </button>
        }
      />

      {open && (
        <Suspense fallback={null}>
          <LazySetupInboxPopoverContent
            status={status}
            locale={locale}
            refreshing={refreshing}
            onClose={() => setOpen(false)}
            onRefreshHealth={onRefreshHealth}
            onOpenSettingsAi={handleOpenSettingsAi}
            onOpenConfigDrawer={handleOpenDrawer}
            onClearConnectorKey={onClearConnectorKey}
          />
        </Suspense>
      )}
    </Popover>
  );
}

export const SetupInboxBar = memo(SetupInboxBarImpl);
SetupInboxBar.displayName = 'SetupInboxBar';
