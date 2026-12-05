import { ClockIcon, MoreHorizontalIcon, RotateCcwIcon, Trash2Icon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import { Popover, PopoverPopup, PopoverTrigger, cn } from '@/components/ui';
import type { FlowFullDTO, FlowListItemDTO } from '@/lib/bridge';
import { translate, translateWithFallback } from '@/lib/i18n';
import { normalizeFlowStatus, toStrictAsciiMono } from '@/lib/runbook-utils';
import { formatScheduleLabel, localizeFlowName } from './flowUtils';

function sidebarStatusDotClass(status: string): string {
  const norm = normalizeFlowStatus(status);
  if (norm === 'passed') return 'bg-[var(--rh-success)]';
  if (norm === 'running' || norm === 'waiting_choice' || norm === 'partial' || norm === 'paused') {
    return 'bg-[var(--rh-warning)]';
  }
  if (norm === 'failed') return 'bg-[var(--rh-danger)]';
  return 'bg-[var(--rh-text-muted)]/45';
}

export interface FlowSidebarProps {
  locale: string;
  flows: FlowListItemDTO[];
  activeSlug: string;
  activeRunStatus: string;
  desktopCollapsed?: boolean;
  mobileOpen?: boolean;
  onCloseMobile?: () => void;
  onSelectFlow: (slug: string) => void;
  onOpenNewModal: () => void;
}

export function FlowSidebar({
  locale,
  flows,
  activeSlug,
  activeRunStatus,
  desktopCollapsed = false,
  mobileOpen = false,
  onCloseMobile,
  onSelectFlow,
  onOpenNewModal,
}: FlowSidebarProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  useEffect(() => {
    if (!mobileOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onCloseMobile?.();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [mobileOpen, onCloseMobile]);

  const listAriaLabel = translateWithFallback(
    locale,
    'flow.runbook.listAria',
    '流程列表',
    'Runbook List',
  );

  const sidebarInner = (
    <>
      <div className="flex min-h-0 flex-1 flex-col">
        <div className="flex shrink-0 items-center justify-between gap-2 px-2 pt-1 pb-3">
          <span className="truncate text-[14px] font-medium tracking-[-0.01em] text-[var(--rh-text-primary)]">
            {translateWithFallback(locale, 'core.shell.nav.workflows', '流程', 'Flows')}
          </span>
          <button
            type="button"
            data-testid="flow-new-btn"
            onClick={() => {
              onCloseMobile?.();
              onOpenNewModal();
            }}
            className="h-7 shrink-0 cursor-pointer rounded-md border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2.5 text-[12px] font-normal text-[var(--rh-text-primary)] transition-colors hover:bg-[var(--rh-bg-muted)]"
          >
            {translateWithFallback(locale, 'flow.runbook.newShortBtn', '新建', 'New')}
          </button>
        </div>

        <div
          data-testid="flow-sidebar-list"
          className="min-h-0 flex-1 space-y-0.5 overflow-y-auto"
        >
          {flows.length === 0 ? (
            <div className="px-2 py-2.5 text-[12px] leading-relaxed text-[var(--rh-text-muted)]">
              {translateWithFallback(
                locale,
                'flow.runbook.emptySidebarHint',
                '暂无流程，点击右上角「新建」开始',
                'No flows yet. Click New to get started.',
              )}
            </div>
          ) : (
            flows.map((item) => {
              const isActive = item.slug === activeSlug;
              const effectiveDotStatus =
                isActive && activeRunStatus && activeRunStatus !== 'idle'
                  ? activeRunStatus
                  : item.lastRun?.status || 'idle';
              const displayName = localizeFlowName(item.slug, item.name, locale);
              return (
                <button
                  key={item.slug}
                  type="button"
                  data-testid={`flow-sidebar-item-${item.slug}`}
                  aria-current={isActive ? 'page' : undefined}
                  onClick={() => {
                    onCloseMobile?.();
                    if (item.slug !== activeSlug) onSelectFlow(item.slug);
                  }}
                  className={cn(
                    'flex w-full cursor-pointer items-center justify-between gap-2 rounded-lg px-2 py-2 text-left text-[13px] transition-colors',
                    isActive
                      ? 'bg-[var(--rh-bg-muted)] font-medium text-[var(--rh-text-primary)]'
                      : 'text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-muted)]/70',
                  )}
                >
                  <div className="flex min-w-0 items-center gap-2">
                    <span
                      className={cn(
                        'h-1.5 w-1.5 shrink-0 rounded-full',
                        sidebarStatusDotClass(effectiveDotStatus),
                      )}
                      aria-hidden="true"
                    />
                    <span className="truncate">{displayName}</span>
                  </div>
                  <span className="tnum shrink-0 text-[12px] font-normal text-[var(--rh-text-muted)]">
                    {t('flow.sidebar.stepsCount', { count: item.stepCount })}
                  </span>
                </button>
              );
            })
          )}
        </div>
      </div>

      <div
        data-testid="flow-sidebar-footer"
        className="flex shrink-0 items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] px-2 pt-2.5 text-[12px] text-[var(--rh-text-muted)]"
      >
        <span className="truncate">
          {translateWithFallback(locale, 'flow.runbook.sidebarTitle', '运行手册', 'Runbooks')}
        </span>
        <span className="mono tnum shrink-0" data-testid="flow-sidebar-count">
          {toStrictAsciiMono(String(flows.length))}
        </span>
      </div>
    </>
  );

  return (
    <>
      <aside
        id="flow-sidebar-panel"
        aria-label={listAriaLabel}
        aria-hidden={desktopCollapsed || undefined}
        data-testid="flow-sidebar"
        data-collapsed={desktopCollapsed ? 'true' : 'false'}
        className={cn(
          'rh-flow-sidebar hidden w-[232px] shrink-0 flex-col justify-between border-r border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-3 md:flex',
          desktopCollapsed && 'is-collapsed',
        )}
      >
        {!desktopCollapsed && sidebarInner}
      </aside>

      {mobileOpen && (
        <div
          className="fixed inset-0 z-40 flex md:hidden"
          role="dialog"
          aria-modal="true"
          aria-label={listAriaLabel}
        >
          <div
            className="flex w-[248px] shrink-0 flex-col justify-between border-r border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-3 shadow-[var(--rh-shadow-modal)]"
            data-testid="flow-sidebar-mobile"
          >
            {sidebarInner}
          </div>
          <button
            type="button"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => onCloseMobile?.()}
            className="flex-1 bg-black/25"
          />
        </div>
      )}
    </>
  );
}

export interface FlowOverflowMenuProps {
  locale: string;
  activeFlow: FlowFullDTO | null;
  onOpenScheduleModal: () => void;
  onUndoAiChange: () => void;
  onOpenDeleteConfirm: () => void;
}

export function FlowOverflowMenu({
  locale,
  activeFlow,
  onOpenScheduleModal,
  onUndoAiChange,
  onOpenDeleteConfirm,
}: FlowOverflowMenuProps): React.ReactElement | null {
  const t = (k: string) => translate(locale, k);
  const [open, setOpen] = useState(false);
  if (!activeFlow) return null;

  const hasActiveSchedule = Boolean(activeFlow.schedules?.some((s) => s.enabled));
  const scheduleSummary = formatScheduleLabel(activeFlow.schedules ?? [], locale);

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <button
            type="button"
            aria-label={translateWithFallback(
              locale,
              'flow.runbook.moreActions',
              '更多操作',
              'More actions',
            )}
            data-testid="flow-overflow-menu-btn"
            className="inline-flex h-8 w-8 cursor-pointer items-center justify-center rounded-lg border border-transparent text-[var(--rh-text-muted)] transition-colors hover:border-[var(--rh-border-subtle)] hover:bg-[var(--rh-bg-surface)] hover:text-[var(--rh-text-primary)]"
          />
        }
      >
        <MoreHorizontalIcon className="h-4 w-4" aria-hidden="true" />
      </PopoverTrigger>
      <PopoverPopup
        align="end"
        data-testid="flow-overflow-menu"
        className="w-[210px] space-y-0.5 p-1.5 text-[13px]"
      >
        <button
          type="button"
          data-testid="flow-menu-schedule"
          onClick={() => {
            setOpen(false);
            onOpenScheduleModal();
          }}
          className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-md px-2.5 py-1.5 text-left text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
        >
          <span className="inline-flex items-center gap-2">
            <ClockIcon className="h-3.5 w-3.5" />
            <span>{t('flow.topbar.schedule')}</span>
          </span>
          {hasActiveSchedule && (
            <span className="text-[12px] text-[var(--rh-text-muted)]">{scheduleSummary}</span>
          )}
        </button>

        {activeFlow.detail.summary.hasUndo && (
          <button
            type="button"
            data-testid="flow-menu-undo"
            onClick={() => {
              setOpen(false);
              onUndoAiChange();
            }}
            className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
          >
            <RotateCcwIcon className="h-3.5 w-3.5" />
            <span>{t('flow.undo.btn')}</span>
          </button>
        )}

        <div className="my-1 border-t border-[var(--rh-border-subtle)]" />

        <button
          type="button"
          data-testid="flow-menu-delete"
          onClick={() => {
            setOpen(false);
            onOpenDeleteConfirm();
          }}
          className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-[var(--rh-danger)] hover:bg-[var(--rh-danger-soft)]"
        >
          <Trash2Icon className="h-3.5 w-3.5" />
          <span>{t('flow.topbar.deleteFlow')}</span>
        </button>
      </PopoverPopup>
    </Popover>
  );
}
