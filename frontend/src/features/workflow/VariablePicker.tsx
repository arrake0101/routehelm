import { BracesIcon, LayersIcon, SearchIcon, SparklesIcon } from 'lucide-react';
import type * as React from 'react';
import { useMemo, useState } from 'react';
import {
  Badge,
  Button,
  Input,
  Popover,
  PopoverPopup,
  PopoverTrigger,
  ScrollArea,
} from '@/components/ui';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import {
  ATOMIC_BLOCKS,
  NODE_OUTPUT_HINTS,
  collectUpstreamNodes,
  isCustomNode,
  type AtomicNodeType,
  type CustomNodeDef,
  type WorkflowDefinition,
  type WorkflowInputField,
} from '@/lib/workflow-types';
import { isZhLocale, localizeNodeTitle, localizeWorkflowText } from './workflowLocalization';

export interface VariableCandidate {
  token: string;
  label: string;
  group: 'inputs' | 'item' | 'steps';
  sourceLabel: string;
}

export interface VariablePickerProps {
  locale: string;
  workflow: WorkflowDefinition;
  currentNodeId: string;
  customNodes?: CustomNodeDef[];
  onInsert: (token: string) => void;
  disabled?: boolean;
  testId?: string;
}

/** Insert a `{{...}}` expression at the active selection of an input/textarea and preserve cursor position. */
export function insertVariableAtCursor(
  el: HTMLInputElement | HTMLTextAreaElement | null,
  currentValue: string,
  token: string,
  onChange: (next: string) => void,
): void {
  if (!el) {
    onChange(`${currentValue}${token}`);
    return;
  }
  const start = typeof el.selectionStart === 'number' ? el.selectionStart : currentValue.length;
  const end = typeof el.selectionEnd === 'number' ? el.selectionEnd : start;
  const next = `${currentValue.slice(0, start)}${token}${currentValue.slice(end)}`;
  onChange(next);
  const caret = start + token.length;
  if (typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function') {
    window.requestAnimationFrame(() => {
      try {
        el.focus();
        el.setSelectionRange(caret, caret);
      } catch {
        // ignore detached element
      }
    });
  }
}

function collectInputFields(workflow: WorkflowDefinition): WorkflowInputField[] {
  const byKey = new Map<string, WorkflowInputField>();
  const addFields = (fields?: WorkflowInputField[]) => {
    if (!Array.isArray(fields)) return;
    for (const f of fields) {
      if (f?.key && !byKey.has(f.key)) {
        byKey.set(f.key, f);
      }
    }
  };
  addFields(workflow.inputsSchema);
  for (const n of workflow.nodes) {
    if (n.type === 'trigger.form' && Array.isArray(n.config?.inputsSchema)) {
      addFields(n.config.inputsSchema as WorkflowInputField[]);
    }
  }
  return Array.from(byKey.values());
}

