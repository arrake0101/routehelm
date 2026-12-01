import {
  ClockIcon,
  CopyIcon,
  Loader2,
  PanelLeftCloseIcon,
  PanelLeftOpenIcon,
  PlusIcon,
  SparklesIcon,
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
import type {
  OfficialTemplateMeta,
  RunDetail,
  WorkflowDefinition,
} from '@/lib/workflow-types';
import {
  formatWorkflowText,
  localizeRunStatus,
  localizeTemplateMeta,
  localizeWorkflowName,
  runStatusBadgeVariant,
} from './workflowLocalization';

export interface WorkflowSidebarProps {
  locale: string;
  workflows: WorkflowDefinition[];
  templates: OfficialTemplateMeta[];
  runs: RunDetail[];
  selectedWorkflowId: string;
  collapsed?: boolean;
  onToggleCollapse?: () => void;
  cloningTemplateId?: string | null;
  busyCronWorkflowId?: string | null;
  deletingWorkflowId?: string | null;
  onSelectWorkflow: (wf: WorkflowDefinition) => void;
  onCreateBlank: () => void;
  onCloneTemplate: (tpl: OfficialTemplateMeta) => void | Promise<void>;
  onDuplicateWorkflow?: (wf: WorkflowDefinition) => void | Promise<void>;
  onToggleCron: (wf: WorkflowDefinition, enabled: boolean, expr?: string) => void | Promise<void>;
  onDeleteWorkflow: (wf: WorkflowDefinition) => void | Promise<void>;
}

function templateBadgeVariant(tone?: string): 'primary' | 'success' | 'agent' | 'neutral' {
  if (tone === 'primary') return 'primary';
  if (tone === 'success') return 'success';
  if (tone === 'agent') return 'agent';
  return 'neutral';
}

export function WorkflowSidebar({
  locale,
  workflows,
  templates,
  runs,
  selectedWorkflowId,
  collapsed = false,
  onToggleCollapse,
  cloningTemplateId,
  busyCronWorkflowId,
  deletingWorkflowId,
  onSelectWorkflow,
  onCreateBlank,
  onCloneTemplate,
  onDuplicateWorkflow,
  onToggleCron,
  onDeleteWorkflow,
}: WorkflowSidebarProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) =>
    vars ? formatWorkflowText(translate(locale, k, vars), vars) : translate(locale, k);

  const [pendingDelete, setPendingDelete] = useState<WorkflowDefinition | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);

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
          onClick={onCreateBlank}
          className="h-7 w-7"
        >
          <PlusIcon className="h-3.5 w-3.5" />
        </Button>
      </aside>
    );
  }

  return (
    <aside
      className="flex h-full w-[240px] shrink-0 flex-col border-r border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)]"
      data-testid="workflow-sidebar"
    >
      {/* Top header + New Workflow CTA */}
      <div className="flex flex-col gap-2 border-b border-[var(--rh-border-subtle)] px-3 py-2.5">
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5">
            <span className="truncate text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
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
          onClick={onCreateBlank}
          className="w-full justify-center gap-1.5"
        >
          <PlusIcon className="h-3.5 w-3.5" />
          <span>{t('workflow.sidebar.newFlow')}</span>
        </Button>
      </div>

      {/* Scrollable My Workflows + Official Starters */}
      <ScrollArea className="min-h-0 flex-1">
        <div className="flex flex-col gap-4 p-2.5">
          {/* 1. My Workflows */}
          <div className="flex flex-col gap-1.5" data-testid="wf-sidebar-my-list">
            {workflows.length === 0 ? (
              <div
                className="rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-subtle)] px-2.5 py-4 text-center text-[11px] leading-relaxed text-[var(--rh-text-muted)]"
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

                return (
                  <div
                    key={wf.id}
                    data-testid={`wf-sidebar-item-${wf.id}`}
                    data-selected={isSelected ? 'true' : 'false'}
                    className={`group flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border px-2.5 py-2 transition-colors ${
                      isSelected
                        ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)]/55'
                        : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)]/70 hover:border-[var(--rh-border-strong)] hover:bg-[var(--rh-bg-subtle)]'
                    }`}
                  >
                    <button
                      type="button"
                      aria-current={isSelected ? 'true' : undefined}
                      data-testid={`wf-sidebar-select-${wf.id}`}
                      onClick={() => onSelectWorkflow(wf)}
                      className="flex w-full min-w-0 cursor-pointer flex-col gap-1 text-left"
                    >
                      <div className="flex items-start justify-between gap-1.5">
                        <span className="line-clamp-2 min-w-0 flex-1 text-[12px] font-medium leading-snug text-[var(--rh-text-primary)]">
                          {wfTitle}
                        </span>
                        {latest ? (
                          <Badge
                            variant={runStatusBadgeVariant(latest.status)}
                            className="shrink-0 px-1.5 py-0 text-[9.5px]"
                          >
                            {localizeRunStatus(locale, latest.status)}
                          </Badge>
                        ) : (
                          <span className="shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                            {t('workflow.runbook.stepCount', { count: stepCount || wf.nodes.length })}
                          </span>
                        )}
                      </div>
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

          {/* 2. Official Starter Templates */}
          <div className="flex flex-col gap-1.5" data-testid="wf-sidebar-templates">
            <div className="flex items-center gap-1 px-0.5 text-[11px] font-semibold text-[var(--rh-text-muted)]">
              <SparklesIcon className="h-3 w-3 text-[var(--rh-primary)]" />
              <span>{t('workflow.sidebar.templates')}</span>
            </div>

            {templates.map((tpl) => {
              const meta = localizeTemplateMeta(tpl, locale);
              const isCloning = cloningTemplateId === tpl.id;
              return (
                <div
                  key={tpl.id}
                  data-testid={`wf-sidebar-template-${tpl.id}`}
                  className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-2.5 py-2"
                >
                  <div className="flex items-start justify-between gap-1.5">
                    <span className="line-clamp-2 min-w-0 flex-1 text-[11.5px] font-medium leading-snug text-[var(--rh-text-primary)]">
                      {meta.title}
                    </span>
                    <Badge
                      variant={templateBadgeVariant(tpl.badgeTone)}
                      className="shrink-0 px-1.5 py-0 text-[9.5px]"
                    >
                      {meta.badge}
                    </Badge>
                  </div>
                  <p className="m-0 line-clamp-2 text-[10.5px] leading-snug text-[var(--rh-text-muted)]">
                    {meta.desc}
                  </p>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={Boolean(cloningTemplateId)}
                    data-testid={`wf-sidebar-template-clone-${tpl.id}`}
                    onClick={() => void onCloneTemplate(tpl)}
                    className="h-6 w-full justify-center gap-1 text-[11px]"
                  >
                    {isCloning ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                      <CopyIcon className="h-3 w-3" />
                    )}
                    <span>{t('workflow.sidebar.cloneStarterBtn')}</span>
                  </Button>
                </div>
              );
            })}
          </div>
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
