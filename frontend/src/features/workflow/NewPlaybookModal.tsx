import {
  FilePlus2Icon,
  Loader2,
  ServerIcon,
  SparklesIcon,
  Wand2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import {
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
} from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { formatHostPort } from '@/lib/host-format';
import { translate } from '@/lib/i18n';
import type { OfficialTemplateMeta } from '@/lib/workflow-types';
import { localizeTemplateMeta } from './workflowLocalization';

export interface NewPlaybookModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  hosts: HostRecord[];
  templates: OfficialTemplateMeta[];
  defaultHostId?: string;
  cloningTemplateId?: string | null;
  onCreateBlank: (hostIds: string[]) => void | Promise<void>;
  onCloneTemplate: (tpl: OfficialTemplateMeta, hostIds: string[]) => void | Promise<void>;
  onAskAiGenerate?: (prompt: string, hostIds: string[]) => void;
  /** Wave 25 Modal F: opens Agent Drawer and pre-seeds `/flow` so the user can distill chat into a playbook. */
  onGoToAgentFlow?: () => void;
}

const NO_HOST_VALUE = '__none__';

function templateBadgeVariant(tone?: string): 'primary' | 'success' | 'agent' | 'neutral' {
  if (tone === 'primary') return 'primary';
  if (tone === 'success') return 'success';
  if (tone === 'agent') return 'agent';
  return 'neutral';
}

/**
 * Wave 24 lightweight "+ New Playbook" starter dialog.
 * Binds a real default target host up-front and offers: Blank Playbook / AI 1-liner / 4 compact single-line starter templates.
 */
