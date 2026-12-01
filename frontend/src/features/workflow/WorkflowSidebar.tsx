import {
  ClockIcon,
  CopyIcon,
  PanelLeftCloseIcon,
  PanelLeftOpenIcon,
  PlusIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useState } from 'react';
import {
  Badge,
  Button,
  ConfirmDialog,
  ScrollArea,
  Switch,
} from '@/components/ui';
import { stripCjkInMono, translate } from '@/lib/i18n';
import type { HostRecord } from '@/lib/bridge';
import type {
  OfficialTemplateMeta,
  RunDetail,
  WorkflowDefinition,
} from '@/lib/workflow-types';
import {
  formatWorkflowText,
  isZhLocale,
  localizeRunStatus,
  localizeWorkflowName,
  runStatusBadgeVariant,
} from './workflowLocalization';

export interface WorkflowSidebarProps {
  locale: string;
  workflows: WorkflowDefinition[];
  /** Optional hosts list used to render concise target host hints per playbook row. */
  hosts?: HostRecord[];
  /** Optional templates list used purely to localize template-derived workflow names. */
  templates?: OfficialTemplateMeta[];
  runs: RunDetail[];
  selectedWorkflowId: string;
  collapsed?: boolean;
  onToggleCollapse?: () => void;
  busyCronWorkflowId?: string | null;
  deletingWorkflowId?: string | null;
  onSelectWorkflow: (wf: WorkflowDefinition) => void;
  /** Opens NewPlaybookModal (Blank / AI 1-liner / 4 single-line starter templates). */
  onNewPlaybook?: () => void;
  /** @deprecated Backward-compatible alias for onNewPlaybook. */
  onCreateBlank?: () => void;
  /** @deprecated Templates moved to NewPlaybookModal in Wave 24; kept optional for smooth migration. */
  onCloneTemplate?: (tpl: OfficialTemplateMeta) => void | Promise<void>;
  /** @deprecated Templates moved to NewPlaybookModal in Wave 24; kept optional for smooth migration. */
  cloningTemplateId?: string | null;
  onDuplicateWorkflow?: (wf: WorkflowDefinition) => void | Promise<void>;
  onToggleCron: (wf: WorkflowDefinition, enabled: boolean, expr?: string) => void | Promise<void>;
  onDeleteWorkflow: (wf: WorkflowDefinition) => void | Promise<void>;
}

/**
 * Wave 25 ultra-clean collapsible 208px Playbook Sidebar.
 * Shows only "+ New" and the focused "My Workflows" list with concise host hints and Draft/Trusted/Cron/Review status pills.
 */
