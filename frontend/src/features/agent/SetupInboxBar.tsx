import {
  AlertTriangleIcon,
  ArrowRightIcon,
  CheckCircle2Icon,
  ChevronDownIcon,
  KeyRoundIcon,
  RefreshCwIcon,
  ServerIcon,
  SparklesIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useCallback, useState } from 'react';
import { Badge, Button, Popover, PopoverPopup, PopoverTrigger } from '@/components/ui';
import type { SetupInboxItem, SetupInboxStatus, SetupQuickAction } from '@/lib/bridge';
import { hasCjk, translate } from '@/lib/i18n';
import { isZhLocale, toStrictAsciiMono } from '@/lib/runbook-utils';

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

function localizedText(locale: string, zh?: string, en?: string): string {
  if (isZhLocale(locale)) return zh || en || '';
  return en || zh || '';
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
  const [confirmClearId, setConfirmClearId] = useState<string>('');
  const [clearingId, setClearingId] = useState<string>('');

  const t = useCallback(
    (key: string, vars?: Record<string, string | number>) => translate(locale, key, vars),
    [locale],
  );

  const handleOpenSettingsAi = () => {
    setOpen(false);
    setConfirmClearId('');
    onOpenSettingsAi();
  };

  const handleOpenDrawer = (req: ConfigDrawerOpenRequest) => {
    setOpen(false);
    setConfirmClearId('');
    onOpenConfigDrawer(req);
  };

  const handleQuickAction = (item: SetupInboxItem, action: SetupQuickAction) => {
    if (
      action.prompt === 'open:probe_panel' ||
      (item.id === 'cloudflare' &&
        (action.id === 'cf-deploy-panel' ||
          action.label.includes('探针') ||
          (action.labelEn ?? '').toLowerCase().includes('probe')))
    ) {
      handleOpenDrawer({
        targetKind: 'probe_panel',
        targetId: 'probe_panel',
        mode: status?.probePanel.configured ? 'migrate' : 'deploy',
      });
      return;
    }
    handleOpenDrawer({
      targetKind: 'connector',
      targetId: item.id,
      mode: 'use',
      actionLabel: localizedText(locale, action.label, action.labelEn),
      actionPrompt: action.prompt,
    });
  };

  const handleConfirmClear = async (id: string) => {
    if (clearingId) return;
    setClearingId(id);
    try {
      await onClearConnectorKey(id);
      setConfirmClearId('');
    } finally {
      setClearingId('');
    }
  };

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

  const todoConnectors = llmReady
    ? status.items.filter(
        (it) => it.status === 'expired' || (it.builtin && it.status === 'unconfigured'),
      )
    : [];

  const readyConnectors = llmReady
    ? status.items.filter(
        (it) =>
          it.status === 'ready' ||
          it.status === 'partial' ||
          it.status === 'unreachable',
      )
    : [];

  const panelTodo = llmReady && !status.probePanel.configured;
  const totalTodoCount = todoConnectors.length + (panelTodo ? 1 : 0);

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setConfirmClearId('');
      }}
    >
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

      <PopoverPopup
        side="bottom"
        align="end"
        sideOffset={8}
        data-testid="setup-inbox-popover"
        className="w-[446px] max-w-[calc(100vw-20px)] max-h-[calc(100vh-64px)] overflow-y-auto rounded-[12px] p-0"
      >
        <div className="flex items-start justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-3.5 py-2.5">
          <div className="min-w-0">
            <div className="text-[13px] font-semibold text-[var(--rh-text-primary)]">
              {t('setup.inbox.title')}
            </div>
            <div className="mt-0.5 text-[11px] text-[var(--rh-text-muted)]">
              {llmReady ? t('setup.inbox.subtitleReady') : t('setup.inbox.subtitleLlmMissing')}
            </div>
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            {llmReady && (
              <Button
                type="button"
                variant="outline"
                size="xs"
                disabled={refreshing}
                aria-label={t('setup.inbox.refreshBtn')}
                data-testid="setup-inbox-refresh-btn"
                onClick={() => void onRefreshHealth()}
                className="h-6 gap-1 px-2 text-[11px]"
              >
                <RefreshCwIcon
                  className={`h-3 w-3 shrink-0 ${refreshing ? 'animate-spin' : ''}`}
                  aria-hidden="true"
                />
                <span>{refreshing ? t('setup.inbox.refreshingBtn') : t('setup.inbox.refreshBtn')}</span>
              </Button>
            )}
            <Button
              type="button"
              variant="ghost"
              size="xs"
              aria-label={t('setup.inbox.closeBtn')}
              data-testid="setup-inbox-close-btn"
              onClick={() => setOpen(false)}
              className="h-6 px-1.5 text-[11px]"
            >
              <XIcon className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          </div>
        </div>

        {/* STRICT PREREQUISITE SEPARATION: when !llmReady, show ONLY the prerequisite gate card */}
        {!llmReady ? (
          <div
            className="flex flex-col gap-2.5 p-3.5"
            data-testid="setup-inbox-prereq-gate"
          >
            <div className="flex items-start gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] p-3">
              <AlertTriangleIcon
                className="mt-0.5 h-4 w-4 shrink-0 text-[var(--rh-danger)]"
                aria-hidden="true"
              />
              <div className="min-w-0 flex-1">
                <div className="text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                  {t('setup.inbox.prereqTitle')}
                </div>
                <p className="mt-1 mb-0 text-[11.5px] leading-relaxed text-[var(--rh-text-secondary)]">
                  {t('setup.inbox.prereqDesc')}
                </p>
              </div>
            </div>
            <div className="flex justify-end">
              <Button
                type="button"
                variant="primary"
                size="sm"
                data-testid="setup-inbox-open-settings-ai"
                onClick={handleOpenSettingsAi}
                className="gap-1.5"
              >
                <span>{t('setup.inbox.prereqCta')}</span>
                <ArrowRightIcon className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            </div>
          </div>
        ) : (
          <div className="flex flex-col divide-y divide-[var(--rh-border-subtle)]">
            {/* Section 1: Pending / Expired items */}
            <div className="px-3.5 py-2.5" data-testid="setup-inbox-todo-section">
              <div className="mb-2 flex items-center justify-between gap-2 text-[11px] font-semibold text-[var(--rh-text-muted)]">
                <span>{t('setup.inbox.sectionTodo', { count: totalTodoCount })}</span>
                <span className="font-normal">{t('setup.inbox.sectionTodoHint')}</span>
              </div>

              {totalTodoCount === 0 ? (
                <div
                  className="flex items-center gap-1.5 py-1 text-[12px] text-[var(--rh-success)]"
                  data-testid="setup-inbox-all-ready-hint"
                >
                  <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                  <span>{t('setup.inbox.allReadyHint')}</span>
                </div>
              ) : (
                <div className="flex flex-col gap-2">
                  {todoConnectors.map((item) => {
                    const isExpired = item.status === 'expired';
                    const desc = isExpired
                      ? item.lastError || t('setup.inbox.expiredDesc')
                      : localizedText(locale, item.desc, item.descEn);
                    return (
                      <div
                        key={item.id}
                        data-testid={`setup-inbox-todo-${item.id}`}
                        className={`flex items-start justify-between gap-2.5 rounded-[9px] border p-2.5 ${
                          isExpired
                            ? 'border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)]'
                            : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)]'
                        }`}
                      >
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                            <span>{localizedText(locale, item.name, item.nameEn)}</span>
                            {!item.builtin && (
                              <Badge variant="primary" className="text-[10px]">
                                {t('setup.inbox.badgeMultiAccount')}
                              </Badge>
                            )}
                            <Badge variant={isExpired ? 'danger' : 'warning'} className="text-[10px]">
                              {isExpired ? t('setup.inbox.badgeExpired') : t('setup.inbox.badgePending')}
                            </Badge>
                            {item.accountLabel && (
                              <span
                                className={
                                  hasCjk(item.accountLabel)
                                    ? 'text-[10.5px] font-normal text-[var(--rh-text-muted)]'
                                    : 'mono text-[10.5px] font-normal text-[var(--rh-text-muted)]'
                                }
                              >
                                {item.accountLabel}
                              </span>
                            )}
                          </div>
                          <div className="mt-1 text-[11.5px] leading-snug text-[var(--rh-text-secondary)]">
                            {desc}
                          </div>
                        </div>
                        <Button
                          type="button"
                          size="xs"
                          variant={isExpired ? 'danger' : 'primary'}
                          data-testid={`setup-inbox-cta-${item.id}`}
                          onClick={() =>
                            handleOpenDrawer({
                              targetKind: 'connector',
                              targetId: item.id,
                              mode: isExpired ? 'rotate' : 'setup',
                            })
                          }
                          className="shrink-0"
                        >
                          {isExpired ? t('setup.inbox.ctaRotateExpired') : t('setup.inbox.ctaSetup')}
                        </Button>
                      </div>
                    );
                  })}

                  {panelTodo && (
                    <div
                      data-testid="setup-inbox-todo-probe_panel"
                      className="flex items-start justify-between gap-2.5 rounded-[9px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5"
                    >
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                          <ServerIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" aria-hidden="true" />
                          <span>{t('setup.inbox.probePanelTodoTitle')}</span>
                          <Badge variant="warning" className="text-[10px]">
                            {t('setup.inbox.probePanelNotDeployed')}
                          </Badge>
                        </div>
                        <div className="mt-1 text-[11.5px] leading-snug text-[var(--rh-text-secondary)]">
                          {t('setup.inbox.probePanelTodoDesc')}
                        </div>
                      </div>
                      <Button
                        type="button"
                        size="xs"
                        variant="primary"
                        data-testid="setup-inbox-cta-probe_panel"
                        onClick={() =>
                          handleOpenDrawer({
                            targetKind: 'probe_panel',
                            targetId: 'probe_panel',
                            mode: 'deploy',
                          })
                        }
                        className="shrink-0"
                      >
                        {t('setup.inbox.ctaDeployPanel')}
                      </Button>
                    </div>
                  )}
                </div>
              )}
            </div>

            {/* Section 2: Configured Platforms & Running Probe Panel */}
            {(readyConnectors.length > 0 || status.probePanel.configured) && (
              <div className="px-3.5 py-2.5" data-testid="setup-inbox-ready-section">
                <div className="mb-2 text-[11px] font-semibold text-[var(--rh-text-muted)]">
                  {t('setup.inbox.sectionReady')}
                </div>
                <div className="flex flex-col gap-2">
                  {readyConnectors.map((item) => {
                    const isPartial = item.status === 'partial';
                    const isUnreachable = item.status === 'unreachable';
                    const acctLabel = (item.accountLabel || '').trim();
                    const acctIsAscii = Boolean(acctLabel) && !hasCjk(acctLabel);
                    const isConfirmingClear = confirmClearId === item.id;
                    return (
                      <div
                        key={item.id}
                        data-testid={`setup-inbox-ready-${item.id}`}
                        className="rounded-[9px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5"
                      >
                        <div className="flex flex-wrap items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                          <span>{localizedText(locale, item.name, item.nameEn)}</span>
                          {!item.builtin && (
                            <Badge variant="primary" className="text-[10px]">
                              {t('setup.inbox.badgeMultiAccount')}
                            </Badge>
                          )}
                          <Badge
                            variant={isPartial || isUnreachable ? 'warning' : 'success'}
                            className="text-[10px]"
                          >
                            {isUnreachable
                              ? t('setup.inbox.badgeUnreachable')
                              : isPartial
                                ? t('setup.inbox.badgePartial')
                                : t('setup.inbox.badgeReady')}
                          </Badge>
                          {typeof item.keyVersion === 'number' && item.keyVersion > 0 && (
                            <span className="mono text-[10.5px] font-normal text-[var(--rh-text-muted)]">
                              {toStrictAsciiMono(`v${item.keyVersion}`)}
                            </span>
                          )}
                          {item.expiringSoon && (
                            <Badge variant="warning" className="text-[10px]">
                              {t('setup.inbox.badgeExpiringSoon')}
                            </Badge>
                          )}
                          {acctLabel && (
                            <span
                              className={
                                acctIsAscii
                                  ? 'mono text-[10.5px] font-normal text-[var(--rh-text-muted)]'
                                  : 'text-[10.5px] font-normal text-[var(--rh-text-muted)]'
                              }
                            >
                              {acctLabel}
                            </span>
                          )}
                        </div>

                        {isUnreachable && (
                          <div className="mt-1 text-[11px] text-[var(--rh-warning)]">
                            {t('setup.inbox.unreachableDesc')}
                          </div>
                        )}

                        <div className="mt-2 flex flex-wrap items-center gap-1.5">
                          {(item.quickActions ?? []).map((act) => {
                            const actLabel = localizedText(locale, act.label, act.labelEn);
                            return (
                              <button
                                key={act.id}
                                type="button"
                                data-testid={`setup-inbox-action-${item.id}-${act.id}`}
                                onClick={() => handleQuickAction(item, act)}
                                className="inline-flex cursor-pointer items-center gap-1 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-0.5 text-[11px] text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-primary-border)] hover:bg-[var(--rh-primary-soft)] hover:text-[var(--rh-brand-text)]"
                              >
                                <SparklesIcon className="h-2.5 w-2.5 shrink-0" aria-hidden="true" />
                                <span>{actLabel}</span>
                              </button>
                            );
                          })}

                          <button
                            type="button"
                            data-testid={`setup-inbox-rotate-${item.id}`}
                            onClick={() =>
                              handleOpenDrawer({
                                targetKind: 'connector',
                                targetId: item.id,
                                mode: 'rotate',
                              })
                            }
                            className="inline-flex cursor-pointer items-center gap-1 rounded-full border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]/50 px-2 py-0.5 text-[11px] font-medium text-[var(--rh-brand-text)] transition-colors hover:bg-[var(--rh-primary-soft)]"
                          >
                            <KeyRoundIcon className="h-2.5 w-2.5 shrink-0" aria-hidden="true" />
                            <span>
                              {isPartial
                                ? t('setup.inbox.ctaUpgradeScopes')
                                : t('setup.inbox.ctaRotate')}
                            </span>
                          </button>

                          {isConfirmingClear ? (
                            <span className="inline-flex items-center gap-1">
                              <button
                                type="button"
                                disabled={clearingId === item.id}
                                data-testid={`setup-inbox-clear-confirm-${item.id}`}
                                onClick={() => void handleConfirmClear(item.id)}
                                className="inline-flex cursor-pointer items-center gap-1 rounded-full border border-[var(--rh-danger-border)] bg-[var(--rh-danger)] px-2 py-0.5 text-[11px] font-medium text-white transition-opacity disabled:opacity-60"
                              >
                                {t('setup.inbox.clearConfirm')}
                              </button>
                              <button
                                type="button"
                                data-testid={`setup-inbox-clear-cancel-${item.id}`}
                                onClick={() => setConfirmClearId('')}
                                className="inline-flex cursor-pointer items-center rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2 py-0.5 text-[11px] text-[var(--rh-text-secondary)]"
                              >
                                {t('setup.inbox.clearCancel')}
                              </button>
                            </span>
                          ) : (
                            <button
                              type="button"
                              data-testid={`setup-inbox-clear-${item.id}`}
                              onClick={() => setConfirmClearId(item.id)}
                              className="inline-flex cursor-pointer items-center gap-1 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-0.5 text-[11px] text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-danger-border)] hover:bg-[var(--rh-danger-soft)] hover:text-[var(--rh-danger)]"
                            >
                              <Trash2Icon className="h-2.5 w-2.5 shrink-0" aria-hidden="true" />
                              <span>{t('setup.inbox.ctaClearKey')}</span>
                            </button>
                          )}
                        </div>
                      </div>
                    );
                  })}

                  {status.probePanel.configured && (
                    <div
                      data-testid="setup-inbox-ready-probe_panel"
                      className="rounded-[9px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5"
                    >
                      <div className="flex flex-wrap items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                        <ServerIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" aria-hidden="true" />
                        <span>{t('setup.inbox.probePanelTitle')}</span>
                        <Badge variant="success" className="text-[10px]">
                          {t('setup.inbox.probePanelRunning')}
                        </Badge>
                        {status.probePanel.targetLabel && (
                          <span
                            className={
                              hasCjk(status.probePanel.targetLabel)
                                ? 'text-[11px] font-normal text-[var(--rh-text-muted)]'
                                : 'mono text-[11px] font-normal text-[var(--rh-text-muted)]'
                            }
                          >
                            {status.probePanel.targetLabel}
                          </span>
                        )}
                      </div>
                      <div className="mt-2 flex flex-wrap items-center gap-1.5">
                        <button
                          type="button"
                          data-testid="setup-inbox-migrate-panel"
                          onClick={() =>
                            handleOpenDrawer({
                              targetKind: 'probe_panel',
                              targetId: 'probe_panel',
                              mode: 'migrate',
                            })
                          }
                          className="inline-flex cursor-pointer items-center gap-1 rounded-full border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]/50 px-2 py-0.5 text-[11px] font-medium text-[var(--rh-brand-text)] transition-colors hover:bg-[var(--rh-primary-soft)]"
                        >
                          <span>{t('setup.inbox.ctaMigratePanel')}</span>
                        </button>
                      </div>
                    </div>
                  )}
                </div>
              </div>
            )}
          </div>
        )}
      </PopoverPopup>
    </Popover>
  );
}

export const SetupInboxBar = memo(SetupInboxBarImpl);
SetupInboxBar.displayName = 'SetupInboxBar';
