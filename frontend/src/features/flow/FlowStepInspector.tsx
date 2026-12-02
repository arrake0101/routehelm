import {
  ArrowDownIcon,
  ArrowUpIcon,
  CheckIcon,
  CopyIcon,
  DownloadIcon,
  ExternalLinkIcon,
  FileCode2Icon,
  Loader2,
  PlayIcon,
  QrCodeIcon,
  SaveIcon,
  ShieldCheckIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Dialog,
  DialogPopup,
  DialogTitle,
  Input,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
  Textarea,
  cn,
} from '@/components/ui';
import {
  FlowApi,
  SettingsApi,
  type CredentialMeta,
  type FlowFileEntry,
  type FlowParam,
  type FlowRunStepRecord,
  type FlowStep,
  type FlowStepPatch,
  type HostRecord,
  type LocalPreflightResult,
  type ManagedSingBoxInfo,
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import {
  copyTextSafe,
  extractStepUri,
  formatEffectLabel,
  generateOfflineQrDataUri,
  getStepScriptFiles,
  isZhLocale,
  localizeStepDisplay,
} from './flowUtils';

export type InspectorTabId = 'params' | 'files' | 'output';

export interface FlowStepInspectorProps {
  locale: string;
  slug: string;
  dirPath: string;
  step: FlowStep;
  stepIndex: number;
  totalSteps: number;
  flowParams: FlowParam[];
  bindingParams: Record<string, unknown>;
  allFiles: FlowFileEntry[];
  credentials: CredentialMeta[];
  resolvedHosts: HostRecord[];
  activeTab: InspectorTabId;
  stepRunRecord?: FlowRunStepRecord | null;
  liveLogs?: string;
  artifacts?: Array<Record<string, unknown>>;
  reusedPrior?: boolean;
  running?: boolean;
  onChangeTab: (tab: InspectorTabId) => void;
  onClose: () => void;
  onPatchStep: (patch: FlowStepPatch) => Promise<void>;
  onUpdateBindingParams: (nextParams: Record<string, unknown>) => Promise<void>;
  onMoveStep: (dir: 'up' | 'down') => Promise<void>;
  onDeleteStep: () => Promise<void>;
  onRunOnlyStep: (stepId: string) => void;
  onFileSaved: () => Promise<void>;
}

const VAULT_NONE = '__none__';

function FlowStepInspectorImpl({
  locale,
  slug,
  dirPath,
  step,
  stepIndex,
  totalSteps,
  flowParams,
  bindingParams,
  allFiles,
  credentials,
  resolvedHosts,
  activeTab,
  stepRunRecord,
  liveLogs = '',
  artifacts,
  reusedPrior = false,
  running = false,
  onChangeTab,
  onClose,
  onPatchStep,
  onUpdateBindingParams,
  onMoveStep,
  onDeleteStep,
  onRunOnlyStep,
  onFileSaved,
}: FlowStepInspectorProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const isZh = isZhLocale(locale);
  const localizedStep = useMemo(() => localizeStepDisplay(step, locale), [step, locale]);

  const [titleDraft, setTitleDraft] = useState(localizedStep.title);
  const [whenDraft, setWhenDraft] = useState(step.when ?? '');
  const [agentRuleDraft, setAgentRuleDraft] = useState(step.agentRule ?? '');
  const [paramDrafts, setParamDrafts] = useState<Record<string, unknown>>(bindingParams);

  // Script files state
  const scriptFiles = useMemo(() => getStepScriptFiles(step, allFiles), [step, allFiles]);
  const [activeFilePath, setActiveFilePath] = useState<string>(scriptFiles[0]?.path ?? '');
  const [fileContent, setFileContent] = useState('');
  const [savedFileContent, setSavedFileContent] = useState('');
  const [fileLoading, setFileLoading] = useState(false);
  const [fileSaving, setFileSaving] = useState(false);
  const [fileSavedFlash, setFileSavedFlash] = useState(false);
  const [fileError, setFileError] = useState('');

  // Managed sing-box & local preflight readiness
  const [singBoxInfo, setSingBoxInfo] = useState<ManagedSingBoxInfo | null>(null);
  const [singBoxBusy, setSingBoxBusy] = useState(false);
  const [singBoxError, setSingBoxError] = useState('');
  const [localPreflight, setLocalPreflight] = useState<LocalPreflightResult | null>(null);

  // Output URI & offline QR state
  const outputUri = useMemo(
    () => extractStepUri(stepRunRecord, artifacts),
    [stepRunRecord, artifacts],
  );
  const [qrOpen, setQrOpen] = useState(false);
  const [qrDataUri, setQrDataUri] = useState('');
  const [copiedUri, setCopiedUri] = useState(false);

  useEffect(() => {
    setTitleDraft(localizedStep.title);
    setWhenDraft(step.when ?? '');
    setAgentRuleDraft(step.agentRule ?? '');
  }, [step.id, localizedStep.title, step.when, step.agentRule]);

  useEffect(() => {
    setParamDrafts(bindingParams);
  }, [bindingParams, slug]);

  useEffect(() => {
    if (scriptFiles.length === 0) {
      setActiveFilePath('');
      return;
    }
    if (!scriptFiles.some((f) => f.path === activeFilePath)) {
      setActiveFilePath(scriptFiles[0].path);
    }
  }, [scriptFiles, activeFilePath]);

  // Load selected script file content when files tab is active
  useEffect(() => {
    if (activeTab !== 'files' || !activeFilePath) return;
    let cancelled = false;
    setFileLoading(true);
    setFileError('');
    setFileSavedFlash(false);
    void FlowApi.readFlowFile(slug, activeFilePath)
      .then((content) => {
        if (cancelled) return;
        setFileContent(content);
        setSavedFileContent(content);
      })
      .catch((err) => {
        if (!cancelled) setFileError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (!cancelled) setFileLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [activeTab, slug, activeFilePath]);

  // Load managed sing-box status for app.speedtest_and_register
  useEffect(() => {
    if (step.kind !== 'app' || step.uses !== 'app.speedtest_and_register') return;
    let cancelled = false;
    void SettingsApi.getManagedSingBoxStatus()
      .then((info) => {
        if (!cancelled) setSingBoxInfo(info);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [step.kind, step.uses]);

  // Check local bash preflight for local_script
  useEffect(() => {
    if (step.kind !== 'local_script') return;
    let cancelled = false;
    void FlowApi.checkLocalPreflight()
      .then((res) => {
        if (!cancelled) setLocalPreflight(res);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [step.kind]);

  // Lazy offline SVG QR generation
  useEffect(() => {
    if (!qrOpen || !outputUri) {
      setQrDataUri('');
      return;
    }
    let cancelled = false;
    void generateOfflineQrDataUri(outputUri).then((uri) => {
      if (!cancelled) setQrDataUri(uri);
    });
    return () => {
      cancelled = true;
    };
  }, [qrOpen, outputUri]);

  const handleCommitTitle = async () => {
    const trimmed = titleDraft.trim();
    if (!trimmed || trimmed === (step.title || '').trim()) return;
    await onPatchStep({ id: step.id, title: trimmed });
  };

  const handleCommitWhen = async () => {
    const trimmed = whenDraft.trim();
    if (trimmed === (step.when ?? '').trim()) return;
    await onPatchStep({ id: step.id, when: trimmed });
  };

  const handleCommitAgentRule = async () => {
    const trimmed = agentRuleDraft.trim();
    if (trimmed === (step.agentRule ?? '').trim()) return;
    await onPatchStep({ id: step.id, agentRule: trimmed });
  };

  const handleSaveFile = async () => {
    if (!activeFilePath || fileSaving) return;
    setFileSaving(true);
    setFileError('');
    try {
      await FlowApi.writeFlowFile({
        slug,
        relPath: activeFilePath,
        content: fileContent,
        recordUndo: false,
      });
      setSavedFileContent(fileContent);
      setFileSavedFlash(true);
      await onFileSaved();
      window.setTimeout(() => setFileSavedFlash(false), 1800);
    } catch (err) {
      setFileError(err instanceof Error ? err.message : String(err));
    } finally {
      setFileSaving(false);
    }
  };

  const handleDownloadSingBox = async () => {
    if (singBoxBusy) return;
    setSingBoxBusy(true);
    setSingBoxError('');
    try {
      const info = await SettingsApi.downloadManagedSingBox('');
      setSingBoxInfo(info);
    } catch (err) {
      setSingBoxError(err instanceof Error ? err.message : String(err));
    } finally {
      setSingBoxBusy(false);
    }
  };

  const handleParamChange = (name: string, value: unknown) => {
    const next = { ...paramDrafts, [name]: value };
    setParamDrafts(next);
  };

  const handleCommitParams = async (override?: Record<string, unknown>) => {
    await onUpdateBindingParams(override ?? paramDrafts);
  };

  // Identify flow params relevant to this step (referenced in step.params or show all on first/matching steps)
  const relevantParams = useMemo(() => {
    if (flowParams.length === 0) return [];
    const stepSerialized = JSON.stringify(step.params ?? {}) + (step.when ?? '');
    const matched = flowParams.filter((fp) => stepSerialized.includes(`params.${fp.name}`));
    return matched.length > 0 ? matched : stepIndex === 0 ? flowParams : [];
  }, [flowParams, step.params, step.when, stepIndex]);

  const combinedLogs = useMemo(() => {
    const base = stepRunRecord?.logText || '';
    if (!liveLogs) return base;
    if (base && liveLogs.includes(base)) return liveLogs;
    return base ? `${base}\n${liveLogs}` : liveLogs;
  }, [stepRunRecord?.logText, liveLogs]);

  const fileDirty = fileContent !== savedFileContent;
  const onErrorVal = step.onError || 'stop';

  return (
    <Dialog
      open={true}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogPopup
        showCloseButton={false}
        data-testid="flow-step-inspector"
        aria-label={localizedStep.title}
        className="flex max-h-[85vh] w-[92vw] max-w-[740px] flex-col overflow-hidden"
      >
        <DialogTitle className="sr-only">{localizedStep.title}</DialogTitle>

        {/* Modal Header */}
        <div className="flex items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)] px-4 py-2.5">
          <div className="flex min-w-0 flex-1 items-center gap-2">
            <span className="mono inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] text-[11px] font-semibold text-[var(--rh-text-secondary)]">
              {stepIndex + 1}
            </span>
            <Input
              value={titleDraft}
              onChange={(e) => setTitleDraft(e.target.value)}
              onBlur={() => void handleCommitTitle()}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.currentTarget.blur();
                }
              }}
              aria-label={t('flow.modal.nameLabel')}
              data-testid="flow-inspector-title-input"
              className="h-7 min-w-0 flex-1 border-transparent bg-transparent px-1 text-[13px] font-semibold text-[var(--rh-text-primary)] hover:border-[var(--rh-border-subtle)] focus-visible:border-[var(--rh-primary)] focus-visible:bg-[var(--rh-bg-input)]"
            />
          </div>
          <div className="flex shrink-0 items-center gap-1">
            <Button
              type="button"
              size="icon"
              variant="ghost"
              disabled={stepIndex === 0}
              aria-label={isZh ? '上移步骤' : 'Move step up'}
              data-testid="flow-inspector-move-up"
              onClick={() => void onMoveStep('up')}
              className="h-7 w-7"
            >
              <ArrowUpIcon className="h-3.5 w-3.5" />
            </Button>
            <Button
              type="button"
              size="icon"
              variant="ghost"
              disabled={stepIndex >= totalSteps - 1}
              aria-label={isZh ? '下移步骤' : 'Move step down'}
              data-testid="flow-inspector-move-down"
              onClick={() => void onMoveStep('down')}
              className="h-7 w-7"
            >
              <ArrowDownIcon className="h-3.5 w-3.5" />
            </Button>
            <Button
              type="button"
              size="icon"
              variant="ghost"
              aria-label={isZh ? '删除步骤' : 'Delete step'}
              data-testid="flow-inspector-delete-step"
              onClick={() => void onDeleteStep()}
              className="h-7 w-7 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
            >
              <Trash2Icon className="h-3.5 w-3.5" />
            </Button>
            <Button
              type="button"
              size="icon"
              variant="ghost"
              aria-label={isZh ? '关闭' : 'Close'}
              data-testid="flow-inspector-close-btn"
              onClick={onClose}
              className="h-7 w-7"
            >
              <XIcon className="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>

        {/* 3 Tabs */}
        <div className="flex gap-1 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)] px-4 pt-1.5">
          {(
            [
              ['params', t('flow.inspector.tabParams')],
              ['files', t('flow.inspector.tabScript')],
              ['output', t('flow.inspector.tabOutput')],
            ] as Array<[InspectorTabId, string]>
          ).map(([tabKey, label]) => (
            <button
              key={tabKey}
              type="button"
              data-testid={`flow-inspector-tab-${tabKey}`}
              onClick={() => onChangeTab(tabKey)}
              className={cn(
                'cursor-pointer rounded-t-[var(--rh-radius-sm)] border border-b-0 px-3.5 py-1.5 text-[12px] font-medium transition-colors',
                activeTab === tabKey
                  ? 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)]'
                  : 'border-transparent text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]',
              )}
            >
              {label}
            </button>
          ))}
        </div>

        {/* Scrollable Body */}
        <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 py-3.5 text-[12px]">
        {activeTab === 'params' && (
          <>
            {localizedStep.description && (
              <p className="m-0 leading-relaxed text-[var(--rh-text-secondary)]">
                {localizedStep.description}
              </p>
            )}

            {/* Managed sing-box readiness for app.speedtest_and_register */}
            {step.kind === 'app' && step.uses === 'app.speedtest_and_register' && (
              <div
                data-testid="flow-inspector-singbox-card"
                className="space-y-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-3"
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="font-medium text-[var(--rh-text-primary)]">
                    {t('storage.singBoxTitle')}
                  </span>
                  {singBoxInfo?.installed ? (
                    <Badge variant="success" data-testid="flow-inspector-singbox-ready">
                      {t('storage.singBoxInstalled', {
                        version: singBoxInfo.version || 'managed',
                      })}
                    </Badge>
                  ) : (
                    <Button
                      type="button"
                      size="xs"
                      variant="primary"
                      disabled={singBoxBusy}
                      data-testid="flow-inspector-singbox-download-btn"
                      onClick={() => void handleDownloadSingBox()}
                    >
                      {singBoxBusy ? (
                        <Loader2 className="h-3 w-3 animate-spin" />
                      ) : (
                        <DownloadIcon className="h-3 w-3" />
                      )}
                      <span>
                        {singBoxBusy
                          ? t('storage.singBoxDownloading')
                          : t('storage.singBoxDownloadBtn')}
                      </span>
                    </Button>
                  )}
                </div>
                {singBoxError && (
                  <Alert variant="danger" className="py-1.5 text-[11px]">
                    {singBoxError}
                  </Alert>
                )}
              </div>
            )}

            {/* Local bash preflight notice for local_script */}
            {step.kind === 'local_script' && localPreflight && (
              <Alert variant={localPreflight.available ? 'info' : 'warning'} className="text-[11.5px]">
                <span className="min-w-0 flex-1">
                  {localPreflight.available
                    ? `${localPreflight.os} bash: ${localPreflight.bashPath || 'ready'}`
                    : localPreflight.message ||
                      (isZh
                        ? '本机未检测到可用 bash 环境，可在右侧 AI 助手改写为兼容脚本。'
                        : 'Local bash runtime not detected; ask AI Assistant to adapt this script.')}
                </span>
              </Alert>
            )}

            {/* Agent step scope & rule */}
            {step.kind === 'agent' && (
              <div className="space-y-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 p-3">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[var(--rh-text-secondary)]">
                    {isZh ? '裁判范围' : 'Judgment Scope'}
                  </span>
                  <Select
                    value={step.agentScope || 'per_host'}
                    onValueChange={(val) => {
                      if (val) void onPatchStep({ id: step.id, agentScope: val });
                    }}
                  >
                    <SelectTrigger className="h-7 w-[150px] text-[11.5px]">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectPopup>
                      <SelectItem value="per_host">
                        {isZh ? '按单机判断' : 'Per Host'}
                      </SelectItem>
                      <SelectItem value="aggregate">
                        {isZh ? '多机汇总判断' : 'Aggregate All'}
                      </SelectItem>
                    </SelectPopup>
                  </Select>
                </div>
                <div className="space-y-1">
                  <label className="text-[11.5px] text-[var(--rh-text-secondary)]">
                    {isZh ? 'AI 判断规则（严格只读）' : 'AI Judgment Rule (Read-Only)'}
                  </label>
                  <Textarea
                    rows={4}
                    value={agentRuleDraft}
                    onChange={(e) => setAgentRuleDraft(e.target.value)}
                    onBlur={() => void handleCommitAgentRule()}
                    data-testid="flow-inspector-agent-rule"
                    className="text-[12px]"
                  />
                </div>
              </div>
            )}

            {/* Flow-level bound params relevant to this step */}
            {relevantParams.length > 0 && (
              <div className="space-y-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-3">
                <div className="text-[11.5px] font-medium text-[var(--rh-text-primary)]">
                  {isZh ? '运行参数（本机私有配置，不改脚本指纹）' : 'Run Parameters (Local Binding)'}
                </div>
                {relevantParams.map((fp) => {
                  const curVal =
                    paramDrafts[fp.name] !== undefined ? paramDrafts[fp.name] : fp.default ?? '';
                  const labelText = isZh
                    ? (fp.label || fp.name).replace(/物理网卡/g, '本机网卡').replace(/\bVault\b/g, '凭据库')
                    : hasCjk(fp.label || '')
                      ? fp.name
                      : fp.label || fp.name;
                  return (
                    <div key={fp.name} className="space-y-1">
                      <label className="block text-[11.5px] text-[var(--rh-text-secondary)]">
                        {labelText}
                      </label>
                      {fp.type === 'bool' ? (
                        <Switch
                          checked={Boolean(curVal)}
                          onCheckedChange={(checked) => {
                            const next = { ...paramDrafts, [fp.name]: checked };
                            setParamDrafts(next);
                            void handleCommitParams(next);
                          }}
                        />
                      ) : fp.type === 'secret_ref' ? (
                        <Select
                          value={String(curVal || VAULT_NONE)}
                          onValueChange={(val) => {
                            const resolved = val === VAULT_NONE ? '' : val || '';
                            const next = { ...paramDrafts, [fp.name]: resolved };
                            setParamDrafts(next);
                            void handleCommitParams(next);
                          }}
                        >
                          <SelectTrigger className="h-7 text-[11.5px]">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectPopup>
                            <SelectItem value={VAULT_NONE}>
                              {isZh ? '未绑定凭据' : 'Unbound'}
                            </SelectItem>
                            {credentials.map((c) => (
                              <SelectItem key={c.ref} value={c.ref}>
                                {c.label || c.ref}
                              </SelectItem>
                            ))}
                          </SelectPopup>
                        </Select>
                      ) : (
                        <Input
                          type={fp.type === 'int' ? 'number' : 'text'}
                          value={String(curVal ?? '')}
                          onChange={(e) =>
                            handleParamChange(
                              fp.name,
                              fp.type === 'int' ? Number(e.target.value) : e.target.value,
                            )
                          }
                          onBlur={() => void handleCommitParams()}
                          data-testid={`flow-param-input-${fp.name}`}
                          className="h-7 text-[12px]"
                        />
                      )}
                    </div>
                  );
                })}
              </div>
            )}

            {/* Failure Policy & Conditional When */}
            <div className="space-y-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-3">
              <div className="flex items-center justify-between gap-2">
                <span className="text-[var(--rh-text-secondary)]">
                  {t('flow.inspector.onErrorLabel')}
                </span>
                <Select
                  value={onErrorVal}
                  onValueChange={(val) => {
                    if (val) void onPatchStep({ id: step.id, onError: val });
                  }}
                >
                  <SelectTrigger
                    className="h-7 w-[160px] text-[11.5px]"
                    data-testid="flow-inspector-onerror-select"
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value="stop">{t('flow.inspector.onError.stop')}</SelectItem>
                    <SelectItem value="continue">{t('flow.inspector.onError.continue')}</SelectItem>
                    <SelectItem value="retry">{t('flow.inspector.onError.retry')}</SelectItem>
                    <SelectItem value="agent_rescue">
                      {t('flow.inspector.onError.agent_rescue')}
                    </SelectItem>
                  </SelectPopup>
                </Select>
              </div>
              <div className="space-y-1">
                <label className="block text-[11.5px] text-[var(--rh-text-secondary)]">
                  {t('flow.inspector.whenLabel')}
                </label>
                <Input
                  value={whenDraft}
                  onChange={(e) => setWhenDraft(e.target.value)}
                  onBlur={() => void handleCommitWhen()}
                  placeholder="steps.01-inspect.status == 'succeeded'"
                  data-testid="flow-inspector-when-input"
                  className="mono h-7 text-[11.5px]"
                />
              </div>
            </div>

            {/* Single-step prior-output auto-backfill notice */}
            {stepIndex > 0 && (
              <div
                data-testid="flow-inspector-backfill-notice"
                className="flex items-start gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]/40 px-3 py-2 text-[11.5px] text-[var(--rh-text-secondary)]"
              >
                <ShieldCheckIcon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                <span>{t('flow.inspector.backfillHint')}</span>
              </div>
            )}

            {/* Declared effects */}
            {Array.isArray(step.effects) && step.effects.length > 0 && (
              <div className="space-y-1.5">
                <div className="text-[11px] font-medium text-[var(--rh-text-muted)]">
                  {t('flow.trust.effectsLabel')}
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {step.effects.map((eff) => (
                    <Badge key={eff} variant="neutral" className="text-[10.5px]">
                      {formatEffectLabel(eff, locale)}
                    </Badge>
                  ))}
                </div>
              </div>
            )}
          </>
        )}

        {activeTab === 'files' && (
          <>
            {scriptFiles.length === 0 ? (
              <div
                data-testid="flow-inspector-no-script-files"
                className="space-y-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 p-3.5"
              >
                <div className="font-medium text-[var(--rh-text-primary)]">
                  {t('flow.inspector.noScriptFiles')}
                </div>
                {step.kind === 'app' && (
                  <div className="space-y-1 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] p-2.5 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <div>
                      <span>{isZh ? '本机能力：' : 'App Capability: '}</span>
                      <span className="mono text-[var(--rh-text-primary)]">
                        {stripCjkInMono(step.uses || step.kind)}
                      </span>
                    </div>
                    <div>
                      <span>{isZh ? '目标主机：' : 'Target Hosts: '}</span>
                      <span>
                        {resolvedHosts.length > 0
                          ? resolvedHosts.map((h) => h.name).join(', ')
                          : t('flow.hosts.noneSelected')}
                      </span>
                    </div>
                  </div>
                )}
              </div>
            ) : (
              <div
                className="flex min-h-0 flex-1 flex-col gap-2.5"
                data-testid="flow-inspector-script-editor-panel"
              >
                <div className="flex items-center justify-between gap-2">
                  <span
                    className={cn(
                      'truncate text-[11px] text-[var(--rh-text-muted)]',
                      !hasCjk(step.scriptDir || step.entry || '') && 'mono',
                    )}
                    title={dirPath}
                  >
                    {step.scriptDir ? `${step.scriptDir}/` : step.entry}
                  </span>
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    data-testid="flow-inspector-open-external-btn"
                    onClick={() => void FlowApi.openFlowDir(slug).catch(() => {})}
                    className="h-6 shrink-0 gap-1 px-2 text-[11px]"
                  >
                    <ExternalLinkIcon className="h-3 w-3" />
                    <span>{t('flow.inspector.openExternal')}</span>
                  </Button>
                </div>

                {/* Multi-file tab switcher */}
                <div className="flex flex-wrap gap-1 border-b border-[var(--rh-border-subtle)] pb-1.5">
                  {scriptFiles.map((f) => {
                    const baseName = f.path.split('/').pop() || f.path;
                    const active = f.path === activeFilePath;
                    return (
                      <button
                        key={f.path}
                        type="button"
                        data-testid={`flow-file-tab-${baseName}`}
                        onClick={() => setActiveFilePath(f.path)}
                        className={cn(
                          'inline-flex cursor-pointer items-center gap-1 rounded-[var(--rh-radius-sm)] border px-2.5 py-1 text-[11.5px] transition-colors',
                          !hasCjk(baseName) && 'mono',
                          active
                            ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] font-medium text-[var(--rh-brand-text)]'
                            : 'border-transparent text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]',
                        )}
                      >
                        <FileCode2Icon className="h-3 w-3 shrink-0" />
                        <span>{baseName}</span>
                      </button>
                    );
                  })}
                </div>

                {fileError && (
                  <Alert variant="danger" className="py-1.5 text-[11px]">
                    {fileError}
                  </Alert>
                )}

                {fileLoading ? (
                  <div className="flex items-center justify-center gap-1.5 py-12 text-[var(--rh-text-muted)]">
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    <span>{isZh ? '正在读取磁盘脚本…' : 'Reading file from disk…'}</span>
                  </div>
                ) : (
                  <>
                    <Textarea
                      rows={16}
                      wrap="off"
                      value={fileContent}
                      onChange={(e) => setFileContent(e.target.value)}
                      data-testid="flow-inspector-file-textarea"
                      aria-label={activeFilePath}
                      spellCheck={false}
                      className="mono min-h-[340px] w-full flex-1 resize-y overflow-x-auto whitespace-pre text-[12px] leading-relaxed"
                    />
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-[11px] text-[var(--rh-text-muted)]">
                        {fileSavedFlash
                          ? t('flow.inspector.fileSaved')
                          : isZh
                            ? '保存直接写入磁盘目录并刷新纯代码指纹'
                            : 'Saves directly to disk and refreshes code digest'}
                      </span>
                      <Button
                        type="button"
                        size="xs"
                        variant="primary"
                        disabled={!fileDirty || fileSaving}
                        data-testid="flow-inspector-save-file-btn"
                        onClick={() => void handleSaveFile()}
                      >
                        {fileSaving ? (
                          <Loader2 className="h-3 w-3 animate-spin" />
                        ) : fileSavedFlash ? (
                          <CheckIcon className="h-3 w-3" />
                        ) : (
                          <SaveIcon className="h-3 w-3" />
                        )}
                        <span>
                          {fileSavedFlash
                            ? t('flow.inspector.fileSaved')
                            : t('flow.inspector.saveFile')}
                        </span>
                      </Button>
                    </div>
                  </>
                )}
              </div>
            )}
          </>
        )}

        {activeTab === 'output' && (
          <div className="space-y-3" data-testid="flow-inspector-output-panel">
            {reusedPrior && (
              <Alert variant="info" className="py-1.5 text-[11.5px]">
                {t('flow.step.reusedPriorNotice')}
              </Alert>
            )}
            {stepRunRecord || combinedLogs ? (
              <>
                {stepRunRecord?.summary && (
                  <div className="space-y-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 p-3">
                    <div className="text-[11px] text-[var(--rh-text-muted)]">
                      {isZh ? '执行结论' : 'Summary'}
                    </div>
                    <div className="font-medium text-[var(--rh-text-primary)]">
                      {stepRunRecord.summary}
                    </div>
                  </div>
                )}

                {outputUri && (
                  <div
                    data-testid="flow-inspector-uri-card"
                    className="space-y-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]/25 p-3"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-medium text-[var(--rh-brand-text)]">
                        {isZh ? '可用节点链接与离线二维码' : 'Share URI & Offline QR'}
                      </span>
                      <div className="flex items-center gap-1.5">
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          data-testid="flow-inspector-copy-uri-btn"
                          onClick={() => {
                            void copyTextSafe(outputUri);
                            setCopiedUri(true);
                            window.setTimeout(() => setCopiedUri(false), 1600);
                          }}
                        >
                          {copiedUri ? (
                            <CheckIcon className="h-3 w-3" />
                          ) : (
                            <CopyIcon className="h-3 w-3" />
                          )}
                          <span>
                            {copiedUri ? t('flow.step.copied') : t('flow.step.copyUri')}
                          </span>
                        </Button>
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          data-testid="flow-inspector-qr-btn"
                          onClick={() => setQrOpen((v) => !v)}
                        >
                          <QrCodeIcon className="h-3 w-3" />
                          <span>{t('flow.step.showQr')}</span>
                        </Button>
                      </div>
                    </div>
                    <div className="mono break-all rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] p-2 text-[11px]">
                      {stripCjkInMono(outputUri)}
                    </div>
                    {qrOpen && qrDataUri && (
                      <div className="flex justify-center pt-1">
                        <img
                          src={qrDataUri}
                          alt={t('flow.step.showQr')}
                          data-testid="flow-inspector-qr-img"
                          className="h-[168px] w-[168px] rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-white p-1"
                        />
                      </div>
                    )}
                  </div>
                )}

                <div className="space-y-1">
                  <div className="text-[11px] text-[var(--rh-text-muted)]">
                    {isZh ? '实时脱敏日志' : 'Scrubbed Live Logs'}
                  </div>
                  <div className="rh-term max-h-[360px] overflow-auto">
                    <pre className="m-0 whitespace-pre-wrap break-words text-[11px] leading-relaxed">
                      {combinedLogs
                        ? stripCjkInMono(combinedLogs)
                        : '--'}
                    </pre>
                  </div>
                </div>
              </>
            ) : (
              <div className="py-10 text-center text-[var(--rh-text-muted)]">
                {t('flow.run.empty')}
              </div>
            )}
          </div>
        )}
      </div>

      {/* Footer */}
      <div className="flex items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)] px-4 py-2.5">
        <Button
          type="button"
          size="xs"
          variant="outline"
          disabled={running}
          data-testid="flow-inspector-run-only-btn"
          onClick={() => onRunOnlyStep(step.id)}
          className="gap-1 border-[var(--rh-primary-border)] text-[var(--rh-brand-text)]"
        >
          <PlayIcon className="h-3 w-3" />
          <span>{t('flow.inspector.runOnlyStep')}</span>
        </Button>
        <Button
          type="button"
          size="xs"
          variant="primary"
          data-testid="flow-inspector-collapse-btn"
          onClick={onClose}
        >
          {isZh ? '完成' : 'Done'}
        </Button>
      </div>
      </DialogPopup>
    </Dialog>
  );
}

export const FlowStepInspector = memo(FlowStepInspectorImpl);
FlowStepInspector.displayName = 'FlowStepInspector';
