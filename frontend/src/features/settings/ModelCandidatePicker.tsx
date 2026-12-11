import { CheckIcon, SearchIcon } from 'lucide-react';
import type * as React from 'react';
import { useMemo, useState } from 'react';
import { Alert, Badge, Button, Input } from '@/components/ui';
import { translate, stripCjkInMono } from '@/lib/i18n';

/**
 * Detected-model picker.
 *
 * The probe result is treated as *candidates*, never as configuration applied
 * behind the user's back:
 *
 * - every configured model starts checked, so confirming keeps what the user
 *   already had;
 * - models the endpoint did not report are still listed (marked "unlisted") and
 *   stay checked by default, because a provider may serve a model its listing
 *   omits;
 * - confirming with nothing checked is refused — an empty model list silently
 *   changes runtime routing, so it must be an explicit, separate action.
 *
 * This mirrors how DeepSeek Harness handles the same flow and avoids the failure
 * mode where a probe against a partially-broken gateway wipes a working config.
 */
export interface ModelCandidatePickerProps {
  /** Model ids returned by the probe. */
  detected: string[];
  /** Model ids already configured on the provider. */
  configured: string[];
  locale: string;
  busy?: boolean;
  onConfirm: (next: string[]) => void;
  onCancel: () => void;
}

export function ModelCandidatePicker({
  detected,
  configured,
  locale,
  busy = false,
  onConfirm,
  onCancel,
}: ModelCandidatePickerProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [filter, setFilter] = useState('');

  // Union: detected first (in endpoint order), then configured models the
  // endpoint did not list, so existing entries are never dropped by a probe.
  const allCandidates = useMemo(() => {
    const seen = new Set<string>();
    const out: Array<{ id: string; listed: boolean }> = [];
    for (const id of detected) {
      const clean = id.trim();
      if (!clean || seen.has(clean)) continue;
      seen.add(clean);
      out.push({ id: clean, listed: true });
    }
    for (const id of configured) {
      const clean = id.trim();
      if (!clean || seen.has(clean)) continue;
      seen.add(clean);
      out.push({ id: clean, listed: false });
    }
    return out;
  }, [detected, configured]);

  const [checked, setChecked] = useState<Set<string>>(() => {
    const initial = new Set<string>();
    const configuredSet = new Set(configured.map((m) => m.trim()).filter(Boolean));
    for (const c of allCandidates) {
      // Keep everything already configured; add detected models that are new.
      if (!c.listed || configuredSet.size === 0 || configuredSet.has(c.id)) {
        initial.add(c.id);
      }
    }
    return initial;
  });

  const [refusal, setRefusal] = useState('');

  const visible = useMemo(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return allCandidates;
    return allCandidates.filter((c) => c.id.toLowerCase().includes(q));
  }, [allCandidates, filter]);

  const toggle = (id: string) => {
    setRefusal('');
    setChecked((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const confirm = () => {
    if (checked.size === 0) {
      setRefusal(t('core.agent.settings.probePickerEmptyRefusal'));
      return;
    }
    // Emit in candidate order so the user's reordering intent is preserved.
    onConfirm(allCandidates.filter((c) => checked.has(c.id)).map((c) => c.id));
  };

  return (
    <div
      className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-2.5"
      data-testid="model-candidate-picker"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
          {t('core.agent.settings.probePickerTitle', { count: String(allCandidates.length) })}
        </span>
        <Input
          value={filter}
          aria-label={t('core.agent.settings.probePickerFilter')}
          placeholder={t('core.agent.settings.probePickerFilter')}
          data-testid="model-candidate-filter"
          onChange={(e) => setFilter(e.target.value)}
          className="h-7 w-full max-w-[200px] text-[11.5px]"
        />
      </div>

      <div
        className="flex max-h-[220px] flex-col gap-0.5 overflow-y-auto"
        data-testid="model-candidate-list"
      >
        {visible.length === 0 ? (
          <div className="py-3 text-center text-[11.5px] text-[var(--rh-text-muted)]">
            {t('core.agent.settings.probePickerNoMatch')}
          </div>
        ) : (
          visible.map((c) => {
            const isChecked = checked.has(c.id);
            return (
              <button
                key={c.id}
                type="button"
                role="checkbox"
                aria-checked={isChecked}
                data-testid={`model-candidate-${c.id}`}
                data-checked={isChecked ? 'true' : 'false'}
                onClick={() => toggle(c.id)}
                className={`flex cursor-pointer items-center gap-2 rounded-[var(--rh-radius-sm)] px-1.5 py-1 text-left transition-colors ${
                  isChecked ? 'bg-[var(--rh-primary-soft)]' : 'hover:bg-[var(--rh-bg-muted)]'
                }`}
              >
                <span
                  className={`flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-[3px] border ${
                    isChecked
                      ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary)] text-white'
                      : 'border-[var(--rh-border-default)]'
                  }`}
                  aria-hidden="true"
                >
                  {isChecked && <CheckIcon className="h-2.5 w-2.5" />}
                </span>
                <span className="mono min-w-0 flex-1 truncate text-[11.5px] text-[var(--rh-text-primary)]">
                  {stripCjkInMono(c.id)}
                </span>
                {!c.listed && (
                  <Badge variant="neutral" className="shrink-0 text-[10px]">
                    {t('core.agent.settings.probePickerUnlisted')}
                  </Badge>
                )}
              </button>
            );
          })
        )}
      </div>

      {refusal && (
        <Alert variant="danger" data-testid="model-candidate-refusal">
          {refusal}
        </Alert>
      )}

      <div className="flex flex-wrap items-center gap-1.5">
        <Button
          size="xs"
          variant="ghost"
          data-testid="model-candidate-select-all"
          onClick={() => {
            setRefusal('');
            setChecked(new Set(allCandidates.map((c) => c.id)));
          }}
        >
          {t('core.agent.settings.probeModelsPickAll')}
        </Button>
        <Button
          size="xs"
          variant="ghost"
          data-testid="model-candidate-clear"
          onClick={() => {
            setRefusal('');
            setChecked(new Set());
          }}
        >
          {t('core.agent.settings.probeModelsClear')}
        </Button>
        <span className="text-[10.5px] text-[var(--rh-text-muted)]" data-testid="model-candidate-count">
          {t('core.agent.settings.probeModelsSelected', {
            count: String(checked.size),
            total: String(allCandidates.length),
          })}
        </span>
        <div className="ml-auto flex items-center gap-1.5">
          <Button size="xs" variant="outline" disabled={busy} data-testid="model-candidate-cancel" onClick={onCancel}>
            {t('host.add.cancel')}
          </Button>
          <Button size="xs" variant="primary" disabled={busy} data-testid="model-candidate-confirm" onClick={confirm}>
            <SearchIcon className="h-3 w-3" />
            {t('core.agent.settings.probePickerApply')}
          </Button>
        </div>
      </div>
    </div>
  );
}
