import type * as React from 'react';
import { translate } from '@/lib/i18n';
import type { SubscriptionQrMode, SubscriptionQrOption } from './subscriptionQrHelper';

export interface SubscriptionQrModeSwitcherProps {
  locale: string;
  options: SubscriptionQrOption[];
  activeMode: SubscriptionQrMode;
  onSelect: (mode: SubscriptionQrMode) => void;
  testIdPrefix: string;
  className?: string;
}

export function SubscriptionQrModeSwitcher({
  locale,
  options,
  activeMode,
  onSelect,
  testIdPrefix,
  className = '',
}: SubscriptionQrModeSwitcherProps): React.ReactElement | null {
  if (options.length <= 1) return null;

  return (
    <div
      role="group"
      aria-label={translate(locale, 'sub.publish.qrModeGroupAria')}
      data-testid={`${testIdPrefix}-switcher`}
      className={`grid grid-cols-2 gap-1 ${className}`.trim()}
    >
      {options.map((opt) => {
        const active = opt.mode === activeMode;
        return (
          <button
            key={opt.mode}
            type="button"
            aria-pressed={active}
            data-testid={`${testIdPrefix}-${opt.mode}`}
            onClick={() => onSelect(opt.mode)}
            className={`inline-flex cursor-pointer items-center justify-center truncate rounded-full border px-1.5 py-0.5 text-[10.5px] leading-tight font-medium transition-colors ${
              active
                ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-muted)] hover:border-[var(--rh-border-default)] hover:text-[var(--rh-text-primary)]'
            }`}
          >
            {translate(locale, opt.labelKey)}
          </button>
        );
      })}
    </div>
  );
}
