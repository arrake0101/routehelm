import { ShieldAlertIcon, ShieldCheckIcon, ShieldOffIcon } from 'lucide-react';
import type * as React from 'react';
import { memo } from 'react';
import {
  formatCompactSpeedAscii,
  safeMonoAscii,
  tFallback,
  type ProxyRuntimeStatus,
} from '@/lib/proxy-types';

export interface TitlebarProxyChipProps {
  status: ProxyRuntimeStatus | null | undefined;
  locale: string;
  onClick?: () => void;
}

function TitlebarProxyChipImpl({
  status,
  locale,
  onClick,
}: TitlebarProxyChipProps): React.ReactElement {
  const t = (key: string, zh: string, en: string) => tFallback(locale, key, zh, en);

  const running = Boolean(status?.running);
  const sysProxy = Boolean(status?.systemProxyEnabled);
  const hasError = status?.state === 'error' || Boolean(status?.lastError);
  const port = status?.mixedPort || 7897;
  const totalRate = (status?.upRateBps ?? 0) + (status?.downRateBps ?? 0);
  const speedText = formatCompactSpeedAscii(totalRate);

  const label = !running
    ? hasError
      ? t('proxy.chip.error', '代理异常', 'Proxy Error')
      : t('proxy.chip.stopped', '代理已停止', 'Proxy Stopped')
    : sysProxy
      ? t('proxy.chip.sysProxy', '系统代理', 'Sys Proxy')
      : t('proxy.chip.running', '本机代理', 'Local Proxy');

  const tooltip = running
    ? `${label} :${port} (${status?.mode ?? 'rule'}) | ${speedText}`
    : label;

  const toneCls = hasError && !running
    ? 'border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] text-[var(--rh-danger)]'
    : running && sysProxy
      ? 'border-[var(--rh-success-border)] bg-[var(--rh-success-soft)] text-[var(--rh-success)]'
      : running
        ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
        : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]';

  return (
    <button
      type="button"
      onClick={onClick}
      title={tooltip}
      aria-label={tooltip}
      data-testid="titlebar-proxy-chip"
      data-proxy-state={running ? (sysProxy ? 'sysproxy' : 'running') : hasError ? 'error' : 'stopped'}
      className={`inline-flex h-[22px] max-w-[260px] shrink-0 cursor-pointer items-center gap-1.5 rounded-full border px-1.5 text-[11px] leading-none font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] sm:px-2 ${toneCls}`}
    >
      {hasError && !running ? (
        <ShieldAlertIcon className="h-3 w-3 shrink-0" />
      ) : running ? (
        <ShieldCheckIcon className="h-3 w-3 shrink-0" />
      ) : (
        <ShieldOffIcon className="h-3 w-3 shrink-0 opacity-75" />
      )}
      <span className="rh-btn-text-hide shrink-0 whitespace-nowrap">{label}</span>
      {running && (
        <span
          className="rh-btn-text-hide mono shrink-0 text-[10.5px] whitespace-nowrap"
          data-testid="titlebar-proxy-chip-metrics"
        >
          {safeMonoAscii(`:${port} | ${speedText}`)}
        </span>
      )}
    </button>
  );
}

export const TitlebarProxyChip = memo(TitlebarProxyChipImpl);
TitlebarProxyChip.displayName = 'TitlebarProxyChip';