export function VariablePicker({
  locale,
  workflow,
  currentNodeId,
  customNodes = [],
  onInsert,
  disabled,
  testId,
}: VariablePickerProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');

  const candidates = useMemo<VariableCandidate[]>(() => {
    const out: VariableCandidate[] = [];
    const currentNode = workflow.nodes.find((n) => n.id === currentNodeId) ?? null;
    const isTemplateDerived = Boolean(workflow.templateId || workflow.isOfficial);
    const blockByType = new Map(ATOMIC_BLOCKS.map((b) => [b.type, b]));
    const customById = new Map(customNodes.map((c) => [c.id, c]));

    const resolveNodeDisplayTitle = (node: WorkflowDefinition['nodes'][number]): string => {
      if (isCustomNode(node)) {
        const cid =
          node.customNodeId ||
          (typeof node.config?.customNodeId === 'string' ? node.config.customNodeId : '');
        const customDef = cid ? customById.get(cid) : undefined;
        const localized = localizeNodeTitle(node, locale, null, isTemplateDerived);
        if (!isZh && customDef?.nameEn && (hasCjk(localized) || node.label === customDef.name)) {
          return customDef.nameEn;
        }
        if (isZh && customDef?.name && node.label === customDef.nameEn) {
          return customDef.name;
        }
        return localized;
      }
      return localizeNodeTitle(node, locale, blockByType.get(node.type) ?? null, isTemplateDerived);
    };

    // 1. Launch inputs (inputs.*)
    const fields = collectInputFields(workflow);
    if (fields.length > 0) {
      for (const f of fields) {
        const labelEn = (f as WorkflowInputField & { labelEn?: string }).labelEn;
        const localizedLabel = !isZh && labelEn
          ? labelEn
          : localizeWorkflowText(f.label || f.key, locale);
        out.push({
          token: `{{inputs.${f.key}}}`,
          label: !isZh && hasCjk(localizedLabel) ? f.key : localizedLabel,
          group: 'inputs',
          sourceLabel: t('workflow.var.groupInputs'),
        });
      }
    } else {
      out.push(
        {
          token: '{{inputs.targetHostId}}',
          label: isZh ? '目标主机 ID' : 'Target Host ID',
          group: 'inputs',
          sourceLabel: t('workflow.var.groupInputs'),
        },
        {
          token: '{{inputs.hostIds}}',
          label: isZh ? '目标主机列表' : 'Target Host IDs',
          group: 'inputs',
          sourceLabel: t('workflow.var.groupInputs'),
        },
      );
    }

    // 2. Batch item variables (item.*) when node sits inside a logic.batch group
    const parentNode = currentNode?.parentId
      ? workflow.nodes.find((n) => n.id === currentNode.parentId)
      : null;
    if (parentNode?.type === 'logic.batch') {
      const parentTitle = resolveNodeDisplayTitle(parentNode);
      out.push(
        {
          token: '{{item.hostId}}',
          label: isZh ? '当前批次主机 ID' : 'Current batch item host ID',
          group: 'item',
          sourceLabel: parentTitle,
        },
        {
          token: '{{item.value}}',
          label: isZh ? '当前批次项值' : 'Current batch item value',
          group: 'item',
          sourceLabel: parentTitle,
        },
        {
          token: '{{item.index}}',
          label: isZh ? '当前批次序号 (0 起)' : 'Current batch index (0-based)',
          group: 'item',
          sourceLabel: parentTitle,
        },
      );
    }

    // 3. Upstream ancestor outputs (steps.<id>.output.*)
    const upstream = collectUpstreamNodes(workflow, currentNodeId);
    for (const up of upstream) {
      const upTitle = resolveNodeDisplayTitle(up);
      if (isCustomNode(up)) {
        const cid =
          up.customNodeId ||
          (typeof up.config?.customNodeId === 'string' ? up.config.customNodeId : '');
        const customDef = cid ? customById.get(cid) : undefined;
        const declared = customDef?.outputs ?? [];
        if (declared.length > 0) {
          for (const spec of declared) {
            if (!spec.key) continue;
            const localizedOut = isZh
              ? spec.label || spec.key
              : spec.labelEn || localizeWorkflowText(spec.label || spec.key, locale);
            const friendlyLabel = !isZh && hasCjk(localizedOut) ? spec.key : localizedOut;
            out.push({
              token: `{{steps.${up.id}.output.${spec.key}}}`,
              label: friendlyLabel,
              group: 'steps',
              sourceLabel: upTitle,
            });
          }
          continue;
        }
      }

      const hints = NODE_OUTPUT_HINTS[up.type as AtomicNodeType] ?? [
        { key: 'stdout', labelZh: '输出文本', labelEn: 'Output text' },
        { key: 'exitCode', labelZh: '退出码', labelEn: 'Exit code' },
      ];
      for (const h of hints) {
        out.push({
          token: `{{steps.${up.id}.output.${h.key}}}`,
          label: isZh ? h.labelZh : h.labelEn,
          group: 'steps',
          sourceLabel: upTitle,
        });
      }
    }
    return out;
  }, [workflow, currentNodeId, customNodes, locale, isZh]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return candidates;
    return candidates.filter(
      (c) =>
        c.token.toLowerCase().includes(q) ||
        c.label.toLowerCase().includes(q) ||
        c.sourceLabel.toLowerCase().includes(q),
    );
  }, [candidates, query]);

  const grouped = useMemo(() => {
    return {
      inputs: filtered.filter((c) => c.group === 'inputs'),
      item: filtered.filter((c) => c.group === 'item'),
      steps: filtered.filter((c) => c.group === 'steps'),
    };
  }, [filtered]);

  const pick = (token: string) => {
    onInsert(token);
    setOpen(false);
    setQuery('');
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            type="button"
            size="xs"
            variant="ghost"
            disabled={disabled}
            aria-label={t('workflow.var.insertBtn')}
            data-testid={testId || 'variable-picker-trigger'}
            className="h-6 gap-1 px-1.5 text-[11px] text-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]"
          >
            <BracesIcon className="h-3 w-3" />
            <span>{t('workflow.var.insertBtn')}</span>
          </Button>
        }
      />
      {open && (
        <PopoverPopup
          side="bottom"
          align="end"
          className="w-[310px] p-0"
          data-testid="variable-picker-popover"
        >
          <div className="flex items-center gap-1.5 border-b border-[var(--rh-border-subtle)] px-2.5 py-2">
            <SearchIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
            <Input
              aria-label={t('workflow.var.searchPlaceholder')}
              data-testid="variable-picker-search"
              placeholder={t('workflow.var.searchPlaceholder')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              className="h-6 border-0 bg-transparent px-0 text-[11.5px] shadow-none focus-visible:ring-0"
            />
          </div>
          <ScrollArea className="max-h-[260px] p-2">
            {filtered.length === 0 ? (
              <div
                className="py-5 text-center text-[11.5px] text-[var(--rh-text-muted)]"
                data-testid="variable-picker-empty"
              >
                {t('workflow.var.empty')}
              </div>
            ) : (
              <div className="flex flex-col gap-2.5">
                {grouped.inputs.length > 0 && (
                  <div className="flex flex-col gap-1">
                    <div className="flex items-center gap-1 px-1 text-[10.5px] font-semibold text-[var(--rh-text-muted)]">
                      <SparklesIcon className="h-3 w-3" />
                      <span>{t('workflow.var.groupInputs')}</span>
                    </div>
                    {grouped.inputs.map((c) => (
                      <button
                        key={c.token}
                        type="button"
                        data-testid={`var-option-${c.token}`}
                        onClick={() => pick(c.token)}
                        className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2 py-1 text-left transition-colors hover:bg-[var(--rh-bg-subtle)]"
                      >
                        <span className="min-w-0 truncate text-[11.5px] text-[var(--rh-text-primary)]">
                          {c.label}
                        </span>
                        <span className="mono shrink-0 text-[10.5px] text-[var(--rh-primary)]">
                          {stripCjkInMono(c.token)}
                        </span>
                      </button>
                    ))}
                  </div>
                )}

                {grouped.item.length > 0 && (
                  <div className="flex flex-col gap-1">
                    <div className="flex items-center gap-1 px-1 text-[10.5px] font-semibold text-[var(--rh-text-muted)]">
                      <LayersIcon className="h-3 w-3" />
                      <span>{t('workflow.var.groupBatchItem')}</span>
                    </div>
                    {grouped.item.map((c) => (
                      <button
                        key={c.token}
                        type="button"
                        data-testid={`var-option-${c.token}`}
                        onClick={() => pick(c.token)}
                        className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2 py-1 text-left transition-colors hover:bg-[var(--rh-bg-subtle)]"
                      >
                        <span className="min-w-0 truncate text-[11.5px] text-[var(--rh-text-primary)]">
                          {c.label}
                        </span>
                        <span className="mono shrink-0 text-[10.5px] text-[var(--rh-warning)]">
                          {stripCjkInMono(c.token)}
                        </span>
                      </button>
                    ))}
                  </div>
                )}

                {grouped.steps.length > 0 && (
                  <div className="flex flex-col gap-1">
                    <div className="flex items-center gap-1 px-1 text-[10.5px] font-semibold text-[var(--rh-text-muted)]">
                      <BracesIcon className="h-3 w-3" />
                      <span>{t('workflow.var.groupUpstream')}</span>
                    </div>
                    {grouped.steps.map((c) => (
                      <button
                        key={c.token}
                        type="button"
                        data-testid={`var-option-${c.token}`}
                        onClick={() => pick(c.token)}
                        className="flex w-full cursor-pointer flex-col gap-0.5 rounded-[var(--rh-radius-sm)] px-2 py-1 text-left transition-colors hover:bg-[var(--rh-bg-subtle)]"
                      >
                        <div className="flex items-center justify-between gap-1.5">
                          <span className="min-w-0 truncate text-[11.5px] text-[var(--rh-text-primary)]">
                            {c.label}
                          </span>
                          <Badge variant="neutral" className="max-w-[110px] shrink-0 truncate text-[10px]">
                            {c.sourceLabel}
                          </Badge>
                        </div>
                        <span className="mono truncate text-[10.5px] text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(c.token)}
                        </span>
                      </button>
                    ))}
                  </div>
                )}
              </div>
            )}
          </ScrollArea>
        </PopoverPopup>
      )}
    </Popover>
  );
}
