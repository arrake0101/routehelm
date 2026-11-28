import { CopyIcon, PlayIcon, Trash2Icon } from 'lucide-react';
import type * as React from 'react';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Input,
  Switch,
} from '@/components/ui';
import { translate } from '@/lib/i18n';
import type {
  OfficialTemplateMeta,
  RunDetail,
  WorkflowDefinition,
} from '@/lib/workflow-types';

export interface WorkflowHubProps {
  locale: string;
  workflows: WorkflowDefinition[];
  templates: OfficialTemplateMeta[];
  runs: RunDetail[];
  onCloneTemplate: (tpl: OfficialTemplateMeta) => void;
  onEditWorkflow: (wf: WorkflowDefinition) => void;
  onViewReplay: (wf: WorkflowDefinition, run?: RunDetail) => void;
  onToggleCron: (wf: WorkflowDefinition, enabled: boolean, expr?: string) => void;
  onTriggerCronNow: (wf: WorkflowDefinition) => void;
  onDeleteWorkflow: (wf: WorkflowDefinition) => void;
}

export function WorkflowHub({
  locale,
  workflows,
  templates,
  runs,
  onCloneTemplate,
  onEditWorkflow,
  onViewReplay,
  onToggleCron,
  onTriggerCronNow,
  onDeleteWorkflow,
}: WorkflowHubProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = locale.toLowerCase().startsWith('zh');

  const latestRunFor = (wfId: string): RunDetail | undefined =>
    runs.find((r) => r.workflowId === wfId);

  return (
    <div className="flex flex-col gap-3.5 p-3.5" data-testid="workflow-hub">
      {/* My Workflows & Cron Schedules */}
      <Card>
        <CardHeader>
          <CardTitle>
            {t('workflow.hub.myFlows')} ({workflows.length})
          </CardTitle>
          <Badge variant="primary">{t('workflow.hub.localJsonBadge')}</Badge>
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
                const tplBadge = wf.templateId
                  ? `${t('workflow.hub.derivedFrom')} ${wf.templateId.replace('tpl-', '').slice(0, 2)}`
                  : t('workflow.hub.manualTrigger');
                return (
                  <Card
                    key={wf.id}
                    className="flex flex-col justify-between p-3"
                    data-testid={`wf-card-${wf.id}`}
                  >
                    <div className="flex flex-col gap-2">
                      <div className="flex items-start justify-between gap-2">
                        <strong className="min-w-0 truncate text-[12.5px] text-[var(--rh-text-primary)]">
                          {wf.name}
                        </strong>
                        {wf.cronExpr ? (
                          <Badge variant="primary" className="mono shrink-0">
                            {wf.cronExpr}
                          </Badge>
                        ) : (
                          <Badge variant="neutral" className="shrink-0">
                            {tplBadge}
                          </Badge>
                        )}
                      </div>

                      <div className="line-clamp-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                        {wf.description || t('workflow.cron.zeroTokenPrefilter')}
                      </div>

                      {wf.cronExpr !== undefined && (wf.cronExpr || wf.templateId === 'tpl-05-cron-log-agent') && (
                        <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)] px-2 py-1">
                          <div className="flex items-center gap-1.5">
                            <Switch
                              checked={wf.cronEnabled}
                              aria-label={`${wf.name} ${t('workflow.cron.enabled')}`}
                              data-testid={`wf-cron-toggle-${wf.id}`}
                              onCheckedChange={(checked) => onToggleCron(wf, checked, wf.cronExpr || '0 * * * *')}
                            />
                            <span className="text-[11px] text-[var(--rh-text-secondary)]">
                              {wf.cronEnabled ? t('workflow.cron.enabled') : t('workflow.cron.disabled')}
                            </span>
                          </div>
                          <Input
                            aria-label={`${wf.name} Cron`}
                            data-testid={`wf-cron-input-${wf.id}`}
                            className="mono h-6 w-[108px] px-1.5 text-[10.5px]"
                            defaultValue={wf.cronExpr || '0 * * * *'}
                            onBlur={(e) => {
                              const next = e.target.value.trim();
                              if (next && next !== wf.cronExpr) {
                                onToggleCron(wf, wf.cronEnabled, next);
                              }
                            }}
                          />
                        </div>
                      )}
                    </div>

                    <div className="mt-2.5 flex flex-wrap items-center justify-between gap-1.5 border-t border-[var(--rh-border-subtle)] pt-2">
                      <div className="flex items-center gap-1">
                        {lastRun ? (
                          <Badge variant={lastRun.status === 'passed' ? 'success' : 'warning'} className="mono">
                            {lastRun.status.toUpperCase()}
                          </Badge>
                        ) : (
                          <Badge variant="neutral">
                            {wf.defaultMode === 'canary' ? 'Canary' : wf.defaultMode}
                          </Badge>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-1">
                        {wf.cronEnabled && (
                          <Button
                            size="xs"
                            variant="outline"
                            aria-label={`${t('workflow.cron.triggerNow')} ${wf.name}`}
                            data-testid={`wf-cron-run-${wf.id}`}
                            onClick={() => onTriggerCronNow(wf)}
                          >
                            <PlayIcon className="h-3 w-3" />
                            {t('workflow.cron.triggerNow')}
                          </Button>
                        )}
                        <Button
                          size="xs"
                          variant="outline"
                          aria-label={`${t('workflow.hub.viewReplay')} ${wf.name}`}
                          data-testid={`wf-replay-btn-${wf.id}`}
                          onClick={() => onViewReplay(wf, lastRun)}
                        >
                          {lastRun ? t('workflow.hub.viewMatrix') : t('workflow.hub.viewReplay')}
                        </Button>
                        <Button
                          size="xs"
                          variant="primary"
                          aria-label={`${t('workflow.hub.editCanvas')} ${wf.name}`}
                          data-testid={`wf-edit-btn-${wf.id}`}
                          onClick={() => onEditWorkflow(wf)}
                        >
                          {t('workflow.hub.editCanvas')}
                        </Button>
                        <Button
                          size="xs"
                          variant="ghost"
                          aria-label={`${t('workflow.action.deleteFlow')} ${wf.name}`}
                          data-testid={`wf-delete-btn-${wf.id}`}
                          onClick={() => onDeleteWorkflow(wf)}
                        >
                          <Trash2Icon className="h-3 w-3" />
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
              const title = isZh ? tpl.nameZh : tpl.nameEn;
              const desc = isZh ? tpl.descZh : tpl.descEn;
              const badge = isZh ? tpl.badgeZh : tpl.badgeEn;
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
                      aria-label={`${t('workflow.hub.cloneBtn')} ${title}`}
                      data-testid={`wf-clone-btn-${tpl.id}`}
                      onClick={() => onCloneTemplate(tpl)}
                    >
                      <CopyIcon className="h-3 w-3" />
                      {t('workflow.hub.cloneBtn')}
                    </Button>
                  </div>
                </Card>
              );
            })}
          </div>
        </CardContent>
      </Card>

      {/* 6 Categories, 22 Core + 5 Sub-Variants Summary */}
      <Card className="p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <strong className="text-[12.5px] text-[var(--rh-text-primary)]">
            {t('workflow.hub.blocksSummary')}
          </strong>
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge variant="neutral">{t('workflow.cat.trigger')}</Badge>
            <Badge variant="neutral">{t('workflow.cat.scope')}</Badge>
            <Badge variant="primary">{t('workflow.cat.inspect')}</Badge>
            <Badge variant="warning">{t('workflow.cat.gate')}</Badge>
            <Badge variant="success">{t('workflow.cat.action')}</Badge>
            <Badge variant="agent">{t('workflow.cat.agent')}</Badge>
          </div>
        </div>
      </Card>
    </div>
  );
}
