import { KeyRoundIcon, RefreshCwIcon } from 'lucide-react';
import type * as React from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Progress,
} from '@/components/ui';
import type { HostFacts, HostRecord, ProbeSnapshot } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface HostOverviewTabProps {
  host: HostRecord;
  locale: string;
  probing: boolean;
  onProbe: () => void;
  onManageVault: () => void;
}

function parseJsonSafe<T>(raw: string, fallback: T): T {
  try {
    if (!raw || raw === '{}') return fallback;
    return JSON.parse(raw) as T;
  } catch {
    return fallback;
  }
}

export function HostOverviewTab({
  host,
  locale,
  probing,
  onProbe,
  onManageVault,
}: HostOverviewTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  const snap = parseJsonSafe<Partial<ProbeSnapshot>>(host.probeJson, {});
  const factsFallback = parseJsonSafe<Partial<HostFacts>>(host.factsJson, {});
  const facts: Partial<HostFacts> = snap.facts?.os ? snap.facts : factsFallback;

  const hasFacts = Boolean(facts.os || facts.kernel || (facts.cpuCores && facts.cpuCores > 0));
  const hasNetwork = Boolean(snap.network && (snap.network.samples > 0 || snap.network.reachable));
  const isUnprobed =
    !snap.probedAt &&
    !hasFacts &&
    host.status !== 'online' &&
    host.status !== 'offline' &&
    host.status !== 'auth_failed' &&
    host.status !== 'error';

  const fraudScore = snap.fraud?.score ?? -1;
  const fraudBadge =
    fraudScore < 0
      ? { variant: 'neutral' as const, label: t('host.overview.fraudUnknown') }
      : fraudScore < 30
        ? { variant: 'success' as const, label: t('host.overview.fraudLow') }
        : fraudScore <= 70
          ? { variant: 'warning' as const, label: t('host.overview.fraudMedium') }
          : { variant: 'danger' as const, label: t('host.overview.fraudHigh') };

  const statusBadge =
    host.status === 'online'
      ? { variant: 'success' as const, label: t('host.overview.statusOnline') }
      : host.status === 'offline'
        ? { variant: 'danger' as const, label: t('host.overview.statusOffline') }
        : isUnprobed || host.status === 'pending' || host.status === 'unprobed' || host.status === 'unknown'
          ? { variant: 'neutral' as const, label: t('host.overview.statusNotProbed') }
          : { variant: 'warning' as const, label: t('host.overview.statusError') };

  const bwTotal = host.monthlyBwGb || facts.monthlyBwGb || 0;
  const bwUsed = host.usedBwGb || facts.usedBwGb || 0;
  const bwPct = bwTotal > 0 ? Math.round((bwUsed / bwTotal) * 100) : 0;
  const bwProgressValue = Math.min(100, bwPct);
  const bwVariant = bwPct >= 90 ? 'danger' : bwPct >= 75 ? 'warning' : 'default';

  const networkModeLabel = (mode: string | undefined): string => {
    const key = `host.overview.netMode.${mode || 'public_ip'}`;
    const resolved = t(key);
    return resolved === key ? mode || '--' : resolved;
  };

  const unlockStatusLabel = (status: string | undefined): string => {
    if (status === 'Unlocked') return t('host.overview.unlockUnlocked');
    if (status === 'Blocked') return t('host.overview.unlockBlocked');
    return t('host.overview.unlockUnknown');
  };

  const unlockList = snap.unlock ?? [];

  return (
    <div className="flex flex-col gap-3 p-3.5" data-testid="host-overview-tab">
      {snap.stale && (
        <Alert variant="warning" data-testid="host-probe-stale-alert">
          {t('host.overview.probeStale')}
          {snap.error ? ` (${snap.error})` : ''}
        </Alert>
      )}

      <div className="rh-grid-3">
        <Card>
          <CardHeader className="flex-nowrap items-center justify-between gap-1.5 border-b-0 pb-1">
            <CardTitle className="min-w-0 truncate text-[12px] font-medium text-[var(--rh-text-secondary)]">
              {t('host.overview.fraudScore')}
            </CardTitle>
            <Badge variant={fraudBadge.variant} className="shrink-0">
              {fraudBadge.label}
            </Badge>
          </CardHeader>
          <CardContent className="flex items-baseline justify-between gap-2 pt-1">
            <span className="mono whitespace-nowrap text-[18px] font-semibold tracking-tight text-[var(--rh-text-primary)]">
              {fraudScore >= 0 ? `${fraudScore} / 100` : '-- / 100'}
            </span>
            <span className="mono truncate text-[11px] text-[var(--rh-text-muted)]">Scamalytics</span>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="flex-nowrap items-center justify-between gap-1.5 border-b-0 pb-1">
            <CardTitle className="min-w-0 truncate text-[12px] font-medium text-[var(--rh-text-secondary)]">
              {t('host.overview.rttLoss')}
            </CardTitle>
            <Badge variant={statusBadge.variant} className="shrink-0">
              {statusBadge.label}
            </Badge>
          </CardHeader>
          <CardContent className="flex items-baseline justify-between gap-2 pt-1">
            <span className="mono whitespace-nowrap text-[18px] font-semibold tracking-tight text-[var(--rh-text-primary)]">
              {host.lastRttMs >= 0 ? `${host.lastRttMs}ms` : '--'}
            </span>
            <span className="whitespace-nowrap text-[11.5px] text-[var(--rh-text-muted)]">
              {hasNetwork
                ? t('host.overview.lossPct', { pct: (snap.network?.lossPct ?? 0).toFixed(1) })
                : '--'}
            </span>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="flex-nowrap items-center justify-between gap-1.5 border-b-0 pb-1">
            <CardTitle className="min-w-0 truncate text-[12px] font-medium text-[var(--rh-text-secondary)]">
              {t('host.overview.bwLoad')}
            </CardTitle>
            <span className="mono shrink-0 whitespace-nowrap text-[11px] text-[var(--rh-text-muted)]">
              {hasFacts ? `CPU ${Math.round(facts.cpuUsagePct ?? 0)}%` : 'CPU --'}
            </span>
          </CardHeader>
          <CardContent className="flex flex-col gap-1.5 pt-1">
            <div className="flex items-center justify-between text-[12px]">
              <span className="mono font-medium text-[var(--rh-text-primary)]">
                {bwUsed.toFixed(0)} / {bwTotal > 0 ? bwTotal.toFixed(0) : '--'} GB
              </span>
              <span
                data-testid="host-bw-pct"
                className={`mono text-[11px] ${
                  bwPct > 100
                    ? 'font-semibold text-[var(--rh-danger)]'
                    : bwPct >= 90
                      ? 'text-[var(--rh-danger)]'
                      : bwPct >= 75
                        ? 'text-[var(--rh-warning)]'
                        : 'text-[var(--rh-text-muted)]'
                }`}
              >
                {bwPct}%
              </span>
            </div>
            <Progress value={bwProgressValue} variant={bwVariant} aria-label={t('host.overview.bwLoad')} />
            <span
              data-testid="host-bw-since-boot-note"
              className="text-[10.5px] leading-tight text-[var(--rh-text-muted)]"
            >
              {t('host.overview.bwSinceBoot')}
            </span>
          </CardContent>
        </Card>
      </div>

      <div className="rh-grid-2">
        <Card>
          <CardHeader className="flex-nowrap items-center justify-between gap-2">
            <CardTitle className="min-w-0 truncate">{t('host.overview.factsTitle')}</CardTitle>
            <Button
              size="xs"
              variant="outline"
              disabled={probing}
              className="shrink-0 whitespace-nowrap"
              aria-label={t('host.header.refreshProbe')}
              onClick={onProbe}
            >
              <RefreshCwIcon className={`h-3 w-3 ${probing ? 'animate-spin' : ''}`} />
              <span>{t('host.header.refreshProbe')}</span>
            </Button>
          </CardHeader>
          <CardContent className="flex flex-col gap-2 text-[12px]">
            {(() => {
              const virtOsText = hasFacts
                ? stripCjkInMono(`${(facts.virt || 'unknown').toUpperCase()} · ${facts.os || 'Unknown Linux'}`)
                : '--';
              const cpuRamText =
                hasFacts && (facts.cpuCores || facts.ramTotalMb)
                  ? stripCjkInMono(
                      `${facts.cpuCores || '--'} vCPU · ${facts.ramUsedMb || 0}/${facts.ramTotalMb || 0} MB`,
                    )
                  : '--';
              const kernelBbrText = hasFacts
                ? stripCjkInMono(
                    `${facts.kernel || 'unknown'} · ${facts.bbrStatus || 'unknown'} (${facts.privilegeCmd || 'root'})`,
                  )
                : '--';
              const netDisplay = host.portRange
                ? stripCjkInMono(host.portRange)
                : networkModeLabel(host.networkMode);
              const expireDisplay = host.expireDate ? stripCjkInMono(host.expireDate) : '--';
              const vendorFullTitle = `${host.provider || 'VPS'} · ${expireDisplay} · ${netDisplay}`;
              return (
                <>
                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.overview.virtOs')}</span>
                    <span
                      title={virtOsText}
                      className="mono truncate text-right font-medium text-[var(--rh-text-primary)]"
                    >
                      {virtOsText}
                    </span>
                  </div>
                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.overview.cpuRam')}</span>
                    <span
                      title={cpuRamText}
                      className="mono truncate text-right text-[var(--rh-text-secondary)]"
                    >
                      {cpuRamText}
                    </span>
                  </div>
                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.overview.kernelBbr')}</span>
                    <span
                      title={kernelBbrText}
                      className="mono truncate text-right text-[var(--rh-text-secondary)]"
                    >
                      {kernelBbrText}
                    </span>
                  </div>
                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.overview.expireVendor')}</span>
                    <span
                      title={vendorFullTitle}
                      className="truncate text-right text-[var(--rh-text-secondary)]"
                    >
                      <span>{host.provider || 'VPS'}</span>
                      {' · '}
                      <span className="mono">{expireDisplay}</span>
                      {' · '}
                      {host.portRange ? (
                        <span className="mono">{netDisplay}</span>
                      ) : (
                        <span>{netDisplay}</span>
                      )}
                    </span>
                  </div>
                </>
              );
            })()}
            <div className="mt-0.5 flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] pt-2.5">
              <div className="flex min-w-0 items-center gap-1.5">
                <KeyRoundIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                {host.credRef ? (
                  <span className="mono truncate text-[11.5px] text-[var(--rh-text-secondary)]">
                    {stripCjkInMono(host.credRef)}
                  </span>
                ) : (
                  <span className="truncate text-[11.5px] text-[var(--rh-text-muted)]">
                    {t('host.overview.unbound')}
                  </span>
                )}
              </div>
              <Button
                size="xs"
                variant="ghost"
                aria-label={t('host.overview.manageVault')}
                onClick={onManageVault}
              >
                {t('host.overview.manageVault')}
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="flex-nowrap items-center justify-between gap-2">
            <CardTitle className="min-w-0 truncate">{t('host.overview.unlockTitle')}</CardTitle>
            <Badge variant="primary" className="shrink-0">
              {t('host.overview.unlockTested', { count: unlockList.length })}
            </Badge>
          </CardHeader>
          <CardContent className="grid grid-cols-2 gap-1.5">
            {['ChatGPT', 'Claude', 'Gemini', 'Netflix', 'YouTube', 'Disney+'].map((svc) => {
              const found = unlockList.find((u) => u.service === svc);
              const unlocked = found?.status === 'Unlocked';
              const blocked = found?.status === 'Blocked';
              const statusDisplay = found
                ? `${unlockStatusLabel(found.status)}${found.region ? `:${found.region}` : ''}`
                : unlockStatusLabel(undefined);
              return (
                <div
                  key={svc}
                  className="flex min-w-0 items-center justify-between gap-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-2 py-1.5"
                >
                  <span className="shrink-0 text-[11.5px] font-medium text-[var(--rh-text-primary)]">{svc}</span>
                  <Badge
                    variant={unlocked ? 'success' : blocked ? 'danger' : 'neutral'}
                    className="shrink-0 px-1.5 py-0 text-[10px]"
                  >
                    {statusDisplay}
                  </Badge>
                </div>
              );
            })}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