export function WorkflowSidebar({
  locale,
  workflows,
  hosts = [],
  templates = [],
  runs,
  selectedWorkflowId,
  collapsed = false,
  onToggleCollapse,
  busyCronWorkflowId,
  deletingWorkflowId,
  onSelectWorkflow,
  onNewPlaybook,
  onCreateBlank,
  onDuplicateWorkflow,
  onToggleCron,
  onDeleteWorkflow,
}: WorkflowSidebarProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const t = (k: string, vars?: Record<string, string | number>) =>
    vars ? formatWorkflowText(translate(locale, k, vars), vars) : translate(locale, k);
  const hostNameById = new Map(hosts.map((h) => [h.id, h.name]));

  const formatHostHint = (wf: WorkflowDefinition): string => {
    if (wf.hostSelector?.mode === 'dynamic') {
      const rules = [
        ...(wf.hostSelector.tags ?? []),
        ...(wf.hostSelector.regions ?? []),
      ];
      const ruleLabel = rules.length > 0 ? rules.join('+') : isZh ? '全部在线' : 'Online';
      return isZh ? `动态 · ${ruleLabel}` : `Dynamic · ${ruleLabel}`;
    }
    const ids =
      wf.hostSelector?.mode === 'static' && wf.hostSelector.hostIds?.length
        ? wf.hostSelector.hostIds
        : (wf.targetHostIds ?? []);
    if (ids.length === 0) return '';
    if (ids.length === 1) return hostNameById.get(ids[0]) || ids[0];
    return isZh ? `${ids.length} 台主机` : `${ids.length} hosts`;
  };

  const [pendingDelete, setPendingDelete] = useState<WorkflowDefinition | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  const handleNewClick = () => {
    if (onNewPlaybook) {
      onNewPlaybook();
    } else if (onCreateBlank) {
      onCreateBlank();
    }
  };

  const latestRunFor = (wfId: string): RunDetail | undefined =>
    runs.find((r) => r.workflowId === wfId);

  const pendingDeleteName = pendingDelete
    ? localizeWorkflowName(pendingDelete, locale, templates)
    : '';
  const isDeletingPending = Boolean(
    pendingDelete && deletingWorkflowId === pendingDelete.id,
  );

  if (collapsed) {
    return (
      <aside
        className="flex h-full w-10 shrink-0 flex-col items-center gap-2 border-r border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)] py-2.5"
        data-testid="workflow-sidebar-collapsed"
      >
        {onToggleCollapse && (
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={t('workflow.sidebar.expand')}
            aria-expanded={false}
            data-testid="wf-sidebar-expand-btn"
            onClick={onToggleCollapse}
            className="h-7 w-7"
          >
            <PanelLeftOpenIcon className="h-4 w-4" />
          </Button>
        )}
        <Button
          type="button"
          size="icon"
          variant="primary"
          aria-label={t('workflow.sidebar.newFlow')}
          data-testid="wf-sidebar-new-btn"
          onClick={handleNewClick}
          className="h-7 w-7"
        >
          <PlusIcon className="h-3.5 w-3.5" />
        </Button>
      </aside>
    );
  }

  return (
    <aside
      className="flex h-full w-[208px] shrink-0 flex-col border-r border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)]"
      data-testid="workflow-sidebar"
    >
      {/* Top header + single clean "+ New" CTA */}
      <div className="flex flex-col gap-2 border-b border-[var(--rh-border-subtle)] px-2.5 py-2.5">
        <div className="flex items-center justify-between gap-1.5">
          <div className="flex min-w-0 items-center gap-1.5">
            <span className="truncate text-[12px] font-semibold text-[var(--rh-text-primary)]">
              {t('workflow.sidebar.myFlows')}
            </span>
            <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
              {workflows.length}
            </Badge>
          </div>
          {onToggleCollapse && (
            <Button
              type="button"
              size="icon"
              variant="ghost"
              aria-label={t('workflow.sidebar.collapse')}
              aria-expanded={true}
              data-testid="wf-sidebar-collapse-btn"
              onClick={onToggleCollapse}
              className="h-6 w-6 shrink-0"
            >
              <PanelLeftCloseIcon className="h-3.5 w-3.5" />
            </Button>
          )}
        </div>

        <Button
          type="button"
          size="xs"
          variant="primary"
          data-testid="wf-sidebar-new-btn"
          onClick={handleNewClick}
          className="w-full justify-center gap-1.5"
        >
          <PlusIcon className="h-3.5 w-3.5" />
          <span>{t('workflow.sidebar.newFlow')}</span>
        </Button>
      </div>

      {/* Focused My Workflows List (Zero permanent template cards!) */}
      <ScrollArea className="min-h-0 flex-1">
        <div className="flex flex-col gap-1.5 p-2" data-testid="wf-sidebar-my-list">
          {workflows.length === 0 ? (
            <div
              className="rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-subtle)] px-2.5 py-6 text-center text-[11px] leading-relaxed text-[var(--rh-text-muted)]"
              data-testid="wf-sidebar-empty"
            >
              {t('workflow.sidebar.emptyFlows')}
            </div>
          ) : (
            workflows.map((wf) => {
              const isSelected = wf.id === selectedWorkflowId;
              const latest = latestRunFor(wf.id);
              const wfTitle = localizeWorkflowName(wf, locale, templates);
              const stepCount = wf.nodes.filter(
                (n) => n.type !== 'trigger.form' && n.type !== 'trigger.cron',
              ).length;
              const cronBusy = busyCronWorkflowId === wf.id;
              const hostHint = formatHostHint(wf);

              const renderStatusPill = () => {
                if (wf.isDraftFromChat) {
                  return (
                    <Badge
                      variant="warning"
                      data-testid={`wf-sidebar-badge-draft-${wf.id}`}
                      className="shrink-0 px-1.5 py-0 text-[9.5px]"
                    >
                      {t('workflow.sidebar.badgeDraft')}
                    </Badge>
                  );
                }
                if (latest) {
                  return (
                    <Badge
                      variant={runStatusBadgeVariant(latest.status)}
                      className="shrink-0 px-1.5 py-0 text-[9.5px]"
                    >
                      {localizeRunStatus(locale, latest.status)}
                    </Badge>
                  );
                }
                if (wf.cronEnabled) {
                  return (
                    <Badge
                      variant="primary"
                      data-testid={`wf-sidebar-badge-cron-${wf.id}`}
                      className="shrink-0 px-1.5 py-0 text-[9.5px]"
                    >
                      {t('workflow.sidebar.badgeCron')}
                    </Badge>
                  );
                }
                if (wf.isTrusted) {
                  return (
                    <Badge
                      variant="success"
                      data-testid={`wf-sidebar-badge-trusted-${wf.id}`}
                      className="shrink-0 px-1.5 py-0 text-[9.5px]"
                    >
                      {t('workflow.sidebar.badgeTrusted')}
                    </Badge>
                  );
                }
                if (wf.trustReason && wf.trustReason !== 'read_only') {
                  return (
                    <Badge
                      variant="warning"
                      data-testid={`wf-sidebar-badge-review-${wf.id}`}
                      className="shrink-0 px-1.5 py-0 text-[9.5px]"
                    >
                      {t('workflow.sidebar.badgeReview')}
                    </Badge>
                  );
                }
                return (
                  <span className="shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                    {t('workflow.runbook.stepCount', { count: stepCount || wf.nodes.length })}
                  </span>
                );
              };

              return (
                <div
                  key={wf.id}
                  data-testid={`wf-sidebar-item-${wf.id}`}
                  data-selected={isSelected ? 'true' : 'false'}
                  className={`group flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border px-2 py-2 transition-colors ${
                    isSelected
                      ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)]/55'
                      : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)]/65 hover:border-[var(--rh-border-strong)] hover:bg-[var(--rh-bg-subtle)]'
                  }`}
                >
                  <button
                    type="button"
                    aria-current={isSelected ? 'true' : undefined}
                    data-testid={`wf-sidebar-select-${wf.id}`}
                    onClick={() => onSelectWorkflow(wf)}
                    className="flex w-full min-w-0 cursor-pointer flex-col gap-0.5 text-left"
                  >
                    <div className="flex items-start justify-between gap-1.5">
                      <span className="line-clamp-2 min-w-0 flex-1 text-[12px] font-medium leading-snug text-[var(--rh-text-primary)]">
                        {wfTitle}
                      </span>
                      {renderStatusPill()}
                    </div>
                    {hostHint && (
                      <span
                        className="truncate text-[10.5px] text-[var(--rh-text-muted)]"
                        data-testid={`wf-sidebar-host-hint-${wf.id}`}
                      >
                        {hostHint}
                      </span>
                    )}
                  </button>

                  {/* Compact inline cron toggle + clone + delete */}
                  <div className="flex items-center justify-between gap-1 pt-0.5">
                    <div
                      className="flex min-w-0 items-center gap-1.5"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <Switch
                        checked={Boolean(wf.cronEnabled)}
                        disabled={cronBusy}
                        aria-label={`${wfTitle} ${t('workflow.sidebar.cronOn')}`}
                        data-testid={`wf-sidebar-cron-${wf.id}`}
                        onCheckedChange={(checked) =>
                          void onToggleCron(wf, checked, wf.cronExpr || '0 * * * *')
                        }
                      />
                      {wf.cronEnabled ? (
                        <span className="mono flex min-w-0 items-center gap-0.5 truncate text-[10px] text-[var(--rh-primary)]">
                          <ClockIcon className="h-2.5 w-2.5 shrink-0" />
                          {stripCjkInMono(wf.cronExpr || '0 * * * *')}
                        </span>
                      ) : (
                        <span className="truncate text-[10px] text-[var(--rh-text-muted)]">
                          {t('workflow.sidebar.cronOff')}
                        </span>
                      )}
                    </div>

                    <div className="flex shrink-0 items-center gap-0.5">
                      {onDuplicateWorkflow && (
                        <Button
                          type="button"
                          size="icon"
                          variant="ghost"
                          aria-label={`${t('workflow.sidebar.cloneBtn')} ${wfTitle}`}
                          data-testid={`wf-sidebar-clone-${wf.id}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            void onDuplicateWorkflow(wf);
                          }}
                          className="h-5 w-5 text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                        >
                          <CopyIcon className="h-3 w-3" />
                        </Button>
                      )}
                      {!wf.isOfficial && (
                        <Button
                          type="button"
                          size="icon"
                          variant="ghost"
                          aria-label={`${t('workflow.sidebar.deleteBtn')} ${wfTitle}`}
                          data-testid={`wf-sidebar-delete-${wf.id}`}
                          disabled={deletingWorkflowId === wf.id}
                          onClick={(e) => {
                            e.stopPropagation();
                            setDeleteError(null);
                            setPendingDelete(wf);
                          }}
                          className="h-5 w-5 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
                        >
                          <Trash2Icon className="h-3 w-3" />
                        </Button>
                      )}
                    </div>
                  </div>
                </div>
              );
            })
          )}
        </div>
      </ScrollArea>

      {/* Route A ConfirmDialog for Deleting a Workflow */}
      <ConfirmDialog
        testId="wf-delete-confirm-dialog"
        open={Boolean(pendingDelete)}
        onOpenChange={(nextOpen) => {
          if (!nextOpen && !isDeletingPending) {
            setPendingDelete(null);
            setDeleteError(null);
          }
        }}
        title={t('workflow.action.deleteFlow')}
        description={
          pendingDelete
            ? t('workflow.confirm.deleteDesc', { name: pendingDeleteName })
            : ''
        }
        confirmLabel={t('workflow.sidebar.deleteBtn')}
        cancelLabel={t('core.confirm.cancel')}
        confirmVariant="danger"
        busy={isDeletingPending}
        error={deleteError}
        onConfirm={async () => {
          if (!pendingDelete) return;
          setDeleteError(null);
          try {
            await onDeleteWorkflow(pendingDelete);
            setPendingDelete(null);
          } catch (err) {
            setDeleteError(err instanceof Error ? err.message : String(err));
          }
        }}
      />
    </aside>
  );
}
