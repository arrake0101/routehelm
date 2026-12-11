import { ArrowDownIcon, ArrowUpIcon, GripVerticalIcon, PlusIcon, Trash2Icon } from 'lucide-react';
import type * as React from 'react';
import { Button, Input } from '@/components/ui';
import { translate, stripCjkInMono } from '@/lib/i18n';

/**
 * Model list as editable rows instead of a comma-separated string.
 *
 * Order is meaningful at runtime: `resolveModelForCandidate` falls back to the
 * first non-empty entry, so reordering is an actual behaviour change and gets
 * explicit controls rather than being implied by string position.
 *
 * Row identity is the array index — renaming a model is editing in place, which
 * keeps the input focused while typing (a keyed-by-value list would remount the
 * input on every keystroke).
 */
export interface ModelRowsEditorProps {
  models: string[];
  onChange: (next: string[]) => void;
  locale: string;
  disabled?: boolean;
  /** Test id prefix so multiple editors can coexist on one page. */
  testIdPrefix?: string;
}

export function ModelRowsEditor({
  models,
  onChange,
  locale,
  disabled = false,
  testIdPrefix = 'model-rows',
}: ModelRowsEditorProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  // Render at least one empty row so the section is never a dead blank box.
  const rows = models.length > 0 ? models : [''];

  const replaceAt = (index: number, value: string) => {
    const next = [...rows];
    next[index] = value;
    onChange(next);
  };

  const move = (index: number, delta: -1 | 1) => {
    const target = index + delta;
    if (target < 0 || target >= rows.length) return;
    const next = [...rows];
    [next[index], next[target]] = [next[target], next[index]];
    onChange(next);
  };

  return (
    <div className="flex flex-col gap-1.5" data-testid={testIdPrefix}>
      <div className="flex items-center justify-between gap-2">
        <span className="text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
          {t('core.agent.settings.providerModelsLabel')}
        </span>
        <span className="text-[10.5px] text-[var(--rh-text-muted)]">
          {t('core.agent.settings.modelRowsOrderHint')}
        </span>
      </div>

      <div className="flex flex-col gap-1">
        {rows.map((model, index) => (
          <div
            key={index}
            className="flex items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-1.5 py-1"
            data-testid={`${testIdPrefix}-row-${index}`}
          >
            <GripVerticalIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" aria-hidden="true" />
            <Input
              value={model}
              disabled={disabled}
              aria-label={`${t('core.agent.settings.providerModelsLabel')} ${index + 1}`}
              placeholder={t('core.agent.settings.modelRowsPlaceholder')}
              data-testid={`${testIdPrefix}-input-${index}`}
              onChange={(e) => replaceAt(index, e.target.value)}
              className="mono h-7 flex-1 text-[11.5px]"
            />
            <Button
              size="xs"
              variant="ghost"
              disabled={disabled || index === 0}
              aria-label={t('core.agent.settings.modelRowsMoveUp')}
              data-testid={`${testIdPrefix}-up-${index}`}
              onClick={() => move(index, -1)}
            >
              <ArrowUpIcon className="h-3 w-3" />
            </Button>
            <Button
              size="xs"
              variant="ghost"
              disabled={disabled || index === rows.length - 1}
              aria-label={t('core.agent.settings.modelRowsMoveDown')}
              data-testid={`${testIdPrefix}-down-${index}`}
              onClick={() => move(index, 1)}
            >
              <ArrowDownIcon className="h-3 w-3" />
            </Button>
            <Button
              size="xs"
              variant="ghost"
              disabled={disabled || (rows.length === 1 && model.trim() === '')}
              aria-label={t('core.agent.settings.modelRowsRemove')}
              data-testid={`${testIdPrefix}-remove-${index}`}
              onClick={() => {
                const next = rows.filter((_, i) => i !== index);
                onChange(next.length > 0 ? next : ['']);
              }}
            >
              <Trash2Icon className="h-3 w-3 text-[var(--rh-danger)]" />
            </Button>
          </div>
        ))}
      </div>

      <div className="flex items-center gap-1.5">
        <Button
          size="xs"
          variant="outline"
          disabled={disabled}
          data-testid={`${testIdPrefix}-add`}
          onClick={() => onChange([...rows, ''])}
        >
          <PlusIcon className="h-3 w-3" />
          {t('core.agent.settings.modelRowsAdd')}
        </Button>
        <span className="mono text-[10.5px] text-[var(--rh-text-muted)]" data-testid={`${testIdPrefix}-count`}>
          {stripCjkInMono(String(rows.filter((m) => m.trim() !== '').length))}
        </span>
      </div>
    </div>
  );
}
