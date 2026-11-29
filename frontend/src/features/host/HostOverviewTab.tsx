import { CopyIcon, KeyRoundIcon, RefreshCwIcon, ShieldCheckIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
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
import {
  HostsApi,
  type HostFacts,
  type HostRecord,
  type ProbeSnapshot,
  type RefundEvidence,
} from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface HostOverviewTabProps {
  host: HostRecord;
  locale: string;
  refundTicketLocale: string;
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
  refundTicketLocale,
  probing,
  onProbe,
  onManageVault,
}: HostOverviewTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [evidence, setEvidence] = useState<RefundEvidence | null>(null);
  const [previewLocale, setPreviewLocale] = useState<string>(refundTicketLocale || 'en-US');
  const [copiedMsg, setCopiedMsg] = useState('');

  useEffect(() => {
    setPreviewLocale(refundTicketLocale || 'en-US');
  }, [refundTicketLocale]);

  useEffect(() => {
    let cancelled = false;
    void HostsApi.refundEvidence(host.id, previewLocale, '')
      .then((ev) => {
        if (!cancelled) setEvidence(ev);
      })
      .catch(() => {
        if (!cancelled) setEvidence(null);
      });
    return () => {
      cancelled = true;
    };
  }, [host.id, host.zeroWrite, host.mutatingOps, host.probeJson, previewLocale]);

  const snap = parseJsonSafe<Partial<ProbeSnapshot>>(host.probeJson, {});
  const factsFallback = parseJsonSafe<Partial<HostFacts>>(host.factsJson, {});
  const facts: Partial<HostFacts> = snap.facts?.os ? snap.facts : factsFallback;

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
        : { variant: 'warning' as const, label: t('host.overview.statusError') };

  const bwTotal = host.monthlyBwGb || facts.monthlyBwGb || 0;
  const bwUsed = host.usedBwGb || facts.usedBwGb || 0;
  const bwPct = bwTotal > 0 ? Math.min(100, Math.round((bwUsed / bwTotal) * 100)) : 0;
  const bwVariant = bwPct >= 90 ? 'danger' : bwPct >= 75 ? 'warning' : 'default';

  const unlockList = snap.unlock ?? [];
  const zeroWrite = host.zeroWrite && host.mutatingOps === 0;

  const handleCopy = async (loc: string) => {
    setPreviewLocale(loc);
    const ev = await HostsApi.refundEvidence(host.id, loc, '');
    setEvidence(ev);
    try {
      await navigator.clipboard?.writeText(ev.plainText);
    } catch {
      // clipboard API may be unavailable in headless tests
    }
    setCopiedMsg(`${t('host.overview.copied')} (${loc})`);
    setTimeout(() => setCopiedMsg(''), 2500);
  };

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
          <CardHeader className="border-b-0 pb-1">
            <CardTitle className="text-[12px] font-medium text-[var(--rh-text-secondary)]">
              {t('host.overview.fraudScore')}
            </CardTitle>
            <Badge variant={fraudBadge.variant}>{fraudBadge.label}</Badge>
          </CardHeader>
          <CardContent className="flex items-baseline justify-between gap-2 pt-1">
            <span className="mono whitespace-nowrap text-[18px] font-semibold tracking-tight text-[var(--rh-text-primary)]">
              {fraudScore >= 0 ? `${fraudScore} / 100` : '-- / 100'}
            </span>
            <span className="mono truncate text-[11px] text-[var(--rh-text-muted)]">Scamalytics</span>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="border-b-0 pb-1">
            <CardTitle className="text-[12px] font-medium text-[var(--rh-text-secondary)]">
              {t('host.overview.rttLoss')}
            </CardTitle>
            <Badge variant={statusBadge.variant}>{statusBadge.label}</Badge>
          </CardHeader>
          <CardContent className="flex items-baseline justify-between gap-2 pt-1">
            <span className="mono whitespace-nowrap text-[18px] font-semibold tracking-tight text-[var(--rh-text-primary)]">
              {host.lastRttMs >= 0 ? `${host.lastRttMs}ms` : '--'}
            </span>
            <span className="mono whitespace-nowrap text-[11.5px] text-[var(--rh-text-muted)]">
              {(snap.network?.lossPct ?? 0).toFixed(1)}% loss
            </span>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="border-b-0 pb-1">
            <CardTitle className="text-[12px] font-medium text-[var(--rh-text-secondary)]">
              {t('host.overview.bwLoad')}
            </CardTitle>
            <span className="mono text-[11px] text-[var(--rh-text-muted)]">
              CPU {Math.round(facts.cpuUsagePct ?? 0)}%
            </span>
          </CardHeader>
          <CardContent className="flex flex-col gap-2 pt-1">
            <div className="flex items-center justify-between text-[12px]">
              <span className="mono font-medium text-[var(--rh-text-primary)]">
                {bwUsed.toFixed(0)} / {bwTotal > 0 ? bwTotal.toFixed(0) : '--'} GB
              </span>
              <span className="mono text-[11px] text-[var(--rh-text-muted)]">{bwPct}%</span>
            </div>
            <Progress value={bwPct} variant={bwVariant} aria-label={t('host.overview.bwLoad')} />
          </CardContent>
        </Card>
      </div>

      <div className="rh-grid-2">
        <Card>
          <CardHeader>
            <CardTitle>{t('host.overview.factsTitle')}</CardTitle>
            <Button
              size="xs"
              variant="outline"
              disabled={probing}
              aria-label={t('host.header.refreshProbe')}
              onClick={onProbe}
            >
              <RefreshCwIcon className={`h-3 w-3 ${probing ? 'animate-spin' : ''}`} />
              <span>{t('host.header.refreshProbe')}</span>
            </Button>
          </CardHeader>
          <CardContent className="flex flex-col gap-2 text-[12px]">
            {(() => {
              const virtOsText = `${(facts.virt || 'unknown').toUpperCase()} · ${facts.os || 'Unknown Linux'}`;
              const cpuRamText = `${facts.cpuCores || 1} vCPU · ${facts.ramUsedMb || 0}/${facts.ramTotalMb || 0} MB`;
              const kernelBbrText = `${facts.kernel || 'unknown'} · ${facts.bbrStatus || 'unknown'} (${facts.privilegeCmd || 'root'})`;
              const vendorMetaText = `${host.expireDate || '--'} · ${host.portRange || host.networkMode}`;
              const vendorFullTitle = `${host.provider || 'VPS'} · ${vendorMetaText}`;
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
                      <span className="mono">{vendorMetaText}</span>
                    </span>
                  </div>
                </>
              );
            })()}
            <div className="mt-0.5 flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] pt-2.5">
              <div className="flex min-w-0 items-center gap-1.5">
                <KeyRoundIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                <span className="mono truncate text-[11.5px] text-[var(--rh-text-secondary)]">{host.credRef || 'unbound'}</span>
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
          <CardHeader>
            <CardTitle>{t('host.overview.unlockTitle')}</CardTitle>
            <Badge variant="primary">
              {t('host.overview.unlockTested', { count: unlockList.length })}
            </Badge>
          </CardHeader>
          <CardContent className="grid grid-cols-2 gap-1.5">
            {['ChatGPT', 'Claude', 'Gemini', 'Netflix', 'YouTube', 'Disney+'].map((svc) => {
              const found = unlockList.find((u) => u.service === svc);
              const unlocked = found?.status === 'Unlocked';
              const blocked = found?.status === 'Blocked';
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
                    {found ? `${found.status}${found.region ? `:${found.region}` : ''}` : 'Unknown'}
                  </Badge>
                </div>
              );
            })}
          </CardContent>
        </Card>
      </div>

      <div
        className={
          zeroWrite
            ? 'flex flex-col gap-2.5 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] border-l-[3px] border-l-[var(--rh-success)] bg-[var(--rh-bg-surface)] p-3 shadow-[var(--rh-shadow-card)]'
            : 'rh-hitl-card'
        }
        data-testid="refund-evidence-card"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <ShieldCheckIcon
              className={`h-4 w-4 ${zeroWrite ? 'text-[var(--rh-success)]' : 'text-[var(--rh-danger)]'}`}
            />
            <span className="text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
              {t('host.overview.refundTitle')}
            </span>
            <Badge
              variant={zeroWrite ? 'success' : 'danger'}
              data-testid="zero-write-status-badge"
            >
              {zeroWrite ? t('host.overview.zeroWriteClean') : t('host.overview.zeroWriteMutated')}
            </Badge>
            <Badge variant="neutral" className="mono">
              {previewLocale}
            </Badge>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {copiedMsg && (
              <span className="text-[11px] font-medium text-[var(--rh-success)]">{copiedMsg}</span>
            )}
            <Button
              size="xs"
              variant="outline"
              aria-label={t('host.overview.copyZh')}
              data-testid="copy-zh-refund-btn"
              onClick={() => void handleCopy('zh-CN')}
            >
              <CopyIcon className="h-3 w-3" />
              <span>{t('host.overview.copyZh')}</span>
            </Button>
            <Button
              size="xs"
              variant="primary"
              aria-label={t('host.overview.copyEn')}
              data-testid="copy-en-refund-btn"
              onClick={() => void handleCopy('en-US')}
            >
              <CopyIcon className="h-3 w-3" />
              <span>{t('host.overview.copyEn')}</span>
            </Button>
          </div>
        </div>

        {evidence &&
          (evidence.isPureAscii ? (
            <div className="rh-term" data-testid="refund-evidence-pre">
              <pre>{stripCjkInMono(evidence.plainText)}</pre>
            </div>
          ) : (
            <div
              className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2.5 text-[12px] whitespace-pre-wrap text-[var(--rh-text-primary)]"
              data-testid="refund-evidence-prose"
            >
              {evidence.plainText}
            </div>
          ))}
      </div>
    </div>
  );
}
