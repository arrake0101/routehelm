import { CopyIcon, Loader2, PlayIcon, PlusIcon, Trash2Icon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  ConfirmDialog,
  Input,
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
  localizeExecMode,
  localizeRunStatus,
  localizeTemplateMeta,
  localizeWorkflowDescription,
  localizeWorkflowName,
  runStatusBadgeVariant,
} from './workflowLocalization';

interface CronExprInputProps {
  workflowId: string;
  workflowName: string;
  value: string;
  placeholder: string;
  disabled?: boolean;
  onCommit: (nextExpr: string) => void;
}

function CronExprInput({
  workflowId,
  workflowName,
  value,
  placeholder,
  disabled,
  onCommit,
}: CronExprInputProps): React.ReactElement {
  const normalized = value || '0 * * * *';
  const [draft, setDraft] = useState(normalized);

  useEffect(() => {
    setDraft(normalized);
  }, [normalized]);

  const commit = () => {
    const next = draft.trim();
    if (!next) {
      setDraft(normalized);
      return;
    }
    if (next !== value) {
      onCommit(next);
    }
  };

  return (
    <Input
      aria-label={`${workflowName} Cron`}
      data-testid={`wf-cron-input-${workflowId}`}
      className="mono h-6 w-[112px] px-1.5 text-[10.5px]"
      placeholder={placeholder}
      disabled={disabled}
      value={draft}
      onChange={(e) => setDraft(e.target.value)}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.key === 'Enter') {
          e.preventDefault();
          commit();
        } else if (e.key === 'Escape') {
          e.preventDefault();
          setDraft(normalized);
        }
      }}
    />
  );
}

export interface WorkflowHubProps {
  locale: string;
  workflows: WorkflowDefinition[];
  templates: OfficialTemplateMeta[];
  runs: RunDetail[];
  cloningTemplateId?: string | null;
  busyCronWorkflowId?: string | null;
  deletingWorkflowId?: string | null;
  onCreateBlank?: () => void;
  onRunWorkflow?: (wf: WorkflowDefinition) => void;
  onCloneTemplate: (tpl: OfficialTemplateMeta) => void | Promise<void>;
  onEditWorkflow: (wf: WorkflowDefinition) => void;
  onViewReplay: (wf: WorkflowDefinition, run?: RunDetail) => void;
  onToggleCron: (wf: WorkflowDefinition, enabled: boolean, expr?: string) => void | Promise<void>;
  onTriggerCronNow: (wf: WorkflowDefinition) => void | Promise<void>;
  onDeleteWorkflow: (wf: WorkflowDefinition) => void | Promise<void>;
}

