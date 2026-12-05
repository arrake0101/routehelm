import { BotIcon, ClockIcon, Loader2, PlusIcon, Trash2Icon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  ConfirmDialog,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Textarea,
  cn,
} from '@/components/ui';
import { FlowApi, type FlowFullDTO, type FlowSchedule, type FlowTemplateMeta } from '@/lib/bridge';
import { translate, translateWithFallback } from '@/lib/i18n';
import { isZhLocale, toStrictAsciiMono } from '@/lib/runbook-utils';
import {
  RECOMMENDED_TEMPLATE_ID,
  localizeTemplateMeta,
  sortTemplatesWithRecommendedFirst,
} from './flowUtils';

function isImeComposing(e: React.KeyboardEvent): boolean {
  return e.nativeEvent.isComposing || e.keyCode === 229;
}

export interface NewFlowModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  templates: FlowTemplateMeta[];
  onCreated: (flow: FlowFullDTO) => void;
  onAskAiCreate: (prompt: string) => void;
}

export function NewFlowModal({
  open,
  onOpenChange,
  locale,
  templates,
  onCreated,
  onAskAiCreate,
}: NewFlowModalProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const isZh = isZhLocale(locale);
  const [tab, setTab] = useState<'templates' | 'ai' | 'blank'>('templates');
  const [busy, setBusy] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');

  const [blankName, setBlankName] = useState('');
  const [blankSlug, setBlankSlug] = useState('');
  const [blankDesc, setBlankDesc] = useState('');
  const [aiPrompt, setAiPrompt] = useState('');

  useEffect(() => {
    if (!open) return;
    setErrorMsg('');
  }, [open]);

  const handleMaterializeTemplate = async (tpl: FlowTemplateMeta) => {
    if (busy) return;
    setBusy(true);
    setErrorMsg('');
    try {
      const loc = localizeTemplateMeta(tpl, locale);
      const uniqueSlug = `${tpl.defaultSlug}-${Date.now().toString(36).slice(-4)}`;
      const created = await FlowApi.createFlow({
        templateId: tpl.id,
        slug: uniqueSlug,
        name: loc.name,
        description: loc.description,
      });
      onCreated(created);
      onOpenChange(false);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const handleCreateBlank = async () => {
    if (busy) return;
    const name =
      blankName.trim() ||
      translateWithFallback(
        locale,
        'flow.runbook.defaultCustomName',
        '自定义运维流程',
        'Custom Ops Flow',
      );
    setBusy(true);
    setErrorMsg('');
    try {
      const created = await FlowApi.createFlow({
        templateId: 'blank',
        slug: blankSlug.trim() || undefined,
        name,
        description: blankDesc.trim() || undefined,
      });
      setBlankName('');
      setBlankSlug('');
      setBlankDesc('');
      onCreated(created);
      onOpenChange(false);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const handleSubmitAiCreate = () => {
    const p = aiPrompt.trim();
    if (!p) return;
    setAiPrompt('');
    onOpenChange(false);
    onAskAiCreate(p);
  };

  const handleBlankInputKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter' && !isImeComposing(e)) {
      e.preventDefault();
      void handleCreateBlank();
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup
        className="max-w-[540px]"
        closeLabel={t('core.agent.drawer.close')}
        data-testid="flow-new-modal"
      >
        <DialogHeader>
          <DialogTitle>
            {translateWithFallback(locale, 'flow.runbook.newFlowTitle', '新建流程', 'New Flow')}
          </DialogTitle>
          <DialogDescription>
            {isZh
              ? '从内置推荐模板创建，让 AI 按需生成，或新建空白运行手册。'
              : 'Start from a recommended template, describe what you need to AI, or create a blank runbook.'}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-3.5 px-4 pt-1 pb-3 text-[12px]">
          <div className="flex flex-wrap gap-1 border-b border-[var(--rh-border-subtle)] pb-2">
            {(
              [
                ['templates', t('flow.modal.tabTemplates')],
                ['ai', t('flow.modal.tabAiCreate')],
                ['blank', t('flow.modal.tabBlank')],
              ] as const
            ).map(([id, label]) => (
              <button
                key={id}
                type="button"
                data-testid={`flow-new-tab-${id}`}
                onClick={() => {
                  setTab(id);
                  setErrorMsg('');
                }}
                className={cn(
                  'cursor-pointer rounded-md border px-2.5 py-1 text-[12px] font-medium transition-colors',
                  tab === id
                    ? 'border-[var(--rh-border-default)] bg-[var(--rh-bg-muted)] text-[var(--rh-text-primary)]'
                    : 'border-transparent text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]',
                )}
              >
                {label}
              </button>
            ))}
          </div>

          {errorMsg && (
            <Alert variant="danger" className="py-1.5 text-[12px]">
              {errorMsg}
            </Alert>
          )}

          {tab === 'templates' && (
            <div className="space-y-2">
              {sortTemplatesWithRecommendedFirst(templates).map((tpl) => {
                const loc = localizeTemplateMeta(tpl, locale);
                const isRecommended =
                  tpl.id === RECOMMENDED_TEMPLATE_ID || tpl.defaultSlug === RECOMMENDED_TEMPLATE_ID;
                return (
                  <div
                    key={tpl.id}
                    data-testid={`flow-template-card-${tpl.id}`}
                    className={cn(
                      'flex items-start justify-between gap-3 rounded-xl border p-3.5 transition-colors',
                      isRecommended
                        ? 'border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] shadow-[var(--rh-shadow-card)]'
                        : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50',
                    )}
                  >
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-1.5 text-[13px]">
                        <span className="font-medium text-[var(--rh-text-primary)]">{loc.name}</span>
                        {isRecommended && (
                          <span
                            data-testid={`flow-template-recommended-${tpl.id}`}
                            className="rounded-md border border-[var(--rh-success-border)] bg-[var(--rh-success-soft)] px-1.5 py-0.5 text-[12px] font-normal text-[var(--rh-success)]"
                          >
                            {translateWithFallback(
                              locale,
                              'flow.runbook.recommended',
                              '推荐',
                              'Recommended',
                            )}
                          </span>
                        )}
                        <Badge variant={tpl.readOnly ? 'success' : 'neutral'} className="text-[12px]">
                          {t('flow.sidebar.stepsCount', { count: tpl.stepCount })}
                        </Badge>
                      </div>
                      <p className="m-0 text-[12px] leading-relaxed text-[var(--rh-text-muted)]">
                        {loc.description}
                      </p>
                    </div>
                    <Button
                      type="button"
                      size="xs"
                      variant={isRecommended ? 'primary' : 'outline'}
                      disabled={busy}
                      data-testid={`flow-template-create-${tpl.id}`}
                      onClick={() => void handleMaterializeTemplate(tpl)}
                      className="shrink-0"
                    >
                      {busy ? <Loader2 className="h-3 w-3 animate-spin" /> : null}
                      <span>{t('flow.modal.createBtn')}</span>
                    </Button>
                  </div>
                );
              })}
            </div>
          )}

          {tab === 'ai' && (
            <div className="space-y-2.5">
              <Textarea
                rows={4}
                value={aiPrompt}
                onChange={(e) => setAiPrompt(e.target.value)}
                onKeyDown={(e) => {
                  if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && !isImeComposing(e)) {
                    e.preventDefault();
                    handleSubmitAiCreate();
                  }
                }}
                placeholder={
                  isZh
                    ? '描述你想要的自动化流程，AI 将直接为你生成可执行的步骤脚本…'
                    : 'Describe the flow you need; AI Assistant will generate runnable steps directly…'
                }
                data-testid="flow-ai-create-input"
              />
              <div className="flex justify-end">
                <Button
                  type="button"
                  size="xs"
                  variant="primary"
                  disabled={!aiPrompt.trim()}
                  data-testid="flow-ai-create-submit-btn"
                  onClick={handleSubmitAiCreate}
                >
                  <BotIcon className="h-3.5 w-3.5" />
                  <span>{t('flow.modal.tabAiCreate')}</span>
                </Button>
              </div>
            </div>
          )}

          {tab === 'blank' && (
            <div className="space-y-2.5">
              <div className="space-y-1">
                <label className="text-[12px] text-[var(--rh-text-secondary)]">
                  {t('flow.modal.nameLabel')}
                </label>
                <Input
                  value={blankName}
                  onChange={(e) => setBlankName(e.target.value)}
                  onKeyDown={handleBlankInputKeyDown}
                  placeholder={translateWithFallback(
                    locale,
                    'flow.runbook.blankNamePlaceholder',
                    '例：每周内核与磁盘体检',
                    'e.g. Weekly Disk & Kernel Check',
                  )}
                  data-testid="flow-blank-name-input"
                />
              </div>
              <div className="space-y-1">
                <label className="text-[12px] text-[var(--rh-text-secondary)]">
                  {t('flow.modal.slugLabel')}
                </label>
                <Input
                  value={blankSlug}
                  onChange={(e) => setBlankSlug(e.target.value)}
                  onKeyDown={handleBlankInputKeyDown}
                  placeholder="weekly-disk-check"
                  data-testid="flow-blank-slug-input"
                  className="mono"
                />
              </div>
              <div className="space-y-1">
                <label className="text-[12px] text-[var(--rh-text-secondary)]">
                  {t('flow.modal.descLabel')}
                </label>
                <Input
                  value={blankDesc}
                  onChange={(e) => setBlankDesc(e.target.value)}
                  onKeyDown={handleBlankInputKeyDown}
                  data-testid="flow-blank-desc-input"
                />
              </div>
              <div className="flex justify-end pt-1">
                <Button
                  type="button"
                  size="xs"
                  variant="primary"
                  disabled={busy}
                  data-testid="flow-blank-submit-btn"
                  onClick={() => void handleCreateBlank()}
                >
                  {busy ? <Loader2 className="h-3 w-3 animate-spin" /> : <PlusIcon className="h-3 w-3" />}
                  <span>{t('flow.modal.createBtn')}</span>
                </Button>
              </div>
            </div>
          )}
        </div>
      </DialogPopup>
    </Dialog>
  );
}

export interface ScheduleModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  slug: string;
  flowName: string;
  schedules: FlowSchedule[];
  onUpdated: () => Promise<void>;
}

const CRON_PRESETS = [
  { expr: '0 * * * *', zh: '每小时整点', en: 'Hourly (0 * * * *)' },
  { expr: '0 3 * * *', zh: '每天 03:00', en: 'Daily 03:00 (0 3 * * *)' },
  { expr: '0 4 * * 1', zh: '每周一 04:00', en: 'Weekly Mon 04:00 (0 4 * * 1)' },
] as const;

export function ScheduleModal({
  open,
  onOpenChange,
  locale,
  slug,
  flowName,
  schedules,
  onUpdated,
}: ScheduleModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);
  const existing = schedules[0] ?? null;
  const [cronExpr, setCronExpr] = useState(existing?.cronExpr ?? '0 3 * * *');
  const [busy, setBusy] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');

  useEffect(() => {
    if (open) {
      setCronExpr(schedules[0]?.cronExpr ?? '0 3 * * *');
      setErrorMsg('');
    }
  }, [open, schedules]);

  const handleSave = async () => {
    const expr = cronExpr.trim();
    if (!expr || busy) return;
    setBusy(true);
    setErrorMsg('');
    try {
      await FlowApi.updateSchedule({
        id: existing?.id ?? '',
        slug,
        name: flowName || slug,
        cronExpr: expr,
        enabled: true,
      });
      await onUpdated();
      onOpenChange(false);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const handleDelete = async (id: string) => {
    if (busy) return;
    setBusy(true);
    setErrorMsg('');
    try {
      await FlowApi.deleteSchedule(id);
      await onUpdated();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup
        className="max-w-[420px]"
        closeLabel={t('core.agent.drawer.close')}
        data-testid="flow-schedule-modal"
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-1.5">
            <ClockIcon className="h-4 w-4 text-[var(--rh-text-secondary)]" />
            <span>{t('flow.modal.scheduleTitle')}</span>
          </DialogTitle>
          <DialogDescription>
            {isZh
              ? '定时配置仅存本机数据库，按计划自动执行该流程。'
              : 'Stored privately in local SQLite to run this flow automatically on schedule.'}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-3 px-4 py-2 text-[12px]">
          {errorMsg && (
            <Alert variant="danger" className="py-1.5 text-[12px]">
              {errorMsg}
            </Alert>
          )}

          {schedules.length > 0 && (
            <div className="space-y-1.5">
              {schedules.map((sc) => (
                <div
                  key={sc.id}
                  className="flex items-center justify-between gap-2 rounded-lg border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 px-3 py-1.5"
                >
                  <span className="mono tnum text-[12px] font-medium text-[var(--rh-text-primary)]">
                    {toStrictAsciiMono(sc.cronExpr)}
                  </span>
                  <Button
                    type="button"
                    size="icon"
                    variant="ghost"
                    disabled={busy}
                    aria-label={translateWithFallback(
                      locale,
                      'flow.runbook.deleteScheduleAria',
                      '删除定时计划',
                      'Delete schedule',
                    )}
                    data-testid={`flow-schedule-del-${sc.id}`}
                    onClick={() => void handleDelete(sc.id)}
                    className="h-6 w-6 text-[var(--rh-danger)]"
                  >
                    <Trash2Icon className="h-3.5 w-3.5" />
                  </Button>
                </div>
              ))}
            </div>
          )}

          <div className="flex flex-wrap gap-1.5">
            {CRON_PRESETS.map((p) => (
              <Button
                key={p.expr}
                type="button"
                size="xs"
                variant={cronExpr.trim() === p.expr ? 'primary' : 'outline'}
                onClick={() => setCronExpr(p.expr)}
              >
                {isZh ? p.zh : p.en}
              </Button>
            ))}
          </div>

          <div className="space-y-1">
            <label className="text-[12px] text-[var(--rh-text-secondary)]">
              {t('flow.modal.scheduleCronLabel')}
            </label>
            <Input
              value={cronExpr}
              onChange={(e) => setCronExpr(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !isImeComposing(e)) {
                  e.preventDefault();
                  void handleSave();
                }
              }}
              placeholder="0 3 * * *"
              data-testid="flow-schedule-cron-input"
              className="mono"
            />
          </div>
        </div>

        <DialogFooter>
          <Button type="button" size="xs" variant="outline" onClick={() => onOpenChange(false)}>
            {t('host.add.cancel')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="primary"
            disabled={busy || !cronExpr.trim()}
            data-testid="flow-schedule-save-btn"
            onClick={() => void handleSave()}
          >
            {busy ? <Loader2 className="h-3 w-3 animate-spin" /> : null}
            <span>{t('flow.modal.scheduleAddBtn')}</span>
          </Button>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}

export interface DeleteFlowConfirmDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  flowName: string;
  busy?: boolean;
  onConfirm: () => Promise<void>;
}

export function DeleteFlowConfirmDialog({
  open,
  onOpenChange,
  locale,
  flowName,
  busy = false,
  onConfirm,
}: DeleteFlowConfirmDialogProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('flow.modal.deleteTitle')}
      description={t('flow.modal.deleteDesc')}
      detail={
        <div className="rounded-md border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[12px] font-medium text-[var(--rh-text-primary)]">
          {flowName}
        </div>
      }
      confirmLabel={t('flow.topbar.deleteFlow')}
      cancelLabel={t('host.add.cancel')}
      confirmVariant="danger"
      busy={busy}
      onConfirm={onConfirm}
      testId="flow-delete-confirm-dialog"
    />
  );
}
