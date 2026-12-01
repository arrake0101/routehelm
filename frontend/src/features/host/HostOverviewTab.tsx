import {
  ActivityIcon,
  AlertTriangleIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  ExternalLinkIcon,
  GaugeIcon,
  GlobeIcon,
  KeyRoundIcon,
  Loader2,
  NetworkIcon,
  RadioIcon,
  RefreshCwIcon,
  RocketIcon,
  SettingsIcon,
  ShieldCheckIcon,
} from 'lucide-react';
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
import type {
  HostFacts,
  HostRecord,
  IPQualityResult,
  IPQualityRiskSource,
  PhysicalDirectResult,
  ProbeSnapshot,
  UnlockStatus,
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import {
  DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  formatBps,
  formatUptimeShort,
  type HostTelemetryFrame,
  type ProbeHubStatus,
} from '@/lib/probe-types';
import { normalizeSshRouteMode } from './SshRoutePolicySection';
import { TelemetrySparkline } from './TelemetrySparkline';

export interface HostOverviewTabProps {
  host: HostRecord;
  locale: string;
  probing: boolean;
  auditing?: boolean;
  probingDirect?: boolean;
  telemetry?: HostTelemetryFrame | null;
  probeHubStatus?: ProbeHubStatus | null;
  monthlyQuotaWarnPct?: number;
  onProbe: () => void;
  onRunReadOnlyAudit?: () => void;
  onProbeDirect?: () => void;
  onLaunchFiveStepProvision?: (host: HostRecord) => void;
  onManageVault: () => void;
  onOpenProbeHubSettings?: () => void;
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
  auditing = false,
  probingDirect = false,
  telemetry = null,
  probeHubStatus = null,
  monthlyQuotaWarnPct = DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  onProbe,
  onRunReadOnlyAudit,
  onProbeDirect,
  onLaunchFiveStepProvision,
  onManageVault,
  onOpenProbeHubSettings,
}: HostOverviewTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  const snap = parseJsonSafe<Partial<ProbeSnapshot>>(host.probeJson, {});
  const factsFallback = parseJsonSafe<Partial<HostFacts>>(host.factsJson, {});
  const facts: Partial<HostFacts> = snap.hostfacts?.os
    ? snap.hostfacts
    : snap.facts?.os
      ? snap.facts
      : factsFallback;
  const direct: Partial<PhysicalDirectResult> | undefined = snap.directProbe;
  const ipq: Partial<IPQualityResult> | undefined = snap.ipQuality;
  const speedtest = snap.speedtest;

  const hasFacts = Boolean(facts.os || facts.kernel || (facts.cpuCores && facts.cpuCores > 0));
  const hasNetwork = Boolean(snap.network && (snap.network.samples > 0 || snap.network.reachable));
  const hasDirect = Boolean(
    direct &&
      (direct.probedAt ||
        direct.physicalNicName ||
        direct.physicalDirectReachable ||
        direct.physicalDirectError),
  );
  const isUnprobed =
    !snap.probedAt &&
    !hasFacts &&
    host.status !== 'online' &&
    host.status !== 'offline' &&
    host.status !== 'auth_failed' &&
    host.status !== 'error';

  const statusBadge =
    host.status === 'online'
      ? { variant: 'success' as const, label: t('host.overview.statusOnline') }
      : host.status === 'offline'
        ? { variant: 'danger' as const, label: t('host.overview.statusOffline') }
        : isUnprobed || host.status === 'pending' || host.status === 'unprobed' || host.status === 'unknown'
          ? { variant: 'neutral' as const, label: t('host.overview.statusNotProbed') }
          : { variant: 'warning' as const, label: t('host.overview.statusError') };

  const directBadge = !hasDirect
    ? { variant: 'neutral' as const, label: t('host.overview.statusNotProbed') }
    : direct?.physicalDirectReachable
      ? { variant: 'success' as const, label: t('host.direct.reachable') }
      : { variant: 'danger' as const, label: t('host.direct.unreachable') };

  const sshRouteMode = normalizeSshRouteMode(host.sshRouteMode);
  const sshRouteShortLabel = t(`host.route.badge.${sshRouteMode}`);

  const bwTotal = host.monthlyBwGb || facts.monthlyBwGb || 0;
  const telemetryMonthBytes = telemetry
    ? Math.max(0, (telemetry.monthRxBytes || 0) + (telemetry.monthTxBytes || 0))
    : 0;
  const telemetryMonthGb = telemetryMonthBytes > 0 ? telemetryMonthBytes / (1024 * 1024 * 1024) : 0;
  const bwUsed = telemetryMonthGb > 0 ? telemetryMonthGb : host.usedBwGb || facts.usedBwGb || 0;
  const bwPct = bwTotal > 0 ? Math.round((bwUsed / bwTotal) * 100) : 0;
  const bwProgressValue = Math.min(100, bwPct);
  const quotaWarnThreshold = Math.min(100, Math.max(50, monthlyQuotaWarnPct || DEFAULT_MONTHLY_QUOTA_WARN_PCT));
  const isQuotaWarn = bwTotal > 0 && bwPct >= quotaWarnThreshold;
  const bwVariant =
    isQuotaWarn || bwPct >= 90 ? 'danger' : bwPct >= 75 ? 'warning' : 'default';
  const liveCpuPct = telemetry?.online ? telemetry.cpuPct : hasFacts ? facts.cpuUsagePct : undefined;

  const networkModeLabel = (mode: string | undefined): string => {
    const key = `host.overview.netMode.${mode || 'public_ip'}`;
    const resolved = t(key);
    return resolved === key ? mode || '--' : resolved;
  };

  const unlockStatusLabel = (status: string | undefined): string => {
    const norm = (status || '').toLowerCase();
    if (norm === 'unlocked' || norm === 'yes' || norm === 'pass') {
      return t('host.overview.unlockUnlocked');
    }
    if (norm === 'blocked' || norm === 'no' || norm === 'fail') {
      return t('host.overview.unlockBlocked');
    }
    return t('host.overview.unlockUnknown');
  };

  const riskBadgeFor = (score?: number, riskLevel?: string, degraded?: boolean) => {
    if (degraded || score === undefined || score < 0) {
      return { variant: 'neutral' as const, label: t('host.ipq.degraded') };
    }
    const lvl = (riskLevel || '').toLowerCase();
    if (lvl === 'high' || score > 70) return { variant: 'danger' as const, label: t('host.overview.fraudHigh') };
    if (lvl === 'medium' || score >= 30) {
      return { variant: 'warning' as const, label: t('host.overview.fraudMedium') };
    }
    return { variant: 'success' as const, label: t('host.overview.fraudLow') };
  };

  // Merge IPQuality multi-source risk list with legacy Scamalytics fallback
  const riskSources: IPQualityRiskSource[] = (() => {
    if (Array.isArray(ipq?.riskSources) && ipq.riskSources.length > 0) {
      return ipq.riskSources;
    }
    if (snap.fraud && (snap.fraud.score >= 0 || snap.fraud.error)) {
      return [
        {
          provider: snap.fraud.provider || 'Scamalytics',
          score: snap.fraud.score,
          riskLevel: snap.fraud.riskLevel,
          degraded: Boolean(snap.fraud.error) || snap.fraud.score < 0,
          error: snap.fraud.error,
        },
      ];
    }
    return [];
  })();

  const unlockList: UnlockStatus[] =
    Array.isArray(ipq?.unlock) && ipq.unlock.length > 0 ? ipq.unlock : (snap.unlock ?? []);
  const canonicalServices = ['ChatGPT', 'Claude', 'Gemini', 'Netflix', 'YouTube', 'Disney+'];
  const extraServices = unlockList
    .map((u) => u.service)
    .filter((s) => s && !canonicalServices.includes(s));
  const displayedServices = [...canonicalServices, ...extraServices];

  const publicV4 = facts.publicIPv4 || ipq?.ipv4 || facts.publicIp || '';
  const publicV6 = facts.publicIPv6 || ipq?.ipv6 || '';
  const isNat = Boolean(facts.isNatEgress || host.networkMode === 'nat');
  const dnsServers = Array.isArray(facts.dnsServers) ? facts.dnsServers : [];

  const ipTypeLabel = (usage?: string): string => {
    const norm = (usage || '').toLowerCase();
    if (norm === 'residential') return t('host.ipq.typeResidential');
    if (norm === 'isp') return t('host.ipq.typeIsp');
    if (norm === 'datacenter' || norm === 'hosting') return t('host.ipq.typeDatacenter');
    return usage || '--';
  };

  const resolvedIsNative: boolean | undefined =
    typeof ipq?.isNative === 'boolean'
      ? ipq.isNative
      : ipq?.ipType === 'native'
        ? true
        : ipq?.ipType === 'broadcast'
          ? false
          : undefined;
  const resolvedUsageType: string | undefined =
    ipq?.usageType && ipq.usageType !== 'unknown'
      ? ipq.usageType
      : ipq?.ipType && !['native', 'broadcast', 'unknown'].includes(ipq.ipType.toLowerCase())
        ? ipq.ipType
        : undefined;

  return (
    <div className="flex flex-col gap-3 p-3.5" data-testid="host-overview-tab">
      {snap.stale && (
        <Alert variant="warning" data-testid="host-probe-stale-alert">
          {t('host.overview.probeStale')}
          {snap.error ? ` (${snap.error})` : ''}
        </Alert>
      )}

      {/* Wave 17 Quick Pipeline Action Bar (①② Read-Only Audit & ①->⑤ 5-Step Provisioning) */}
      {(onRunReadOnlyAudit || onLaunchFiveStepProvision) && (
        <div
          className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 px-3 py-2"
          data-testid="host-pipeline-actions-bar"
        >
          <div className="flex min-w-0 items-center gap-2 text-[12px] text-[var(--rh-text-secondary)]">
            <ActivityIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
            <span className="truncate font-medium text-[var(--rh-text-primary)]">
              {t('host.pipeline.barTitle')}
            </span>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-1.5">
            {onRunReadOnlyAudit && (
              <Button
                size="xs"
                variant="outline"
                disabled={auditing || probing}
                aria-label={t('host.pipeline.readOnlyAuditBtn')}
                data-testid="host-readonly-audit-btn"
                onClick={onRunReadOnlyAudit}
              >
                {auditing ? (
                  <Loader2 className="h-3 w-3 animate-spin" />
                ) : (
                  <ShieldCheckIcon className="h-3 w-3" />
                )}
                <span>{t('host.pipeline.readOnlyAuditBtn')}</span>
              </Button>
            )}
            {onLaunchFiveStepProvision && (
              <Button
                size="xs"
                variant="primary"
                aria-label={t('host.pipeline.fiveStepBtn')}
                data-testid="host-launch-five-step-btn"
                onClick={() => onLaunchFiveStepProvision(host)}
              >
                <RocketIcon className="h-3 w-3" />
                <span>{t('host.pipeline.fiveStepBtn')}</span>
              </Button>
            )}
          </div>
        </div>
      )}

      {/* Row 1: Physical Direct NIC Probe | SSH Management Channel | Bandwidth & Load */}
      <div className="rh-grid-3">
        <Card data-testid="host-physical-direct-card">
          <CardHeader className="flex-nowrap items-center justify-between gap-1.5 border-b-0 pb-1">
            <CardTitle className="flex min-w-0 items-center gap-1 truncate text-[12px] font-medium text-[var(--rh-text-secondary)]">
              <NetworkIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
              <span className="truncate">{t('host.direct.cardTitle')}</span>
            </CardTitle>
            <div className="flex shrink-0 items-center gap-1">
              <Badge variant={directBadge.variant} data-testid="host-direct-status-badge">
                {directBadge.label}
              </Badge>
              {onProbeDirect && (
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={probingDirect}
                  aria-label={t('host.direct.refreshBtn')}
                  data-testid="host-probe-direct-btn"
                  className="h-5 w-5"
                  onClick={onProbeDirect}
                >
                  <RefreshCwIcon className={`h-3 w-3 ${probingDirect ? 'animate-spin' : ''}`} />
                </Button>
              )}
            </div>
          </CardHeader>
          <CardContent className="flex flex-col gap-1 pt-1">
            <div className="flex items-baseline justify-between gap-2">
              <span
                className="mono whitespace-nowrap text-[18px] font-semibold tracking-tight text-[var(--rh-text-primary)]"
                data-testid="host-direct-rtt"
              >
                {hasDirect && direct?.physicalDirectReachable && (direct.physicalDirectRttMs ?? -1) >= 0
                  ? `${direct.physicalDirectRttMs}ms`
                  : '--'}
              </span>
              <span
                className="flex min-w-0 items-center gap-1 truncate text-[10.5px] text-[var(--rh-text-muted)]"
                data-testid="host-direct-nic-proof"
                title={
                  direct?.physicalNicName
                    ? `${direct.physicalNicName}${direct.physicalLocalIp ? ` | ${direct.physicalLocalIp}` : ''}`
                    : undefined
                }
              >
                {direct?.physicalNicName ? (
                  <>
                    <span className={hasCjk(direct.physicalNicName) ? 'truncate' : 'mono truncate'}>
                      {hasCjk(direct.physicalNicName)
                        ? direct.physicalNicName
                        : stripCjkInMono(direct.physicalNicName)}
                    </span>
                    {direct.physicalLocalIp && (
                      <>
                        <span>|</span>
                        <span className="mono shrink-0">{stripCjkInMono(direct.physicalLocalIp)}</span>
                      </>
                    )}
                  </>
                ) : (
                  <span>{t('host.direct.nicPending')}</span>
                )}
              </span>
            </div>
            {direct?.physicalDirectError && !direct.physicalDirectReachable ? (
              <span
                className="truncate text-[10.5px] text-[var(--rh-danger)]"
                title={direct.physicalDirectError}
                data-testid="host-direct-error"
              >
                {direct.physicalDirectError}
              </span>
            ) : (
              <span className="text-[10.5px] leading-tight text-[var(--rh-text-muted)]">
                {t('host.direct.tunSeparatedNote')}
              </span>
            )}
          </CardContent>
        </Card>

        <Card data-testid="host-ssh-mgmt-card">
          <CardHeader className="flex-nowrap items-center justify-between gap-1.5 border-b-0 pb-1">
            <CardTitle className="min-w-0 truncate text-[12px] font-medium text-[var(--rh-text-secondary)]">
              {t('host.overview.sshMgmtTitle')}
            </CardTitle>
            <Badge variant={statusBadge.variant} className="shrink-0">
              {statusBadge.label}
            </Badge>
          </CardHeader>
          <CardContent className="flex flex-col gap-1 pt-1">
            <div className="flex items-baseline justify-between gap-2">
              <span className="mono whitespace-nowrap text-[18px] font-semibold tracking-tight text-[var(--rh-text-primary)]">
                {host.lastRttMs >= 0 ? `${host.lastRttMs}ms` : '--'}
              </span>
              <span className="whitespace-nowrap text-[11.5px] text-[var(--rh-text-muted)]">
                {hasNetwork
                  ? t('host.overview.lossPct', { pct: (snap.network?.lossPct ?? 0).toFixed(1) })
                  : '--'}
              </span>
            </div>
            <div className="flex items-center justify-between gap-1.5">
              <Badge
                variant={sshRouteMode === 'system' ? 'neutral' : 'primary'}
                className="px-1.5 py-0 text-[10px]"
                data-testid="host-ssh-route-badge"
              >
                {sshRouteShortLabel}
              </Badge>
              {sshRouteMode === 'proxy' && host.sshProxyUrl && (
                <span className="mono truncate text-[10.5px] text-[var(--rh-text-muted)]">
                  {stripCjkInMono(host.sshProxyUrl)}
                </span>
              )}
              {sshRouteMode === 'direct_nic' && host.sshBindNic && (
                <span
                  className={`${hasCjk(host.sshBindNic) ? '' : 'mono '}truncate text-[10.5px] text-[var(--rh-text-muted)]`}
                >
                  {hasCjk(host.sshBindNic) ? host.sshBindNic : stripCjkInMono(host.sshBindNic)}
                </span>
              )}
            </div>
          </CardContent>
        </Card>

        <Card data-testid="host-bw-card">
          <CardHeader className="flex-nowrap items-center justify-between gap-1.5 border-b-0 pb-1">
            <CardTitle className="min-w-0 truncate text-[12px] font-medium text-[var(--rh-text-secondary)]">
              {t('host.overview.bwLoad')}
            </CardTitle>
            <div className="flex shrink-0 items-center gap-1.5">
              {isQuotaWarn && (
                <Badge
                  variant="danger"
                  className="px-1.5 py-0 text-[9.5px]"
                  data-testid="host-quota-warn-badge"
                >
                  {t('host.telemetry.quotaWarnBadge')}
                </Badge>
              )}
              <span className="mono shrink-0 whitespace-nowrap text-[11px] text-[var(--rh-text-muted)]">
                {typeof liveCpuPct === 'number' ? `CPU ${Math.round(liveCpuPct)}%` : 'CPU --'}
              </span>
            </div>
          </CardHeader>
          <CardContent className="flex flex-col gap-1.5 pt-1">
            <div className="flex items-center justify-between text-[12px]">
              <span className="mono font-medium text-[var(--rh-text-primary)]">
                {bwUsed.toFixed(0)} / {bwTotal > 0 ? bwTotal.toFixed(0) : '--'} GB
              </span>
              <span
                data-testid="host-bw-pct"
                className={`mono text-[11px] ${
                  bwPct > 100 || isQuotaWarn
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
              {telemetryMonthGb > 0
                ? t('host.telemetry.monthUsageLabel')
                : t('host.overview.bwSinceBoot')}
            </span>
          </CardContent>
        </Card>
      </div>

      {/* Wave 21 Real-Time Telemetry & 3-Carrier (CT/CU/CM) Latency Sparkline */}
      <Card data-testid="host-telemetry-card">
        <CardHeader className="flex-nowrap items-center justify-between gap-2 py-2">
          <div className="flex min-w-0 items-center gap-2">
            <CardTitle className="flex min-w-0 items-center gap-1.5 truncate text-[12px]">
              <RadioIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
              <span className="truncate">{t('host.telemetry.liveNetCardTitle')}</span>
            </CardTitle>
            <Badge
              variant={telemetry ? (telemetry.online ? 'success' : 'danger') : 'neutral'}
              className="shrink-0 gap-1 px-1.5 py-0 text-[10px]"
              data-testid="host-telemetry-status-badge"
            >
              {telemetry?.online && (
                <span
                  className="inline-block h-1.5 w-1.5 rounded-full bg-current animate-pulse motion-reduce:animate-none"
                  aria-hidden="true"
                />
              )}
              <span>
                {telemetry
                  ? telemetry.online
                    ? t('host.telemetry.liveBadge')
                    : t('host.telemetry.offlineBadge')
                  : t('host.telemetry.noDataTitle')}
              </span>
            </Badge>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-1.5">
            {telemetry?.agentVersion && (
              <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                {stripCjkInMono(telemetry.agentVersion)}
              </Badge>
            )}
            {onOpenProbeHubSettings && (
              <Button
                size="xs"
                variant="ghost"
                aria-label={t('host.telemetry.openHubSettingsBtn')}
                data-testid="host-open-probe-hub-btn"
                onClick={onOpenProbeHubSettings}
              >
                <SettingsIcon className="h-3 w-3" />
                <span>{t('host.telemetry.openHubSettingsBtn')}</span>
              </Button>
            )}
          </div>
        </CardHeader>
        <CardContent className="pt-1">
          {telemetry ? (
            <div className="grid grid-cols-1 gap-3 md:grid-cols-[minmax(0,220px)_minmax(0,1fr)]">
              <div className="flex flex-col justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 p-2.5 text-[11.5px]">
                <div className="flex items-center justify-between gap-2">
                  <span className="inline-flex items-center gap-1 text-[var(--rh-text-muted)]">
                    <ArrowDownIcon className="h-3 w-3 text-[var(--rh-success)]" />
                    <span>{t('host.telemetry.rxLabel')}</span>
                  </span>
                  <span
                    className="mono tabular-nums font-semibold text-[var(--rh-text-primary)]"
                    data-testid="host-telemetry-rx"
                  >
                    {formatBps(telemetry.netRxBps)}
                  </span>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <span className="inline-flex items-center gap-1 text-[var(--rh-text-muted)]">
                    <ArrowUpIcon className="h-3 w-3 text-[var(--rh-primary)]" />
                    <span>{t('host.telemetry.txLabel')}</span>
                  </span>
                  <span
                    className="mono tabular-nums font-semibold text-[var(--rh-text-primary)]"
                    data-testid="host-telemetry-tx"
                  >
                    {formatBps(telemetry.netTxBps)}
                  </span>
                </div>
                <div className="flex items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] pt-1.5 text-[10.5px]">
                  <span className="text-[var(--rh-text-muted)]">{t('host.telemetry.uptimeLabel')}</span>
                  <span className="mono tabular-nums text-[var(--rh-text-secondary)]" data-testid="host-telemetry-uptime">
                    {formatUptimeShort(telemetry.uptimeSec)}
                  </span>
                </div>
                <div className="flex items-center justify-between gap-2 text-[10.5px]">
                  <span className="text-[var(--rh-text-muted)]">{t('host.telemetry.lossLabel')}</span>
                  <span
                    className={`mono tabular-nums ${
                      telemetry.lossPct >= 5
                        ? 'font-semibold text-[var(--rh-danger)]'
                        : telemetry.lossPct > 0
                          ? 'text-[var(--rh-warning)]'
                          : 'text-[var(--rh-text-secondary)]'
                    }`}
                    data-testid="host-telemetry-loss"
                  >
                    {telemetry.lossPct.toFixed(1)}%
                  </span>
                </div>
                {probeHubStatus &&
                  (probeHubStatus.connectionState === 'disconnected' ||
                    probeHubStatus.connectionState === 'disabled') && (
                    <span
                      className="text-[10px] leading-tight text-[var(--rh-warning)]"
                      data-testid="host-telemetry-hub-hint"
                    >
                      {t('host.telemetry.hubDisconnectedHint')}
                    </span>
                  )}
              </div>

              <TelemetrySparkline
                points={telemetry.sparkline}
                carrierRttMs={telemetry.carrierRttMs}
                locale={locale}
                data-testid="host-telemetry-sparkline"
              />
            </div>
          ) : (
            <div
              className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-2 text-[11.5px] text-[var(--rh-text-muted)]"
              data-testid="host-telemetry-empty"
            >
              <span>{t('host.telemetry.noDataHint')}</span>
              {probeHubStatus &&
                (probeHubStatus.connectionState === 'disconnected' ||
                  probeHubStatus.connectionState === 'disabled') && (
                  <span className="text-[10.5px] text-[var(--rh-warning)]">
                    {t('host.telemetry.hubDisconnectedHint')}
                  </span>
                )}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Row 2: System & Container Profile | IPQuality Risk & Unlock Matrix */}
      <div className="rh-grid-2">
        <Card data-testid="host-facts-card">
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
            {facts.dnsWarning && (
              <Alert variant="warning" className="py-1.5 text-[11px]" data-testid="host-dns-warning">
                <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0" />
                <span className="min-w-0 flex-1">{facts.dnsWarning}</span>
              </Alert>
            )}

            {(() => {
              const virtTag = (facts.virt || 'unknown').toUpperCase();
              const svcMgr = facts.serviceManager || '';
              const virtOsText = hasFacts
                ? stripCjkInMono(`${virtTag} | ${facts.os || 'Unknown Linux'}`)
                : '--';
              const swapText =
                typeof facts.swapTotalMB === 'number' && facts.swapTotalMB > 0
                  ? ` | Swap ${facts.swapUsedMB ?? 0}/${facts.swapTotalMB} MB`
                  : '';
              const cpuRamText =
                hasFacts && (facts.cpuCores || facts.ramTotalMb)
                  ? stripCjkInMono(
                      `${facts.cpuCores || '--'} vCPU | ${facts.ramUsedMb || 0}/${facts.ramTotalMb || 0} MB${swapText}`,
                    )
                  : '--';
              const kernelBbrText = hasFacts
                ? stripCjkInMono(
                    `${facts.kernel || 'unknown'} | ${facts.bbrStatus || 'unknown'} (${facts.privilegeCmd || 'root'})`,
                  )
                : '--';
              const netDisplay = host.portRange
                ? stripCjkInMono(host.portRange)
                : networkModeLabel(host.networkMode);
              const expireDisplay = host.expireDate ? stripCjkInMono(host.expireDate) : '--';
              const egressSummary = [publicV4, publicV6].filter(Boolean).join(' / ');

              return (
                <>
                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.overview.virtOs')}</span>
                    <div className="flex min-w-0 items-center justify-end gap-1.5">
                      {svcMgr && (
                        <Badge
                          variant={svcMgr === 'none' ? 'warning' : 'neutral'}
                          className="mono shrink-0 px-1.5 py-0 text-[10px]"
                          data-testid="host-service-manager-badge"
                        >
                          {stripCjkInMono(svcMgr)}
                        </Badge>
                      )}
                      <span
                        title={virtOsText}
                        className="mono truncate text-right font-medium text-[var(--rh-text-primary)]"
                        data-testid="host-virt-os-value"
                      >
                        {virtOsText}
                      </span>
                    </div>
                  </div>

                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.overview.cpuRam')}</span>
                    <span
                      title={facts.cpuModel ? `${facts.cpuModel} · ${cpuRamText}` : cpuRamText}
                      className="mono truncate text-right text-[var(--rh-text-secondary)]"
                      data-testid="host-cpu-ram-value"
                    >
                      {cpuRamText}
                    </span>
                  </div>

                  {facts.cpuModel && (
                    <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
                      <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.facts.cpuModel')}</span>
                      <span
                        title={facts.cpuModel}
                        className="mono truncate text-right text-[11px] text-[var(--rh-text-secondary)]"
                        data-testid="host-cpu-model-value"
                      >
                        {stripCjkInMono(facts.cpuModel)}
                      </span>
                    </div>
                  )}

                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.overview.kernelBbr')}</span>
                    <span
                      title={kernelBbrText}
                      className="mono truncate text-right text-[var(--rh-text-secondary)]"
                    >
                      {kernelBbrText}
                    </span>
                  </div>

                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.facts.publicEgress')}</span>
                    <div className="flex min-w-0 items-center justify-end gap-1.5">
                      {isNat && (
                        <Badge variant="warning" className="mono shrink-0 px-1.5 py-0 text-[10px]" data-testid="host-nat-badge">
                          NAT
                        </Badge>
                      )}
                      <span
                        title={egressSummary || '--'}
                        className="mono truncate text-right text-[var(--rh-text-secondary)]"
                        data-testid="host-public-egress-value"
                      >
                        {egressSummary ? stripCjkInMono(egressSummary) : '--'}
                      </span>
                    </div>
                  </div>

                  {dnsServers.length > 0 && (
                    <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
                      <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.facts.dnsServers')}</span>
                      <span
                        className="mono truncate text-right text-[11px] text-[var(--rh-text-secondary)]"
                        data-testid="host-dns-servers-value"
                      >
                        {stripCjkInMono(dnsServers.join(', '))}
                      </span>
                    </div>
                  )}

                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.overview.expireVendor')}</span>
                    <span
                      title={`${host.provider || '--'} · ${expireDisplay} · ${netDisplay}`}
                      className="truncate text-right text-[var(--rh-text-secondary)]"
                    >
                      <span>{host.provider || '--'}</span>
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

                  {(host.consoleUrl || host.consoleNote) && (
                    <div className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3">
                      <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.route.consoleUrlLabel')}</span>
                      <div className="flex min-w-0 items-center justify-end gap-1.5">
                        {host.consoleUrl && (
                          <span className="mono inline-flex min-w-0 items-center gap-1 truncate text-[11px] text-[var(--rh-primary)]">
                            <ExternalLinkIcon className="h-3 w-3 shrink-0" />
                            <span className="truncate">{stripCjkInMono(host.consoleUrl)}</span>
                          </span>
                        )}
                        {host.consoleNote && (
                          <span className="truncate text-[11px] text-[var(--rh-text-muted)]">
                            {host.consoleNote}
                          </span>
                        )}
                      </div>
                    </div>
                  )}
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

        <Card data-testid="host-ipquality-card">
          <CardHeader className="flex-nowrap items-center justify-between gap-2">
            <CardTitle className="flex min-w-0 items-center gap-1.5 truncate">
              <GlobeIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
              <span className="truncate">{t('host.ipq.cardTitle')}</span>
            </CardTitle>
            <Badge variant="primary" className="shrink-0">
              {t('host.overview.unlockTested', { count: unlockList.length })}
            </Badge>
          </CardHeader>
          <CardContent className="flex flex-col gap-2.5">
            {/* Egress Classification & Blacklist Summary */}
            <div className="flex flex-wrap items-center gap-1.5 text-[11px]" data-testid="host-ipq-meta-badges">
              {ipq?.asn && (
                <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                  {stripCjkInMono(ipq.asn)}
                </Badge>
              )}
              {ipq?.region && (
                <Badge variant="neutral" className="px-1.5 py-0 text-[10px]">
                  {ipq.region}
                </Badge>
              )}
              {typeof resolvedIsNative === 'boolean' && (
                <Badge
                  variant={resolvedIsNative ? 'success' : 'warning'}
                  className="px-1.5 py-0 text-[10px]"
                  data-testid="host-ipq-native-badge"
                >
                  {resolvedIsNative ? t('host.ipq.nativeIp') : t('host.ipq.broadcastIp')}
                </Badge>
              )}
              {resolvedUsageType && (
                <Badge variant="neutral" className="px-1.5 py-0 text-[10px]" data-testid="host-ipq-type-badge">
                  {ipTypeLabel(resolvedUsageType)}
                </Badge>
              )}
              {typeof ipq?.blacklistClean === 'boolean' && (() => {
                const blDegraded =
                  Boolean(ipq.blacklist?.degraded) ||
                  (!ipq.blacklistClean &&
                    (ipq.blacklistCount ?? 0) === 0 &&
                    (ipq.blacklistChecked ?? 0) === 0);
                if (blDegraded) {
                  return (
                    <Badge
                      variant="neutral"
                      className="px-1.5 py-0 text-[10px]"
                      data-testid="host-ipq-blacklist-badge"
                    >
                      {t('host.ipq.degraded')}
                    </Badge>
                  );
                }
                return (
                  <Badge
                    variant={ipq.blacklistClean ? 'success' : 'danger'}
                    className="px-1.5 py-0 text-[10px]"
                    data-testid="host-ipq-blacklist-badge"
                  >
                    {ipq.blacklistClean
                      ? t('host.ipq.blacklistClean')
                      : t('host.ipq.blacklistHit', { count: ipq.blacklistCount ?? 1 })}
                  </Badge>
                );
              })()}
            </div>

            {/* Multi-Source Risk Scores (graceful degraded badges, zero abort) */}
            {riskSources.length > 0 && (
              <div className="flex flex-wrap gap-1.5" data-testid="host-ipq-risk-sources">
                {riskSources.map((src) => {
                  const badge = riskBadgeFor(src.score, src.riskLevel, src.degraded);
                  const isDegraded = Boolean(src.degraded || src.score === undefined || src.score < 0);
                  return (
                    <div
                      key={src.provider}
                      data-testid={
                        isDegraded
                          ? `ipq-source-degraded-${src.provider}`
                          : `ipq-source-${src.provider}`
                      }
                      title={src.error || undefined}
                      className="flex items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 px-2 py-1 text-[11px]"
                    >
                      <span className="mono font-medium text-[var(--rh-text-secondary)]">
                        {stripCjkInMono(src.provider)}
                      </span>
                      {!isDegraded && (
                        <span className="mono font-semibold text-[var(--rh-text-primary)]">
                          {src.score}
                        </span>
                      )}
                      <Badge variant={badge.variant} className="px-1 py-0 text-[9.5px]">
                        {badge.label}
                      </Badge>
                    </div>
                  );
                })}
              </div>
            )}

            {Array.isArray(ipq?.degradedSources) && ipq.degradedSources.length > 0 && (
              <div
                className="text-[10.5px] text-[var(--rh-text-muted)]"
                data-testid="host-ipq-degraded-note"
              >
                {t('host.ipq.degradedNote', { sources: ipq.degradedSources.join(', ') })}
              </div>
            )}

            {/* AI & Streaming Unlock Matrix */}
            <div className="grid grid-cols-2 gap-1.5">
              {displayedServices.map((svc) => {
                const found = unlockList.find((u) => u.service === svc);
                const norm = (found?.status || '').toLowerCase();
                const unlocked = norm === 'unlocked' || norm === 'yes' || norm === 'pass';
                const blocked = norm === 'blocked' || norm === 'no' || norm === 'fail';
                const statusDisplay = found
                  ? `${unlockStatusLabel(found.status)}${found.region ? `:${found.region}` : ''}`
                  : unlockStatusLabel(undefined);
                return (
                  <div
                    key={svc}
                    className="flex min-w-0 items-center justify-between gap-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-2 py-1.5"
                  >
                    <span className="shrink-0 text-[11.5px] font-medium text-[var(--rh-text-primary)]">
                      {svc}
                    </span>
                    <Badge
                      variant={unlocked ? 'success' : blocked ? 'danger' : 'neutral'}
                      className="shrink-0 px-1.5 py-0 text-[10px]"
                    >
                      {statusDisplay}
                    </Badge>
                  </div>
                );
              })}
            </div>
          </CardContent>
        </Card>
      </div>

      {/* Optional Incremental Step 5 Speedtest v1 Summary Card */}
      {speedtest && Array.isArray(speedtest.protocols) && speedtest.protocols.length > 0 && (
        <Card data-testid="host-speedtest-v1-card">
          <CardHeader className="flex-nowrap items-center justify-between gap-2 py-2">
            <CardTitle className="flex items-center gap-1.5 text-[12px]">
              <GaugeIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span>{t('host.speedtest.cardTitle')}</span>
            </CardTitle>
            <div className="flex items-center gap-1.5">
              {speedtest.physicalNicName && (
                <Badge variant="neutral" className="text-[10px]">
                  <span className={hasCjk(speedtest.physicalNicName) ? '' : 'mono'}>
                    {hasCjk(speedtest.physicalNicName)
                      ? speedtest.physicalNicName
                      : stripCjkInMono(speedtest.physicalNicName)}
                  </span>
                  {speedtest.physicalLocalIp && (
                    <>
                      <span> | </span>
                      <span className="mono">{stripCjkInMono(speedtest.physicalLocalIp)}</span>
                    </>
                  )}
                </Badge>
              )}
              {speedtest.tunBypassVerified && (
                <Badge variant="success" className="text-[10px]">
                  {t('host.speedtest.tunBypassed')}
                </Badge>
              )}
            </div>
          </CardHeader>
          <CardContent className="grid grid-cols-2 gap-2 pt-1 text-[11.5px]">
            {speedtest.protocols.map((p) => (
              <div
                key={p.protocol}
                className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-1.5"
              >
                <span className="mono font-medium text-[var(--rh-text-primary)]">
                  {stripCjkInMono(p.protocol)}
                </span>
                <span className={`${p.reachable ? 'mono ' : ''}text-[11px] text-[var(--rh-text-secondary)]`}>
                  {p.reachable
                    ? `${p.ttfbMs ?? '--'}ms | ${p.singleMbps ?? '--'}/${p.multiMbps ?? '--'} Mbps`
                    : t('host.direct.unreachable')}
                </span>
              </div>
            ))}
          </CardContent>
        </Card>
      )}
    </div>
  );
}
