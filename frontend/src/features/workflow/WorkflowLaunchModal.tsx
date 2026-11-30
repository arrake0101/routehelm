import { CopyIcon, LayersIcon, Loader2, PlayIcon, PlusIcon, Trash2Icon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  ScrollArea,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
  Textarea,
} from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { translate } from '@/lib/i18n';
import type { WorkflowDefinition, WorkflowInputField } from '@/lib/workflow-types';
import { isZhLocale, localizeWorkflowName, localizeWorkflowText } from './workflowLocalization';

const EMPTY_SELECT_SENTINEL = '__routehelm_empty__';

export interface WorkflowLaunchModalProps {
  open: boolean;
  locale: string;
  workflow: WorkflowDefinition | null;
  hosts: HostRecord[];
  defaultHostIds?: string[];
  busy?: boolean;
  onOpenChange: (open: boolean) => void;
  onLaunchSingle: (inputs: Record<string, unknown>, hostIds: string[]) => Promise<void> | void;
  onLaunchBatch: (batchInputs: Record<string, unknown>[]) => Promise<void> | void;
}

function resolveWorkflowInputFields(
  workflow: WorkflowDefinition | null,
  isZh: boolean,
): WorkflowInputField[] {
  if (!workflow) return [];
  const raw =
    (Array.isArray(workflow.inputsSchema) && workflow.inputsSchema.length > 0
      ? workflow.inputsSchema
      : undefined) ??
    (() => {
      const formNode = workflow.nodes.find((n) => n.type === 'trigger.form');
      const schema = formNode?.config?.inputsSchema;
      return Array.isArray(schema) && schema.length > 0
        ? (schema as WorkflowInputField[])
        : undefined;
    })();
  if (raw) return raw;
  return [
    {
      key: 'hostIds',
      label: isZh ? '目标主机列表' : 'Target Hosts',
      type: 'hosts',
      required: true,
    },
  ];
}

function buildDefaultInputSet(
  fields: WorkflowInputField[],
  hosts: HostRecord[],
  defaultHostIds: string[],
): Record<string, unknown> {
  const firstHost = defaultHostIds[0] || hosts[0]?.id || '';
  const initialHosts = defaultHostIds.length > 0 ? [...defaultHostIds] : firstHost ? [firstHost] : [];
  const values: Record<string, unknown> = {};
  for (const f of fields) {
    if (f.defaultValue !== undefined && f.defaultValue !== null && f.defaultValue !== '') {
      values[f.key] = f.defaultValue;
      continue;
    }
    switch (f.type) {
      case 'host':
        values[f.key] = firstHost;
        break;
      case 'hosts':
        values[f.key] = [...initialHosts];
        break;
      case 'boolean':
        values[f.key] = false;
        break;
      case 'number':
        values[f.key] = 0;
        break;
      case 'select':
        values[f.key] = f.options?.[0]?.value ?? '';
        break;
      default:
        values[f.key] = '';
    }
  }
  return values;
}

function extractHostIdsFromInputs(
  fields: WorkflowInputField[],
  values: Record<string, unknown>,
  fallbackHostIds: string[],
): string[] {
  const ids = new Set<string>();
  for (const f of fields) {
    const v = values[f.key];
    if (f.type === 'hosts' && Array.isArray(v)) {
      for (const item of v) {
        if (typeof item === 'string' && item.trim()) ids.add(item.trim());
      }
    } else if (f.type === 'host' && typeof v === 'string' && v.trim()) {
      ids.add(v.trim());
    }
  }
  if (ids.size === 0) {
    for (const hid of fallbackHostIds) {
      if (hid.trim()) ids.add(hid.trim());
    }
  }
  return Array.from(ids);
}