export function WorkflowHub({
  locale,
  workflows,
  templates,
  runs,
  cloningTemplateId,
  busyCronWorkflowId,
  deletingWorkflowId,
  onCreateBlank,
  onRunWorkflow,
  onCloneTemplate,
  onEditWorkflow,
  onViewReplay,
  onToggleCron,
  onTriggerCronNow,
  onDeleteWorkflow,
}: WorkflowHubProps): React.ReactElement {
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

  return (
    <div className="flex flex-col gap-3.5 p-3.5" data-testid="workflow-hub">
      {/* My Workflows & Cron Schedules */}
      <Card>
        <CardHeader>
          <CardTitle>
            {t('workflow.hub.myFlows')} ({workflows.length})
          </CardTitle>
          <div className="flex items-center gap-1.5">
            {onCreateBlank && (
              <Button
                size="xs"
                variant="primary"
                data-testid="wf-create-blank-btn"
                onClick={onCreateBlank}
              >
                <PlusIcon className="h-3 w-3" />
                {t('workflow.hub.createBlank')}
              </Button>
            )}
            <Badge variant="primary">{t('workflow.hub.localJsonBadge')}</Badge>
          </div>
        </CardHeader>
        <CardContent>
          {workflows.length === 0 ? (
            <div className="py-5 text-center text-[12px] text-[var(--rh-text-muted)]">
              {t('workflow.hub.emptyFlows')}
            </div>
          ) : (
            <div className="rh-grid-3">
              {workflows.map((wf) => {
                const lastRun = latestRunFor(wf.id);
                const wfDisplayName = localizeWorkflowName(wf, locale, templates);
                const wfDisplayDesc =
                  localizeWorkflowDescription(wf, locale, templates) ||
                  t('workflow.cron.zeroTokenPrefilter');
                const tplBadge = wf.templateId
                  ? `${t('workflow.hub.derivedFrom')} ${wf.templateId.replace('tpl-', '').slice(0, 2)}`
                  : t('workflow.hub.manualTrigger');
                const isCronBusy = busyCronWorkflowId === wf.id;
                const isDeleting = deletingWorkflowId === wf.id;
                return (
                  <Card
                    key={wf.id}
                    className="flex flex-col justify-between p-3"
                    data-testid={`wf-card-${wf.id}`}
                  >
                    <div className="flex flex-col gap-2">
                      <div className="flex items-start justify-between gap-2">
                        <strong className="min-w-0 truncate text-[12.5px] text-[var(--rh-text-primary)]">
                          {wfDisplayName}
                        </strong>
                        {wf.cronExpr ? (
                          <Badge variant="primary" className="mono shrink-0">
                            {stripCjkInMono(wf.cronExpr)}
                          </Badge>
                        ) : (
                          <Badge variant="neutral" className="shrink-0">
                            {tplBadge}
                          </Badge>
                        )}
                      </div>

                      <div className="line-clamp-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                        {wfDisplayDesc}
                      </div>

                      {wf.cronExpr !== undefined &&
                        (wf.cronExpr || wf.nodes.some((n) => n.type === 'trigger.cron')) && (
                        <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)] px-2 py-1">
                          <div className="flex items-center gap-1.5">
                            <Switch
                              checked={wf.cronEnabled}
                              disabled={isCronBusy || isDeleting}
                              aria-label={`${wfDisplayName} ${t('workflow.cron.enabled')}`}
                              data-testid={`wf-cron-toggle-${wf.id}`}
                              onCheckedChange={(checked) =>
                                void onToggleCron(wf, checked, wf.cronExpr || '0 * * * *')
                              }
                            />
                            <span className="text-[11px] text-[var(--rh-text-secondary)]">
                              {wf.cronEnabled ? t('workflow.cron.enabled') : t('workflow.cron.disabled')}
                            </span>
                          </div>
                          <CronExprInput
                            workflowId={wf.id}
                            workflowName={wfDisplayName}
                            value={wf.cronExpr || '0 * * * *'}
                            placeholder={t('workflow.cron.exprPlaceholder')}
                            disabled={isCronBusy || isDeleting}
                            onCommit={(nextExpr) =>
                              void onToggleCron(wf, wf.cronEnabled, nextExpr)
                            }
                          />
                        </div>
                      )}
                    </div>

                    <div className="mt-2.5 flex flex-wrap items-center justify-between gap-1.5 border-t border-[var(--rh-border-subtle)] pt-2">
                      <div className="flex items-center gap-1">
                        {lastRun ? (
                          <Badge
                            variant={runStatusBadgeVariant(lastRun.status)}
                            data-testid={`wf-run-status-${wf.id}`}
                            data-variant={runStatusBadgeVariant(lastRun.status)}
                          >
                            {localizeRunStatus(locale, lastRun.status)}
                          </Badge>
                        ) : (
                          <Badge variant="neutral">
                            {localizeExecMode(locale, wf.defaultMode)}
                          </Badge>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-1">
                        {onRunWorkflow && (
                          <Button
                            size="xs"
                            variant="outline"
                            disabled={isDeleting}
                            aria-label={`${t('workflow.action.launchRun')} ${wfDisplayName}`}
                            data-testid={`wf-run-btn-${wf.id}`}
                            onClick={() => onRunWorkflow(wf)}
                          >
                            <PlayIcon className="h-3 w-3" />
                            {t('workflow.action.launchRun')}
                          </Button>
                        )}
                        {wf.cronEnabled && (
                          <Button
                            size="xs"
                            variant="outline"
                            disabled={isCronBusy || isDeleting}
                            aria-label={`${t('workflow.cron.triggerNow')} ${wfDisplayName}`}
                            data-testid={`wf-cron-run-${wf.id}`}
                            onClick={() => void onTriggerCronNow(wf)}
                          >
                            {isCronBusy ? (
                              <Loader2 className="h-3 w-3 animate-spin" />
                            ) : (
                              <PlayIcon className="h-3 w-3" />
                            )}
                            {t('workflow.cron.triggerNow')}
                          </Button>
                        )}
                        <Button
                          size="xs"
                          variant="outline"
                          disabled={isDeleting}
                          aria-label={`${t('workflow.hub.viewReplay')} ${wfDisplayName}`}
                          data-testid={`wf-replay-btn-${wf.id}`}
                          onClick={() => onViewReplay(wf, lastRun)}
                        >
                          {lastRun ? t('workflow.hub.viewMatrix') : t('workflow.hub.viewReplay')}
                        </Button>
                        <Button
                          size="xs"
                          variant="primary"
                          disabled={isDeleting}
                          aria-label={`${t('workflow.hub.editCanvas')} ${wfDisplayName}`}
                          data-testid={`wf-edit-btn-${wf.id}`}
                          onClick={() => onEditWorkflow(wf)}
                        >
                          {t('workflow.hub.editCanvas')}
                        </Button>
                        <Button
                          size="xs"
                          variant="ghost"
                          disabled={isDeleting}
                          aria-label={`${t('workflow.action.deleteFlow')} ${wfDisplayName}`}
                          data-testid={`wf-delete-btn-${wf.id}`}
                          onClick={() => {
                            setDeleteError(null);
                            setPendingDelete(wf);
                          }}
                        >
                          {isDeleting ? (
                            <Loader2 className="h-3 w-3 animate-spin" />
                          ) : (
                            <Trash2Icon className="h-3 w-3" />
                          )}
                        </Button>
                      </div>
                    </div>
                  </Card>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Official Templates (5) */}
      <Card>
        <CardHeader>
          <CardTitle>{t('workflow.hub.templatesTitle')}</CardTitle>
          <Badge variant="neutral">{t('workflow.hub.cloneBadge')}</Badge>
        </CardHeader>
        <CardContent>
          <div className="rh-grid-2">
            {templates.map((tpl) => {
              const { title, desc, badge } = localizeTemplateMeta(tpl, locale);
              const isCloningThis = cloningTemplateId === tpl.id;
              const isCloningAny = Boolean(cloningTemplateId);
              const variant =
                tpl.badgeTone === 'success'
                  ? 'success'
                  : tpl.badgeTone === 'warning'
                    ? 'warning'
                    : tpl.badgeTone === 'primary'
                      ? 'primary'
                      : tpl.badgeTone === 'agent'
                        ? 'agent'
                        : 'neutral';
              return (
                <Card
                  key={tpl.id}
                  className="flex flex-col justify-between gap-2.5 p-3"
                  data-testid={`wf-template-${tpl.id}`}
                >
                  <div className="flex flex-col gap-1.5">
                    <div className="flex items-start justify-between gap-2">
                      <strong className="text-[12.5px] text-[var(--rh-text-primary)]">{title}</strong>
                      <Badge variant={variant} className="shrink-0">
                        {badge}
                      </Badge>
                    </div>
                    <p className="m-0 text-[11.5px] leading-relaxed text-[var(--rh-text-secondary)]">
                      {desc}
                    </p>
                  </div>
                  <div className="flex justify-end">
                    <Button
                      size="xs"
                      variant="primary"
                      disabled={isCloningAny}
                      aria-label={`${t('workflow.hub.cloneBtn')} ${title}`}
                      data-testid={`wf-clone-btn-${tpl.id}`}
                      onClick={() => void onCloneTemplate(tpl)}
                    >
                      {isCloningThis ? (
                        <Loader2 className="h-3 w-3 animate-spin" />
                      ) : (
                        <CopyIcon className="h-3 w-3" />
                      )}
                      {t('workflow.hub.cloneBtn')}
                    </Button>
                  </div>
                </Card>
              );
            })}
          </div>
        </CardContent>
      </Card>

      {/* Wave 16: 12 Atomic Multi-Target Nodes Summary */}
      <Card className="p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <strong className="text-[12.5px] text-[var(--rh-text-primary)]">
            {t('workflow.hub.blocksSummary')}
          </strong>
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge variant="neutral">{t('workflow.cat.trigger')}</Badge>
            <Badge variant="primary">{t('workflow.cat.remote')}</Badge>
            <Badge variant="warning">{t('workflow.cat.local')}</Badge>
            <Badge variant="success">{t('workflow.cat.logic')}</Badge>
            <Badge variant="agent">{t('workflow.cat.ai')}</Badge>
            <Badge variant="neutral">{t('workflow.cat.output')}</Badge>
          </div>
        </div>
      </Card>

      {/* Destructive Delete Workflow Confirmation Dialog */}
      <ConfirmDialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => {
          if (!open && !isDeletingPending) {
            setPendingDelete(null);
            setDeleteError(null);
          }
        }}
        title={t('workflow.delete.confirmTitle')}
        description={
          pendingDelete
            ? t('workflow.delete.confirmDesc', { name: pendingDeleteName })
            : undefined
        }
        detail={
          pendingDelete?.cronEnabled ? (
            <Alert variant="warning" data-testid="wf-delete-cron-warning">
              {t('workflow.delete.confirmCronWarning', {
                expr: pendingDelete.cronExpr || '0 * * * *',
              })}
            </Alert>
          ) : undefined
        }
        confirmLabel={t('workflow.delete.confirmBtn')}
        cancelLabel={t('workflow.delete.cancelBtn')}
        closeLabel={t('workflow.delete.cancelBtn')}
        confirmVariant="danger"
        busy={isDeletingPending}
        error={deleteError}
        testId="wf-delete-confirm-dialog"
        onConfirm={async () => {
          if (!pendingDelete) return;
          setDeleteError(null);
          try {
            await onDeleteWorkflow(pendingDelete);
            setPendingDelete(null);
          } catch (e) {
            setDeleteError(e instanceof Error ? e.message : String(e));
          }
        }}
      />
    </div>
  );
}