export function NewPlaybookModal({
  open,
  onOpenChange,
  locale,
  hosts,
  templates,
  defaultHostId,
  cloningTemplateId,
  onCreateBlank,
  onCloneTemplate,
  onAskAiGenerate,
  onGoToAgentFlow,
}: NewPlaybookModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const resolvedDefault = defaultHostId || hosts[0]?.id || NO_HOST_VALUE;

  const [selectedHostId, setSelectedHostId] = useState<string>(resolvedDefault);
  const [aiPrompt, setAiPrompt] = useState('');
  const [creatingBlank, setCreatingBlank] = useState(false);

  useEffect(() => {
    if (open) {
      setSelectedHostId(defaultHostId || hosts[0]?.id || NO_HOST_VALUE);
      setAiPrompt('');
      setCreatingBlank(false);
    }
  }, [open, defaultHostId, hosts]);

  const selectedHostIds =
    selectedHostId && selectedHostId !== NO_HOST_VALUE ? [selectedHostId] : [];
  const selectedHost = hosts.find((h) => h.id === selectedHostId) ?? null;

  const selectedHostLabel = selectedHost
    ? `${selectedHost.name} · ${formatHostPort(selectedHost.host, selectedHost.port)}`
    : t('workflow.newModal.noHostOption');

  const busy = creatingBlank || Boolean(cloningTemplateId);

  const handleBlank = async () => {
    if (busy) return;
    setCreatingBlank(true);
    try {
      await onCreateBlank(selectedHostIds);
      onOpenChange(false);
    } finally {
      setCreatingBlank(false);
    }
  };

  const handleAiSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const prompt = aiPrompt.trim();
    if (!prompt || !onAskAiGenerate || busy) return;
    onAskAiGenerate(prompt, selectedHostIds);
    onOpenChange(false);
  };

  const handleCloneStarter = async (tpl: OfficialTemplateMeta) => {
    if (busy) return;
    await onCloneTemplate(tpl, selectedHostIds);
    onOpenChange(false);
  };

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogPopup
        className="w-[min(560px,94vw)]"
        data-testid="new-playbook-modal"
        aria-label={t('workflow.newModal.title')}
        closeLabel={t('core.confirm.cancel')}
      >
        <DialogHeader>
          <DialogTitle>{t('workflow.newModal.title')}</DialogTitle>
          <DialogDescription>{t('workflow.newModal.desc')}</DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-3.5 px-4 pb-4 pt-2">
          {/* 1. First-class Default Target Host selector */}
          <div className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-2.5">
            <label className="flex items-center gap-1.5 text-[11.5px] font-medium text-[var(--rh-text-primary)]">
              <ServerIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span>{t('workflow.newModal.bindHostLabel')}</span>
            </label>
            <Select
              value={selectedHostId}
              onValueChange={(val) => val && setSelectedHostId(val)}
            >
              <SelectTrigger
                aria-label={t('workflow.newModal.bindHostLabel')}
                data-testid="new-playbook-host-select"
                className="h-8 text-[12px]"
              >
                <SelectValue>{selectedHostLabel}</SelectValue>
              </SelectTrigger>
              <SelectPopup>
                {hosts.map((h) => (
                  <SelectItem key={h.id} value={h.id}>
                    {h.name} · {formatHostPort(h.host, h.port)}
                  </SelectItem>
                ))}
                <SelectItem value={NO_HOST_VALUE}>
                  {t('workflow.newModal.noHostOption')}
                </SelectItem>
              </SelectPopup>
            </Select>
          </div>

          {/* 2. Start Blank Playbook */}
          <button
            type="button"
            disabled={busy}
            data-testid="new-playbook-blank-btn"
            onClick={() => void handleBlank()}
            className="flex w-full cursor-pointer items-center justify-between gap-3 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-elevated)] px-3 py-2.5 text-left transition-colors hover:border-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]/35 disabled:cursor-not-allowed disabled:opacity-60"
          >
            <div className="flex min-w-0 items-center gap-2.5">
              <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[var(--rh-radius-sm)] bg-[var(--rh-primary-soft)] text-[var(--rh-primary)]">
                {creatingBlank ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <FilePlus2Icon className="h-4 w-4" />
                )}
              </div>
              <div className="flex min-w-0 flex-col">
                <span className="text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                  {t('workflow.newModal.blankTitle')}
                </span>
                <span className="truncate text-[11px] text-[var(--rh-text-muted)]">
                  {t('workflow.newModal.blankDesc')}
                </span>
              </div>
            </div>
          </button>

          {/* 3. AI 1-Sentence Playbook Generator */}
          {onAskAiGenerate && (
            <form
              onSubmit={handleAiSubmit}
              className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 p-2.5"
            >
              <div className="flex items-center gap-1.5 text-[11.5px] font-medium text-[var(--rh-text-primary)]">
                <Wand2Icon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                <span>{t('workflow.newModal.aiTitle')}</span>
              </div>
              <div className="flex items-center gap-2">
                <Input
                  aria-label={t('workflow.newModal.aiTitle')}
                  data-testid="new-playbook-ai-input"
                  placeholder={t('workflow.newModal.aiPlaceholder')}
                  value={aiPrompt}
                  onChange={(e) => setAiPrompt(e.target.value)}
                  disabled={busy}
                  className="h-8 flex-1 text-[12px]"
                />
                <Button
                  type="submit"
                  size="sm"
                  variant="primary"
                  disabled={busy || !aiPrompt.trim()}
                  data-testid="new-playbook-ai-btn"
                  className="shrink-0"
                >
                  <SparklesIcon className="h-3.5 w-3.5" />
                  <span>{t('workflow.newModal.aiBtn')}</span>
                </Button>
              </div>
            </form>
          )}

          {/* 4. Compact Single-Line Starter Templates */}
          {templates.length > 0 && (
            <div className="flex flex-col gap-1.5">
              <span className="text-[11px] font-semibold text-[var(--rh-text-muted)]">
                {t('workflow.newModal.startersTitle')}
              </span>
              <div className="flex flex-col divide-y divide-[var(--rh-border-subtle)] rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)]">
                {templates.map((tpl) => {
                  const meta = localizeTemplateMeta(tpl, locale);
                  const isCloning = cloningTemplateId === tpl.id;
                  return (
                    <div
                      key={tpl.id}
                      className="flex items-center justify-between gap-2 px-3 py-2"
                    >
                      <div className="flex min-w-0 flex-1 items-center gap-2">
                        <Badge
                          variant={templateBadgeVariant(tpl.badgeTone)}
                          className="shrink-0 px-1.5 py-0 text-[10px]"
                        >
                          {meta.badge}
                        </Badge>
                        <span className="min-w-0 truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                          {meta.title}
                        </span>
                      </div>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        disabled={busy}
                        data-testid={`new-playbook-starter-${tpl.id}`}
                        onClick={() => void handleCloneStarter(tpl)}
                        className="h-6 shrink-0 text-[11px]"
                      >
                        {isCloning && <Loader2 className="h-3 w-3 animate-spin" />}
                        <span>{t('workflow.newModal.useStarterBtn')}</span>
                      </Button>
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          {/* 5. Wave 25 Modal F: Compact bottom /flow chat-to-playbook callout */}
          <div
            className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-3 py-2 text-[11.5px] text-[var(--rh-text-secondary)]"
            data-testid="new-playbook-flow-callout"
          >
            <div className="flex min-w-0 flex-wrap items-center gap-1 leading-relaxed">
              <span>{t('workflow.newModal.flowTipPrefix')}</span>
              <code className="mono rounded border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)] px-1.5 py-0.5 text-[11px] font-medium text-[var(--rh-primary)]">
                /flow
              </code>
              <span>{t('workflow.newModal.flowTipSuffix')}</span>
            </div>
            {onGoToAgentFlow && (
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={busy}
                data-testid="new-playbook-goto-agent-btn"
                onClick={() => {
                  onOpenChange(false);
                  onGoToAgentFlow();
                }}
                className="h-6 shrink-0 text-[11px]"
              >
                <span>{t('workflow.newModal.goToAgentBtn')}</span>
              </Button>
            )}
          </div>
        </div>
      </DialogPopup>
    </Dialog>
  );
}
