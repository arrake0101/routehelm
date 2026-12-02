import {
  BotIcon,
  ClockIcon,
  ExternalLinkIcon,
  FileCode2Icon,
  FolderOpenIcon,
  Loader2,
  PlusIcon,
  ShieldCheckIcon,
  Trash2Icon,
  UploadIcon,
} from 'lucide-react';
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
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Textarea,
  cn,
} from '@/components/ui';
import {
  FlowApi,
  type FlowFileEntry,
  type FlowFullDTO,
  type FlowSchedule,
  type FlowStep,
  type FlowStepKind,
  type FlowTemplateMeta,
  type ImportPreview,
  type TrustDiffReport,
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import { formatEffectLabel, isZhLocale, localizeTemplateMeta } from './flowUtils';

// --- 1. New / Import Flow Modal ---

export interface NewOrImportFlowModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  templates: FlowTemplateMeta[];
  onCreated: (flow: FlowFullDTO) => void;
  onAskAiCreate: (prompt: string) => void;
}

export function NewOrImportFlowModal({
  open,
  onOpenChange,
  locale,
  templates,
  onCreated,
  onAskAiCreate,
}: NewOrImportFlowModalProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const isZh = isZhLocale(locale);
  const [tab, setTab] = useState<'templates' | 'blank' | 'import' | 'ai'>('templates');
  const [busy, setBusy] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');

  // Blank flow fields
  const [blankName, setBlankName] = useState('');
  const [blankSlug, setBlankSlug] = useState('');
  const [blankDesc, setBlankDesc] = useState('');

  // Import .rhflow.zip fields
  const [zipBase64, setZipBase64] = useState('');
  const [zipFileName, setZipFileName] = useState('');
  const [importPreview, setImportPreview] = useState<ImportPreview | null>(null);
  const [importSlug, setImportSlug] = useState('');

  // AI create prompt
  const [aiPrompt, setAiPrompt] = useState('');

  useEffect(() => {
    if (!open) return;
    setErrorMsg('');
    setImportPreview(null);
    setZipBase64('');
    setZipFileName('');
    setImportSlug('');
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
    const name = blankName.trim() || (isZh ? '自定义运维流程' : 'Custom Ops Flow');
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

  const handleZipFilePicked = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    setErrorMsg('');
    setZipFileName(file.name);
    setBusy(true);
    try {
      const buf = await file.arrayBuffer();
      const bytes = new Uint8Array(buf);
      let bin = '';
      for (let i = 0; i < bytes.length; i += 1) {
        bin += String.fromCharCode(bytes[i]);
      }
      const b64 = btoa(bin);
      setZipBase64(b64);
      const res = await FlowApi.importFlowZip({ zipBase64: b64, inspectOnly: true });
      setImportPreview(res.preview);
      setImportSlug(res.preview.suggestedSlug || '');
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
      setImportPreview(null);
    } finally {
      setBusy(false);
    }
  };

  const handleConfirmImport = async () => {
    if (!zipBase64 || busy) return;
    setBusy(true);
    setErrorMsg('');
    try {
      const res = await FlowApi.importFlowZip({
        zipBase64,
        targetSlug: importSlug.trim() || undefined,
      });
      if (res.flow) {
        onCreated(res.flow);
      }
      onOpenChange(false);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup
        className="max-w-[540px]"
        closeLabel={t('core.agent.drawer.close')}
        data-testid="flow-new-import-modal"
      >
        <DialogHeader>
          <DialogTitle>{t('flow.modal.newTitle')}</DialogTitle>
          <DialogDescription>
            {isZh
              ? '所有创建的流程均为普通可编辑磁盘目录，无只读特例。'
              : 'Every flow is created as an ordinary editable folder on disk.'}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-3.5 px-4 pb-3 pt-1 text-[12px]">
          <div className="flex flex-wrap gap-1 border-b border-[var(--rh-border-subtle)] pb-2">
            {(
              [
                ['templates', t('flow.modal.tabTemplates')],
                ['blank', t('flow.modal.tabBlank')],
                ['import', t('flow.modal.tabImportZip')],
                ['ai', t('flow.modal.tabAiCreate')],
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
                  'cursor-pointer rounded-[var(--rh-radius-sm)] border px-2.5 py-1 text-[11.5px] font-medium transition-colors',
                  tab === id
                    ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                    : 'border-transparent text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]',
                )}
              >
                {label}
              </button>
            ))}
          </div>

          {errorMsg && (
            <Alert variant="danger" className="py-1.5 text-[11.5px]">
              {errorMsg}
            </Alert>
          )}

          {tab === 'templates' && (
            <div className="space-y-2">
              {templates.map((tpl) => {
                const loc = localizeTemplateMeta(tpl, locale);
                return (
                  <div
                    key={tpl.id}
                    data-testid={`flow-template-card-${tpl.id}`}
                    className="flex items-start justify-between gap-3 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-3"
                  >
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="font-medium text-[var(--rh-text-primary)]">
                          {loc.name}
                        </span>
                        <Badge variant={tpl.readOnly ? 'success' : 'neutral'} className="text-[10px]">
                          {t('flow.sidebar.stepsCount', { count: tpl.stepCount })}
                        </Badge>
                      </div>
                      <p className="m-0 text-[11.5px] leading-relaxed text-[var(--rh-text-muted)]">
                        {loc.description}
                      </p>
                    </div>
                    <Button
                      type="button"
                      size="xs"
                      variant="primary"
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

          {tab === 'blank' && (
            <div className="space-y-2.5">
              <div className="space-y-1">
                <label className="text-[11.5px] text-[var(--rh-text-secondary)]">
                  {t('flow.modal.nameLabel')}
                </label>
                <Input
                  value={blankName}
                  onChange={(e) => setBlankName(e.target.value)}
                  placeholder={isZh ? '例：每周内核与磁盘体检' : 'e.g. Weekly Disk & Kernel Check'}
                  data-testid="flow-blank-name-input"
                />
              </div>
              <div className="space-y-1">
                <label className="text-[11.5px] text-[var(--rh-text-secondary)]">
                  {t('flow.modal.slugLabel')}
                </label>
                <Input
                  value={blankSlug}
                  onChange={(e) => setBlankSlug(e.target.value)}
                  placeholder="weekly-disk-check"
                  data-testid="flow-blank-slug-input"
                  className="mono"
                />
              </div>
              <div className="space-y-1">
                <label className="text-[11.5px] text-[var(--rh-text-secondary)]">
                  {t('flow.modal.descLabel')}
                </label>
                <Input
                  value={blankDesc}
                  onChange={(e) => setBlankDesc(e.target.value)}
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

          {tab === 'import' && (
            <div className="space-y-3">
              <label className="flex cursor-pointer flex-col items-center justify-center gap-1.5 rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-strong)] bg-[var(--rh-bg-subtle)]/50 px-4 py-6 text-center hover:border-[var(--rh-primary)]">
                <UploadIcon className="h-5 w-5 text-[var(--rh-primary)]" />
                <span className="font-medium text-[var(--rh-text-primary)]">
                  {zipFileName || t('flow.modal.tabImportZip')}
                </span>
                <span className="text-[11px] text-[var(--rh-text-muted)]">
                  {isZh
                    ? '导入后自动标为待审阅，本机主机与凭据完全隔离'
                    : 'Imported packs start untrusted with isolated local bindings'}
                </span>
                <input
                  type="file"
                  accept=".zip,.rhflow.zip"
                  data-testid="flow-import-zip-input"
                  onChange={(e) => void handleZipFilePicked(e)}
                  className="sr-only"
                />
              </label>

              {importPreview && (
                <div
                  data-testid="flow-import-preview"
                  className="space-y-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 p-3"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-medium text-[var(--rh-text-primary)]">
                      {importPreview.name}
                    </span>
                    <Badge variant="neutral" className="mono text-[10px]">
                      {importPreview.stepCount} steps / {importPreview.fileCount} files
                    </Badge>
                  </div>
                  <div className="space-y-1">
                    <label className="text-[11px] text-[var(--rh-text-muted)]">
                      {t('flow.modal.slugLabel')}
                    </label>
                    <Input
                      value={importSlug}
                      onChange={(e) => setImportSlug(e.target.value)}
                      className="mono h-7 text-[11.5px]"
                    />
                  </div>
                  <div className="flex justify-end">
                    <Button
                      type="button"
                      size="xs"
                      variant="primary"
                      disabled={busy}
                      data-testid="flow-import-confirm-btn"
                      onClick={() => void handleConfirmImport()}
                    >
                      {busy ? <Loader2 className="h-3 w-3 animate-spin" /> : null}
                      <span>{t('flow.modal.importBtn')}</span>
                    </Button>
                  </div>
                </div>
              )}
            </div>
          )}

          {tab === 'ai' && (
            <div className="space-y-2.5">
              <Textarea
                rows={4}
                value={aiPrompt}
                onChange={(e) => setAiPrompt(e.target.value)}
                placeholder={
                  isZh
                    ? '描述你想要的自动化流程，AI 将通过 flow_upsert 直接生成可编辑脚本目录…'
                    : 'Describe the flow you need; AI Assistant will generate editable scripts via flow_upsert…'
                }
                data-testid="flow-ai-create-input"
              />
              <div className="flex justify-end">
                <Button
                  type="button"
                  size="xs"
                  variant="agent"
                  disabled={!aiPrompt.trim()}
                  data-testid="flow-ai-create-submit-btn"
                  onClick={() => {
                    const p = aiPrompt.trim();
                    if (!p) return;
                    setAiPrompt('');
                    onOpenChange(false);
                    onAskAiCreate(p);
                  }}
                >
                  <BotIcon className="h-3.5 w-3.5" />
                  <span>{t('flow.modal.tabAiCreate')}</span>
                </Button>
              </div>
            </div>
          )}
        </div>
      </DialogPopup>
    </Dialog>
  );
}

// --- 2. One-Time Code Diff Trust Modal ---

export interface TrustDiffModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  report: TrustDiffReport | null;
  busy?: boolean;
  errorMsg?: string;
  onTrustAndRun: (digest: string) => void;
  onTrustOnly: (digest: string) => void;
}

export function TrustDiffModal({
  open,
  onOpenChange,
  locale,
  report,
  busy = false,
  errorMsg = '',
  onTrustAndRun,
  onTrustOnly,
}: TrustDiffModalProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const isZh = isZhLocale(locale);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup
        className="flex max-h-[84vh] max-w-[600px] flex-col"
        closeLabel={t('core.agent.drawer.close')}
        data-testid="flow-trust-modal"
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-1.5">
            <ShieldCheckIcon className="h-4 w-4 text-[var(--rh-primary)]" />
            <span>{t('flow.trust.modalTitle')}</span>
          </DialogTitle>
          <DialogDescription>
            {report?.firstTrust ? t('flow.trust.modalFirstTrust') : t('flow.trust.modalChanged')}
          </DialogDescription>
        </DialogHeader>

        <div className="flex-1 space-y-3 overflow-y-auto px-4 py-2 text-[12px]">
          {errorMsg && (
            <Alert variant="danger" className="py-1.5 text-[11.5px]">
              {errorMsg}
            </Alert>
          )}

          {report && (
            <>
              <div className="flex flex-wrap items-center gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-3 py-2 text-[11px]">
                <span className="text-[var(--rh-text-muted)]">
                  {isZh ? '纯代码指纹：' : 'Code Digest:'}
                </span>
                <span className="mono text-[var(--rh-text-primary)]">
                  {stripCjkInMono(report.newDigest.slice(0, 20))}
                </span>
                {report.oldDigest && (
                  <span className="mono text-[var(--rh-text-muted)]">
                    (prev {stripCjkInMono(report.oldDigest.slice(0, 14))})
                  </span>
                )}
              </div>

              {/* Declared Business Effects */}
              <div className="space-y-1.5">
                <div className="text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                  {t('flow.trust.effectsLabel')}
                </div>
                {report.declaredEffects.length === 0 ? (
                  <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                    {t('flow.trust.noEffects')}
                  </div>
                ) : (
                  <div className="flex flex-wrap gap-1.5" data-testid="flow-trust-effects-list">
                    {report.declaredEffects.map((eff) => (
                      <Badge key={eff} variant="warning" className="text-[10.5px]">
                        {formatEffectLabel(eff, locale)}
                      </Badge>
                    ))}
                  </div>
                )}
              </div>

              {/* Line-Level Unified Diffs */}
              {report.changedFiles.length === 0 ? (
                <div className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-4 text-center text-[var(--rh-text-muted)]">
                  {t('flow.trust.noDiff')}
                </div>
              ) : (
                <div className="space-y-2.5" data-testid="flow-trust-diff-files">
                  {report.changedFiles.map((file) => (
                    <div
                      key={file.path}
                      className="overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)]"
                    >
                      <div className="flex items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)] px-3 py-1.5 text-[11px]">
                        <span className={cn('font-medium', !hasCjk(file.path) && 'mono')}>
                          {file.path}
                        </span>
                        <Badge
                          variant={
                            file.status === 'added'
                              ? 'success'
                              : file.status === 'removed'
                                ? 'danger'
                                : 'warning'
                          }
                          className="mono px-1.5 py-0 text-[10px]"
                        >
                          {stripCjkInMono(file.status)}
                        </Badge>
                      </div>
                      <div className="max-h-[200px] overflow-auto p-2 text-[11px] leading-relaxed">
                        {file.lines.slice(0, 120).map((line, lIdx) => {
                          const isAdd = line.kind === 'add';
                          const isRem = line.kind === 'remove';
                          const lineHasCjk = hasCjk(line.text);
                          return (
                            <div
                              key={`${file.path}-${lIdx}`}
                              className={cn(
                                'flex gap-2 px-1.5 py-0.5',
                                isAdd && 'bg-[var(--rh-success-soft)]/70 text-[var(--rh-success)]',
                                isRem && 'bg-[var(--rh-danger-soft)]/70 text-[var(--rh-danger)]',
                                !isAdd && !isRem && 'text-[var(--rh-text-secondary)]',
                              )}
                            >
                              <span className="mono w-4 shrink-0 select-none">
                                {isAdd ? '+' : isRem ? '-' : ' '}
                              </span>
                              <span
                                className={cn(
                                  'min-w-0 flex-1 whitespace-pre-wrap break-all',
                                  !lineHasCjk && 'mono',
                                )}
                              >
                                {line.text}
                              </span>
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </>
          )}
        </div>

        <DialogFooter className="gap-2">
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={busy || !report}
            data-testid="flow-trust-only-btn"
            onClick={() => report && onTrustOnly(report.newDigest)}
          >
            {t('flow.trust.approveOnly')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="primary"
            disabled={busy || !report}
            data-testid="flow-trust-approve-run-btn"
            onClick={() => report && onTrustAndRun(report.newDigest)}
          >
            {busy ? <Loader2 className="h-3 w-3 animate-spin" /> : null}
            <span>{t('flow.trust.approveAndRun')}</span>
          </Button>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}

// --- 3. Disk Directory Inspector Modal ---

export interface DiskDirInspectorModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  slug: string;
  dirPath: string;
  rawYaml: string;
  files: FlowFileEntry[];
}

export function DiskDirInspectorModal({
  open,
  onOpenChange,
  locale,
  slug,
  dirPath,
  rawYaml,
  files,
}: DiskDirInspectorModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);
  const yamlHasCjk = hasCjk(rawYaml);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup
        className="flex max-h-[84vh] max-w-[620px] flex-col"
        closeLabel={t('core.agent.drawer.close')}
        data-testid="flow-dir-modal"
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-1.5">
            <FolderOpenIcon className="h-4 w-4 text-[var(--rh-primary)]" />
            <span>{t('flow.modal.dirTitle')}</span>
          </DialogTitle>
          <DialogDescription>
            <span className={cn(!hasCjk(dirPath) && 'mono')}>{dirPath}</span>
          </DialogDescription>
        </DialogHeader>

        <div className="flex-1 space-y-3 overflow-y-auto px-4 py-2 text-[12px]">
          <div className="space-y-1.5">
            <div className="flex items-center justify-between">
              <span className="font-medium text-[var(--rh-text-secondary)]">
                {isZh ? `目录文件 (${files.length})` : `Directory Files (${files.length})`}
              </span>
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="flow-dir-open-os-btn"
                onClick={() => void FlowApi.openFlowDir(slug).catch(() => {})}
                className="gap-1"
              >
                <ExternalLinkIcon className="h-3 w-3" />
                <span>{t('flow.topbar.openDir')}</span>
              </Button>
            </div>
            <div className="divide-y divide-[var(--rh-border-subtle)] rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40">
              {files.map((f) => (
                <div
                  key={f.path}
                  className="flex items-center justify-between gap-2 px-3 py-1.5 text-[11.5px]"
                >
                  <span className={cn('flex min-w-0 items-center gap-1.5 truncate', !hasCjk(f.path) && 'mono')}>
                    <FileCode2Icon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
                    <span className="truncate">{f.path}</span>
                  </span>
                  <span className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]">
                    {f.size} B · {stripCjkInMono((f.sha256 || '').slice(0, 8))}
                  </span>
                </div>
              ))}
            </div>
          </div>

          <div className="space-y-1">
            <div className="mono text-[11px] font-medium text-[var(--rh-text-muted)]">
              flow.yaml
            </div>
            <div
              className={cn(
                'max-h-[240px] overflow-auto rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 p-3 text-[11.5px] leading-relaxed whitespace-pre-wrap break-words',
                !yamlHasCjk && 'mono',
              )}
            >
              {rawYaml}
            </div>
          </div>
        </div>
      </DialogPopup>
    </Dialog>
  );
}

// --- 4. Add Step Modal ---

export interface AddStepModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  existingStepIds: string[];
  onAddStep: (step: FlowStep, starterScript?: { relPath: string; content: string }) => Promise<void>;
}

export function AddStepModal({
  open,
  onOpenChange,
  locale,
  existingStepIds,
  onAddStep,
}: AddStepModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);
  const [kind, setKind] = useState<FlowStepKind>('script');
  const [title, setTitle] = useState('');
  const [appUses, setAppUses] = useState('app.speedtest_and_register');
  const [agentScope, setAgentScope] = useState<'per_host' | 'aggregate'>('per_host');
  const [agentRule, setAgentRule] = useState('');
  const [busy, setBusy] = useState(false);

  const handleSubmit = async () => {
    if (busy) return;
    setBusy(true);
    try {
      const nextNum = String(existingStepIds.length + 1).padStart(2, '0');
      let candidateId = `${nextNum}-${kind}`;
      let suffix = 1;
      while (existingStepIds.includes(candidateId)) {
        suffix += 1;
        candidateId = `${nextNum}-${kind}-${suffix}`;
      }
      const cleanTitle =
        title.trim() ||
        (kind === 'script'
          ? isZh
            ? '远端脚本步骤'
            : 'Remote Script Step'
          : kind === 'app'
            ? isZh
              ? '本机能力步骤'
              : 'Local Capability Step'
            : kind === 'agent'
              ? isZh
                ? 'AI 裁判步骤'
                : 'AI Judge Step'
              : isZh
                ? '本机脚本步骤'
                : 'Local Script Step');

      if (kind === 'script' || kind === 'local_script') {
        const relPath = `scripts/${candidateId}/run.sh`;
        const starter = `#!/usr/bin/env sh\nset -eu\nprintf '{"summary":"%s done"}\\n' "${candidateId}" > "\${RH_OUTPUT_FILE:-/dev/null}"\necho "[${candidateId}] ok"\n`;
        await onAddStep(
          {
            id: candidateId,
            title: cleanTitle,
            kind,
            entry: relPath,
            onError: 'stop',
            timeoutSec: 90,
          },
          { relPath, content: starter },
        );
      } else if (kind === 'app') {
        await onAddStep({
          id: candidateId,
          title: cleanTitle,
          kind: 'app',
          uses: appUses,
          onError: 'stop',
          timeoutSec: 90,
        });
      } else {
        await onAddStep({
          id: candidateId,
          title: cleanTitle,
          kind: 'agent',
          readOnly: true,
          agentScope,
          agentRule:
            agentRule.trim() ||
            (isZh
              ? '检查上游输出是否符合预期，达标则放行，否则中止并给出摘要。'
              : 'Evaluate upstream output and decide whether to continue or stop.'),
          onError: 'stop',
        });
      }
      setTitle('');
      setAgentRule('');
      onOpenChange(false);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup
        className="max-w-[460px]"
        closeLabel={t('core.agent.drawer.close')}
        data-testid="flow-add-step-modal"
      >
        <DialogHeader>
          <DialogTitle>{t('flow.modal.addStepTitle')}</DialogTitle>
          <DialogDescription>
            {isZh
              ? '直接写入 flow.yaml 与本地脚本目录，零复杂配置。'
              : 'Appends a step directly to flow.yaml and disk scripts.'}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-3 px-4 py-2 text-[12px]">
          <div className="grid grid-cols-2 gap-1.5">
            {(['script', 'app', 'agent', 'local_script'] as FlowStepKind[]).map((k) => (
              <button
                key={k}
                type="button"
                data-testid={`flow-add-kind-${k}`}
                onClick={() => setKind(k)}
                className={cn(
                  'cursor-pointer rounded-[var(--rh-radius-md)] border px-3 py-2 text-left text-[12px] font-medium transition-colors',
                  kind === k
                    ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                    : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 text-[var(--rh-text-secondary)] hover:border-[var(--rh-border-strong)]',
                )}
              >
                {t(`flow.step.kind.${k}`)}
              </button>
            ))}
          </div>

          <div className="space-y-1">
            <label className="text-[11.5px] text-[var(--rh-text-secondary)]">
              {isZh ? '步骤名称' : 'Step Title'}
            </label>
            <Input
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder={t(`flow.step.kind.${kind}`)}
              data-testid="flow-add-step-title-input"
            />
          </div>

          {kind === 'app' && (
            <div className="space-y-1">
              <label className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {isZh ? '选择本机能力' : 'Local Capability'}
              </label>
              <Select value={appUses} onValueChange={(v) => v && setAppUses(v)}>
                <SelectTrigger className="h-8 text-[12px]">
                  <SelectValue />
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="app.speedtest_and_register">
                    app.speedtest_and_register
                  </SelectItem>
                  <SelectItem value="app.sub_publish">app.sub_publish</SelectItem>
                  <SelectItem value="app.api_call">app.api_call</SelectItem>
                </SelectPopup>
              </Select>
            </div>
          )}

          {kind === 'agent' && (
            <div className="space-y-2">
              <Select
                value={agentScope}
                onValueChange={(v) => v && setAgentScope(v as 'per_host' | 'aggregate')}
              >
                <SelectTrigger className="h-8 text-[12px]">
                  <SelectValue />
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="per_host">{isZh ? '按单机判断' : 'Per Host'}</SelectItem>
                  <SelectItem value="aggregate">
                    {isZh ? '多机汇总判断' : 'Aggregate All'}
                  </SelectItem>
                </SelectPopup>
              </Select>
              <Textarea
                rows={3}
                value={agentRule}
                onChange={(e) => setAgentRule(e.target.value)}
                placeholder={isZh ? '输入只读判断规则…' : 'Enter read-only judgment rule…'}
              />
            </div>
          )}
        </div>

        <DialogFooter>
          <Button type="button" size="xs" variant="outline" onClick={() => onOpenChange(false)}>
            {t('host.add.cancel')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="primary"
            disabled={busy}
            data-testid="flow-add-step-confirm-btn"
            onClick={() => void handleSubmit()}
          >
            {busy ? <Loader2 className="h-3 w-3 animate-spin" /> : <PlusIcon className="h-3 w-3" />}
            <span>{t('flow.step.addBtn')}</span>
          </Button>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}

// --- 5. Schedule Modal (Local SQLite only) ---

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
            <ClockIcon className="h-4 w-4 text-[var(--rh-primary)]" />
            <span>{t('flow.modal.scheduleTitle')}</span>
          </DialogTitle>
          <DialogDescription>
            {isZh
              ? '定时配置仅存本机数据库，不会修改或污染 flow.yaml。'
              : 'Stored privately in local SQLite without modifying flow.yaml.'}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-3 px-4 py-2 text-[12px]">
          {errorMsg && (
            <Alert variant="danger" className="py-1.5 text-[11.5px]">
              {errorMsg}
            </Alert>
          )}

          {schedules.length > 0 && (
            <div className="space-y-1.5">
              {schedules.map((sc) => (
                <div
                  key={sc.id}
                  className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 px-3 py-1.5"
                >
                  <span className="mono text-[11.5px] font-medium text-[var(--rh-text-primary)]">
                    {stripCjkInMono(sc.cronExpr)}
                  </span>
                  <Button
                    type="button"
                    size="icon"
                    variant="ghost"
                    disabled={busy}
                    aria-label={isZh ? '删除定时计划' : 'Delete schedule'}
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
            <label className="text-[11.5px] text-[var(--rh-text-secondary)]">
              {t('flow.modal.scheduleCronLabel')}
            </label>
            <Input
              value={cronExpr}
              onChange={(e) => setCronExpr(e.target.value)}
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

// --- 6. Delete Flow Confirm Dialog ---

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
        <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[12px] font-medium text-[var(--rh-text-primary)]">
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