export function WorkflowLaunchModal({
  open,
  locale,
  workflow,
  hosts,
  defaultHostIds = [],
  busy = false,
  onOpenChange,
  onLaunchSingle,
  onLaunchBatch,
}: WorkflowLaunchModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);

  const fields = useMemo(
    () => resolveWorkflowInputFields(workflow, isZh),
    [workflow, isZh],
  );

  const [runMode, setRunMode] = useState<'single' | 'batch'>('single');
  const [inputSets, setInputSets] = useState<Record<string, unknown>[]>([]);
  const [errorMsg, setErrorMsg] = useState('');
  const initializedWorkflowIdRef = useRef<string | null>(null);
  const fieldsRef = useRef(fields);
  fieldsRef.current = fields;
  const hostsRef = useRef(hosts);
  hostsRef.current = hosts;
  const defaultHostIdsRef = useRef(defaultHostIds);
  defaultHostIdsRef.current = defaultHostIds;

  useEffect(() => {
    if (!open || !workflow) {
      initializedWorkflowIdRef.current = null;
      return;
    }
    if (initializedWorkflowIdRef.current === workflow.id) {
      return;
    }
    initializedWorkflowIdRef.current = workflow.id;
    const base = buildDefaultInputSet(fieldsRef.current, hostsRef.current, defaultHostIdsRef.current);
    setRunMode('single');
    setInputSets([base]);
    setErrorMsg('');
  }, [open, workflow]);

  const updateSetField = (setIdx: number, key: string, val: unknown) => {
    setInputSets((prev) =>
      prev.map((row, i) => (i === setIdx ? { ...row, [key]: val } : row)),
    );
  };

  const addBatchSet = () => {
    const base = buildDefaultInputSet(fields, hosts, defaultHostIds);
    setInputSets((prev) => [...prev, base]);
  };

  const duplicateBatchSet = (idx: number) => {
    setInputSets((prev) => {
      const copy = JSON.parse(JSON.stringify(prev[idx] ?? {})) as Record<string, unknown>;
      return [...prev.slice(0, idx + 1), copy, ...prev.slice(idx + 1)];
    });
  };

  const removeBatchSet = (idx: number) => {
    setInputSets((prev) => (prev.length <= 1 ? prev : prev.filter((_, i) => i !== idx)));
  };

  const validateSets = (sets: Record<string, unknown>[]): string | null => {
    for (let i = 0; i < sets.length; i++) {
      const row = sets[i];
      for (const f of fields) {
        if (!f.required) continue;
        const val = row[f.key];
        const empty =
          val === undefined ||
          val === null ||
          (typeof val === 'string' && val.trim() === '') ||
          (Array.isArray(val) && val.length === 0);
        if (empty) {
          const prefix = sets.length > 1 ? `#${i + 1} ` : '';
          return isZh
            ? `${prefix}请填写必填项「${f.label || f.key}」`
            : `${prefix}Required field "${f.label || f.key}" cannot be empty`;
        }
      }
    }
    return null;
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (busy || !workflow) return;
    const setsToRun = runMode === 'batch' ? inputSets : inputSets.slice(0, 1);
    const err = validateSets(setsToRun);
    if (err) {
      setErrorMsg(err);
      return;
    }
    setErrorMsg('');
    try {
      if (runMode === 'batch' && setsToRun.length > 1) {
        await onLaunchBatch(setsToRun);
      } else {
        const single = setsToRun[0] ?? {};
        const derivedHosts = extractHostIdsFromInputs(fields, single, defaultHostIds);
        await onLaunchSingle(single, derivedHosts);
      }
      onOpenChange(false);
    } catch (ex) {
      setErrorMsg(ex instanceof Error ? ex.message : String(ex));
    }
  };

  const renderFieldControl = (setIdx: number, f: WorkflowInputField, row: Record<string, unknown>) => {
    const val = row[f.key];
    const fieldLabel = localizeWorkflowText(f.label || f.key, locale);
    const fieldPlaceholder = f.placeholder ? localizeWorkflowText(f.placeholder, locale) : undefined;
    const tid = `launch-field-${setIdx}-${f.key}`;

    switch (f.type) {
      case 'host': {
        const strVal = typeof val === 'string' ? val : '';
        const selectedHost = hosts.find((h) => h.id === strVal);
        return (
          <Select
            value={strVal || EMPTY_SELECT_SENTINEL}
            onValueChange={(v) => {
              if (v !== null) updateSetField(setIdx, f.key, v === EMPTY_SELECT_SENTINEL ? '' : v);
            }}
          >
            <SelectTrigger aria-label={fieldLabel} data-testid={tid}>
              <SelectValue>
                {selectedHost ? `${selectedHost.name} (${selectedHost.host})` : strVal || t('workflow.launch.selectHostPlaceholder')}
              </SelectValue>
            </SelectTrigger>
            <SelectPopup>
              <SelectItem value={EMPTY_SELECT_SENTINEL}>
                {t('workflow.launch.selectHostPlaceholder')}
              </SelectItem>
              {hosts.map((h) => (
                <SelectItem key={h.id} value={h.id}>
                  {h.name} ({h.host})
                </SelectItem>
              ))}
            </SelectPopup>
          </Select>
        );
      }

      case 'hosts': {
        const selectedList = Array.isArray(val) ? (val as string[]) : [];
        const toggle = (hid: string) => {
          const next = selectedList.includes(hid)
            ? selectedList.filter((x) => x !== hid)
            : [...selectedList, hid];
          updateSetField(setIdx, f.key, next);
        };
        return (
          <div className="flex flex-col gap-1.5" data-testid={tid}>
            <div className="flex flex-wrap items-center gap-1.5">
              {hosts.length === 0 ? (
                <span className="text-[11.5px] text-[var(--rh-text-muted)]">
                  {t('workflow.launch.noHostsAvailable')}
                </span>
              ) : (
                hosts.map((h) => {
                  const active = selectedList.includes(h.id);
                  return (
                    <Button
                      key={h.id}
                      type="button"
                      size="xs"
                      variant={active ? 'primary' : 'outline'}
                      data-testid={`launch-host-chip-${setIdx}-${h.id}`}
                      onClick={() => toggle(h.id)}
                    >
                      {h.name}
                    </Button>
                  );
                })
              )}
            </div>
            {hosts.length > 1 && (
              <div className="flex items-center gap-2 text-[11px]">
                <button
                  type="button"
                  className="cursor-pointer text-[var(--rh-primary)] hover:underline"
                  onClick={() => updateSetField(setIdx, f.key, hosts.map((h) => h.id))}
                >
                  {t('workflow.launch.selectAllHosts')}
                </button>
                <button
                  type="button"
                  className="cursor-pointer text-[var(--rh-text-muted)] hover:underline"
                  onClick={() => updateSetField(setIdx, f.key, [])}
                >
                  {t('workflow.launch.clearHosts')}
                </button>
              </div>
            )}
          </div>
        );
      }

      case 'select': {
        const opts = f.options ?? [];
        const strVal = typeof val === 'string' ? val : opts[0]?.value ?? '';
        const matched = opts.find((o) => o.value === strVal);
        return (
          <Select
            value={strVal || EMPTY_SELECT_SENTINEL}
            onValueChange={(v) => {
              if (v !== null) updateSetField(setIdx, f.key, v === EMPTY_SELECT_SENTINEL ? '' : v);
            }}
          >
            <SelectTrigger aria-label={fieldLabel} data-testid={tid}>
              <SelectValue>
                {matched?.label ? localizeWorkflowText(matched.label, locale) : strVal || '-'}
              </SelectValue>
            </SelectTrigger>
            <SelectPopup>
              {opts.map((o) => (
                <SelectItem key={o.value} value={o.value}>
                  {localizeWorkflowText(o.label, locale)}
                </SelectItem>
              ))}
            </SelectPopup>
          </Select>
        );
      }

      case 'number':
        return (
          <Input
            type="number"
            aria-label={fieldLabel}
            data-testid={tid}
            className="mono"
            placeholder={fieldPlaceholder}
            value={val === undefined || val === null ? '' : String(val)}
            onChange={(e) => {
              const raw = e.target.value;
              updateSetField(setIdx, f.key, raw === '' ? '' : Number(raw));
            }}
          />
        );

      case 'boolean':
        return (
          <div className="flex items-center justify-between py-0.5">
            <span className="text-[11.5px] text-[var(--rh-text-muted)]">
              {fieldPlaceholder || fieldLabel}
            </span>
            <Switch
              checked={Boolean(val)}
              aria-label={fieldLabel}
              data-testid={tid}
              onCheckedChange={(checked) => updateSetField(setIdx, f.key, checked)}
            />
          </div>
        );

      case 'textarea':
        return (
          <Textarea
            aria-label={fieldLabel}
            data-testid={tid}
            placeholder={fieldPlaceholder}
            rows={3}
            value={val === undefined || val === null ? '' : String(val)}
            onChange={(e) => updateSetField(setIdx, f.key, e.target.value)}
          />
        );

      case 'secret':
        return (
          <Input
            aria-label={fieldLabel}
            data-testid={tid}
            className="mono"
            placeholder={fieldPlaceholder}
            value={val === undefined || val === null ? '' : String(val)}
            onChange={(e) => updateSetField(setIdx, f.key, e.target.value)}
          />
        );

      default:
        return (
          <Input
            aria-label={fieldLabel}
            data-testid={tid}
            placeholder={fieldPlaceholder}
            value={val === undefined || val === null ? '' : String(val)}
            onChange={(e) => updateSetField(setIdx, f.key, e.target.value)}
          />
        );
    }
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!busy) onOpenChange(nextOpen);
      }}
    >
      <DialogPopup
        showCloseButton={!busy}
        closeLabel={t('core.agent.drawer.close')}
        className="flex max-h-[84vh] w-[540px] max-w-[94vw] flex-col"
        data-testid="workflow-launch-modal"
      >
        <DialogHeader>
          <DialogTitle className="pr-7">
            {t('workflow.launch.title')}
            {workflow ? ` · ${localizeWorkflowName(workflow, locale)}` : ''}
          </DialogTitle>
          <DialogDescription>{t('workflow.launch.subtitle')}</DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void handleSubmit(e)} className="flex min-h-0 flex-1 flex-col">
          {/* Single vs Multi-Set Batch Run Switcher */}
          <div className="flex items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-4 py-2.5">
            <div className="flex items-center gap-1.5">
              <Button
                type="button"
                size="xs"
                variant={runMode === 'single' ? 'primary' : 'outline'}
                data-testid="launch-mode-single"
                onClick={() => setRunMode('single')}
              >
                <PlayIcon className="h-3 w-3" />
                {t('workflow.launch.modeSingle')}
              </Button>
              <Button
                type="button"
                size="xs"
                variant={runMode === 'batch' ? 'primary' : 'outline'}
                data-testid="launch-mode-batch"
                onClick={() => {
                  setRunMode('batch');
                  if (inputSets.length < 2) {
                    addBatchSet();
                  }
                }}
              >
                <LayersIcon className="h-3 w-3" />
                {t('workflow.launch.modeBatch')}
              </Button>
            </div>
            {runMode === 'batch' && (
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="launch-add-batch-set"
                onClick={addBatchSet}
              >
                <PlusIcon className="h-3 w-3" />
                {t('workflow.launch.addSet')}
              </Button>
            )}
          </div>

          <ScrollArea className="min-h-0 flex-1 px-4 py-3">
            <div className="flex flex-col gap-3">
              {errorMsg && (
                <Alert variant="danger" data-testid="launch-error-alert">
                  {errorMsg}
                </Alert>
              )}

              {(runMode === 'batch' ? inputSets : inputSets.slice(0, 1)).map((row, setIdx) => (
                <div
                  key={setIdx}
                  data-testid={`launch-input-set-${setIdx}`}
                  className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3"
                >
                  {runMode === 'batch' && (
                    <div className="flex items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] pb-1.5">
                      <Badge variant="primary" className="mono">
                        #{setIdx + 1}
                      </Badge>
                      <div className="flex items-center gap-1">
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          aria-label={t('workflow.launch.duplicateSet')}
                          onClick={() => duplicateBatchSet(setIdx)}
                        >
                          <CopyIcon className="h-3 w-3" />
                        </Button>
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          disabled={inputSets.length <= 1}
                          aria-label={t('workflow.launch.removeSet')}
                          onClick={() => removeBatchSet(setIdx)}
                        >
                          <Trash2Icon className="h-3 w-3" />
                        </Button>
                      </div>
                    </div>
                  )}

                  {fields.map((f) => (
                    <div key={f.key} className="flex flex-col gap-1">
                      <div className="flex items-center gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                        <span>{localizeWorkflowText(f.label || f.key, locale)}</span>
                        {f.required && (
                          <span className="text-[var(--rh-danger)]" aria-hidden="true">
                            *
                          </span>
                        )}
                      </div>
                      {renderFieldControl(setIdx, f, row)}
                    </div>
                  ))}
                </div>
              ))}
            </div>
          </ScrollArea>

          <DialogFooter className="border-t border-[var(--rh-border-subtle)] px-4 py-3">
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => onOpenChange(false)}
            >
              {t('workflow.delete.cancelBtn')}
            </Button>
            <Button
              type="submit"
              size="sm"
              variant="primary"
              disabled={busy}
              data-testid="launch-submit-btn"
            >
              {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <PlayIcon className="h-3.5 w-3.5" />}
              {runMode === 'batch' && inputSets.length > 1
                ? `${t('workflow.launch.startBatchBtn')} (${inputSets.length})`
                : t('workflow.launch.startSingleBtn')}
            </Button>
          </DialogFooter>
        </form>
      </DialogPopup>
    </Dialog>
  );
}
