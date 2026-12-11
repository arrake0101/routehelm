import {
  ActivityIcon,
  AlertTriangleIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  CheckIcon,
  CopyIcon,
  ExternalLinkIcon,
  GaugeIcon,
  GlobeIcon,
  InfoIcon,
  KeyRoundIcon,
  Loader2,
  NetworkIcon,
  PlusIcon,
  RadioIcon,
  RefreshCwIcon,
  RocketIcon,
  RotateCcwIcon,
  SettingsIcon,
  ShieldCheckIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Input,
  Progress,
  Tooltip,
  TooltipPopup,
  TooltipTrigger,
} from '@/components/ui';
import { HostsApi } from '@/lib/bridge/host';
import { detectRuntimeMode } from '@/lib/bridge/shared';
import {
  getAllAutoTags,
  parseHostAutoTags,
  type AutoTagTone,
} from '@/lib/host-tags';
import type {
  HostFacts,
  HostRecord,
  IPQualityResult,
  IPQualityRiskSource,
  PhysicalDirectResult,
  ProbeSnapshot,
  UnlockStatus,
} from '@/lib/bridge/types';
import { formatHostAddress, formatHostPort, isHostKeyMismatchError } from '@/lib/host-format';
import {
  hasCjk,
  isAsciiOnly,
  resolveEffectiveLocale,
  stripCjkInMono,
  translate,
} from '@/lib/i18n';
import {
  DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  formatBps,
  formatUptimeShort,
  type HostTelemetryFrame,
  type ProbeHubStatus,
} from '@/lib/probe-types';
import {
  useHostProbeStage,
  useHostTelemetry,
  useProbeHubStatus,
} from '@/lib/runtime-stores';
import { buildDirectProbeDiagnosis } from './directProbeDiagnosis';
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
  onHostUpdated?: (updated: HostRecord) => void;
}

function tOr(
  locale: string,
  key: string,
  zh: string,
  en: string,
  vars?: Record<string, string | number>,
): string {
  const translated = translate(locale, key, vars);
  if (translated !== key) return translated;
  let tpl = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh') ? zh : en;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      tpl = tpl.replaceAll(`{{${k}}}`, String(v));
    }
  }
  return tpl;
}

function parseJsonSafe<T>(raw: string, fallback: T): T {
  try {
    if (!raw || raw === '{}') return fallback;
    return JSON.parse(raw) as T;
  } catch {
    return fallback;
  }
}

function parseManualTagsList(tagsJson: string | undefined): string[] {
  if (!tagsJson) return [];
  try {
    const arr = JSON.parse(tagsJson) as unknown;
    if (Array.isArray(arr)) {
      return arr
        .filter((item): item is string => typeof item === 'string' && item.trim() !== '')
        .map((s) => s.trim());
    }
  } catch {
    // ignore malformed json
  }
  return [];
}

function autoTagPillClasses(tone: AutoTagTone): string {
  switch (tone) {
    case 'success':
      return 'border-[var(--rh-success-border)] bg-[var(--rh-success-soft)] text-[var(--rh-success)]';
    case 'primary':
      return 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]';
    case 'warn':
      return 'border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] text-[var(--rh-warning)]';
    case 'danger':
      return 'border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] text-[var(--rh-danger)]';
    case 'neutral':
    default:
      return 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)]';
  }
}

function formatCompactTimestamp(raw?: string): string {
  if (!raw) return '';
  const dt = new Date(raw);
  if (Number.isNaN(dt.getTime())) return stripCjkInMono(raw).slice(0, 16);
  return dt.toISOString().replace('T', ' ').slice(0, 16);
}

/**
 * Strictly validates an external console/panel URL via `new URL()` allowing ONLY
 * `http:` / `https:` with a non-empty hostname (rejects `javascript:`, `data:`, `file:`).
 */
export function parseSafeHttpUrl(raw?: string): string | null {
  const trimmed = (raw ?? '').trim();
  if (!trimmed) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null;
    if (!parsed.hostname) return null;
    return parsed.toString();
  } catch {
    return null;
  }
}

async function openExternalPanelUrl(rawUrl: string): Promise<void> {
  const safeUrl = parseSafeHttpUrl(rawUrl);
  if (!safeUrl) return;
  if (detectRuntimeMode() === 'wails') {
    try {
      const rt = await import('@wailsio/runtime');
      await rt.Browser.OpenURL(safeUrl);
      return;
    } catch {
      // fall through to browser window.open
    }
  }
  if (typeof window !== 'undefined') {
    window.open(safeUrl, '_blank', 'noopener,noreferrer');
  }
}

async function copyTextSafe(text: string): Promise<boolean> {
  const clean = text.trim();
  if (!clean) return false;
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(clean);
      return true;
    }
  } catch {
    // ignore clipboard permission errors
  }
  return false;
}

function pctFillColor(pct: number): string {
  if (pct >= 90) return 'var(--rh-danger)';
  if (pct >= 75) return 'var(--rh-warning)';
  return 'var(--rh-primary)';
}

function HostOverviewTabImpl({
  host,
  locale,
  probing,
  auditing = false,
  probingDirect = false,
  telemetry: telemetryProp,
  probeHubStatus: probeHubStatusProp,
  monthlyQuotaWarnPct = DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  onProbe,
  onRunReadOnlyAudit,
  onProbeDirect,
  onLaunchFiveStepProvision,
  onManageVault,
  onOpenProbeHubSettings,
  onHostUpdated,
}: HostOverviewTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const telemetry = useHostTelemetry(host.id, telemetryProp);
  const probeHubStatus = useProbeHubStatus(probeHubStatusProp);
  const probeStage = useHostProbeStage(host.id);
  const [manualTagDraft, setManualTagDraft] = useState('');
  const [tagBusy, setTagBusy] = useState(false);
  const [tagError, setTagError] = useState('');
  const [copiedEgress, setCopiedEgress] = useState(false);
  const [resettingHostKey, setResettingHostKey] = useState(false);
  const [hostKeyResetError, setHostKeyResetError] = useState('');

  useEffect(() => {
    setHostKeyResetError('');
  }, [host.id]);

  const handleTrustNewHostKey = async () => {
    if (resettingHostKey) return;
    setResettingHostKey(true);
    setHostKeyResetError('');
    try {
      const updated = await HostsApi.resetHostKey(host.id);
      onHostUpdated?.(updated);
      onProbe();
    } catch (e) {
      setHostKeyResetError(e instanceof Error ? e.message : String(e));
    } finally {
      setResettingHostKey(false);
    }
  };

  const isStageProbing = Boolean(probing || auditing || probeStage?.probing);

  const stageLabel = useMemo(() => {
    if (!isStageProbing) return '';
    if (probeStage?.stage === 'ip_quality') {
      return tOr(
        locale,
        'host.overview.probeStageIpQuality',
        '正在检测 IP 质量与解锁…',
        'Checking IP quality & unlock…',
      );
    }
    if (probeStage?.stage === 'direct_and_facts') {
      return tOr(
        locale,
        'host.overview.probeStageFacts',
        '正在采集系统画像…',
        'Collecting host facts…',
      );
    }
    return tOr(
      locale,
      'host.overview.probeStageStarted',
      '正在发起检测…',
      'Starting check…',
    );
  }, [isStageProbing, locale, probeStage?.stage]);

  const { parsedAutoTags, activeAutoTags, mutedAutoTags, mutedOrphanDims } = useMemo(() => {
    const parsed = parseHostAutoTags(host.autoTagsJson);
    const all = getAllAutoTags(host.autoTagsJson, locale);
    const active = all.filter((item) => !item.muted);
    const muted = all.filter((item) => item.muted);
    const orphanDims = parsed.muted.filter((dim) => !all.some((item) => item.dim === dim));
    return {
      parsedAutoTags: parsed,
      activeAutoTags: active,
      mutedAutoTags: muted,
      mutedOrphanDims: orphanDims,
    };
  }, [host.autoTagsJson, locale]);
  const manualTags = useMemo(() => parseManualTagsList(host.tagsJson), [host.tagsJson]);

  const handleUpdateMutedAutoTags = async (nextMuted: string[]) => {
    if (tagBusy) return;
    setTagBusy(true);
    setTagError('');
    try {
      const updated = await HostsApi.setHostMutedAutoTags(host.id, nextMuted);
      onHostUpdated?.(updated);
    } catch (e) {
      setTagError(e instanceof Error ? e.message : String(e));
    } finally {
      setTagBusy(false);
    }
  };

  const handleSaveManualTags = async (nextManualTags: string[]) => {
    if (tagBusy) return;
    setTagBusy(true);
    setTagError('');
    try {
      const updated = await HostsApi.update({
        id: host.id,
        name: host.name,
        host: host.host,
        port: host.port,
        username: host.username,
        role: host.role,
        tags: nextManualTags,
        provider: host.provider,
        region: host.region,
        expireDate: host.expireDate,
        monthlyBwGb: host.monthlyBwGb,
        networkMode: host.networkMode,
        portRange: host.portRange,
        internalIp: host.internalIp,
        notes: host.notes,
        sshRouteMode: host.sshRouteMode,
        sshProxyUrl: host.sshProxyUrl,
        sshJumpHostId: host.sshJumpHostId,
        sshBindNic: host.sshBindNic,
        consoleUrl: host.consoleUrl,
        consoleNote: host.consoleNote,
        credMode: 'keep',
      });
      onHostUpdated?.(updated);
    } catch (e) {
      setTagError(e instanceof Error ? e.message : String(e));
    } finally {
      setTagBusy(false);
    }
  };

  const handleAddManualTag = async () => {
    const clean = manualTagDraft.trim();
    if (!clean) return;
    if (manualTags.some((tag) => tag.toLowerCase() === clean.toLowerCase())) {
      setManualTagDraft('');
      return;
    }
    setManualTagDraft('');
    await handleSaveManualTags([...manualTags, clean]);
  };

  const { snap, facts } = useMemo(() => {
    const parsedSnap = parseJsonSafe<Partial<ProbeSnapshot>>(host.probeJson, {});
    const factsFallback = parseJsonSafe<Partial<HostFacts>>(host.factsJson, {});
    const resolvedFacts: Partial<HostFacts> = parsedSnap.hostfacts?.os
      ? parsedSnap.hostfacts
      : parsedSnap.facts?.os
        ? parsedSnap.facts
        : factsFallback;
    return { snap: parsedSnap, facts: resolvedFacts };
  }, [host.probeJson, host.factsJson]);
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
        direct.errorCode ||
        direct.physicalDirectError),
  );
  const directDiagnosis = useMemo(
    () =>
      hasDirect
        ? buildDirectProbeDiagnosis(direct, {
            locale,
            hostTarget: host.host,
            hostPort: host.port,
            sshOnline: host.status === 'online',
          })
        : null,
    [direct, hasDirect, host.host, host.port, host.status, locale],
  );
  const directResolvedIp = formatHostAddress(direct?.resolvedIp ?? '');
  const normalizedHostAddress = formatHostAddress(host.host);
  const directTargetHost = formatHostAddress(direct?.targetHost || host.host);
  const directTargetPort = direct?.targetPort || host.port || 0;
  const directTargetPortArg = directTargetPort > 0 ? directTargetPort : undefined;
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

  const directBadge = probingDirect
    ? { variant: 'primary' as const, label: t('host.direct.probing') }
    : !hasDirect
      ? { variant: 'neutral' as const, label: t('host.overview.statusNotProbed') }
      : direct?.physicalDirectReachable
        ? { variant: 'success' as const, label: t('host.direct.reachable') }
        : {
            variant: (directDiagnosis?.severity ?? 'danger') as 'warning' | 'danger',
            label: t('host.direct.unreachable'),
          };

  const sshRouteMode = normalizeSshRouteMode(host.sshRouteMode);
  const sshRouteShortLabel = t(`host.route.badge.${sshRouteMode}`);

  // Compute resources (live telemetry prioritized when online, falling back to cached HostFacts)
  const liveCpuPct = telemetry?.online
    ? telemetry.cpuPct
    : hasFacts && typeof facts.cpuUsagePct === 'number'
      ? facts.cpuUsagePct
      : undefined;

  const effectiveRamTotalMb =
    telemetry?.online && telemetry.memTotalMb > 0
      ? telemetry.memTotalMb
      : facts.ramTotalMb && facts.ramTotalMb > 0
        ? facts.ramTotalMb
        : 0;
  const effectiveRamUsedMb =
    telemetry?.online && telemetry.memTotalMb > 0
      ? telemetry.memUsedMb
      : facts.ramUsedMb ?? 0;
  const liveRamPct =
    effectiveRamTotalMb > 0
      ? Math.min(100, Math.max(0, Math.round((effectiveRamUsedMb / effectiveRamTotalMb) * 100)))
      : undefined;

  const factsDiskTotalGb =
    typeof facts.diskTotalGb === 'number' && facts.diskTotalGb > 0 ? facts.diskTotalGb : 0;
  const factsDiskUsedGb =
    typeof facts.diskUsedGb === 'number' && facts.diskUsedGb >= 0 ? facts.diskUsedGb : 0;
  const liveDiskPct =
    telemetry?.online && telemetry.diskUsedPct > 0
      ? Math.min(100, Math.max(0, Math.round(telemetry.diskUsedPct)))
      : factsDiskTotalGb > 0
        ? Math.min(100, Math.max(0, Math.round((factsDiskUsedGb / factsDiskTotalGb) * 100)))
        : undefined;

  const bwTotal = host.monthlyBwGb || facts.monthlyBwGb || 0;
  const telemetryMonthBytes = telemetry
    ? Math.max(0, (telemetry.monthRxBytes || 0) + (telemetry.monthTxBytes || 0))
    : 0;
  const telemetryMonthGb = telemetryMonthBytes > 0 ? telemetryMonthBytes / (1024 * 1024 * 1024) : 0;
  const bwUsed = telemetryMonthGb > 0 ? telemetryMonthGb : host.usedBwGb || facts.usedBwGb || 0;
  const bwPct = bwTotal > 0 ? Math.round((bwUsed / bwTotal) * 100) : 0;
  const bwProgressValue = Math.min(100, bwPct);
  const quotaWarnThreshold = Math.min(
    100,
    Math.max(50, monthlyQuotaWarnPct || DEFAULT_MONTHLY_QUOTA_WARN_PCT),
  );
  const isQuotaWarn = bwTotal > 0 && bwPct >= quotaWarnThreshold;
  const bwVariant =
    isQuotaWarn || bwPct >= 90 ? 'danger' : bwPct >= 75 ? 'warning' : 'default';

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
    if (lvl === 'high' || score > 70) {
      return { variant: 'danger' as const, label: t('host.overview.fraudHigh') };
    }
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
  const unlockTotalCount = Math.max(canonicalServices.length, displayedServices.length);
  const unlockTestedCount = unlockList.length;

  const publicV4 = facts.publicIPv4 || ipq?.ipv4 || facts.publicIp || '';
  const publicV6 = facts.publicIPv6 || ipq?.ipv6 || '';
  const isNat = Boolean(facts.isNatEgress || host.networkMode === 'nat');
  const dnsServers = Array.isArray(facts.dnsServers) ? facts.dnsServers : [];
  const safeConsoleUrl = parseSafeHttpUrl(host.consoleUrl);
  const safePanelUrl = parseSafeHttpUrl(probeHubStatus?.panelUrl);
  const lastProbedText = formatCompactTimestamp(snap.probedAt || facts.collectedAt);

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

  const hasIpqMetaBadges = Boolean(
    ipq?.asn ||
      ipq?.region ||
      typeof resolvedIsNative === 'boolean' ||
      resolvedUsageType ||
      typeof ipq?.blacklistClean === 'boolean',
  );

  const hubDisconnected = Boolean(
    probeHubStatus &&
      (probeHubStatus.connectionState === 'disconnected' ||
        probeHubStatus.connectionState === 'disabled'),
  );

  const hasMutedTags = mutedAutoTags.length > 0 || mutedOrphanDims.length > 0;

  return (
    <div className="flex flex-col gap-2.5 p-3" data-testid="host-overview-tab">
      {snap.stale && (
        <Alert
          variant="warning"
          className="items-center py-1.5 text-[11.5px]"
          data-testid="host-probe-stale-alert"
        >
          <span className="min-w-0 flex-1 break-words">
            {t('host.overview.probeStale')}
            {snap.error ? ` (${snap.error})` : ''}
          </span>
          {isHostKeyMismatchError(snap.error) && (
            <Button
              size="xs"
              variant="primary"
              disabled={resettingHostKey || isStageProbing}
              aria-label={t('host.hostKey.trustAndRetry')}
              data-testid="host-trust-new-key-btn"
              onClick={() => void handleTrustNewHostKey()}
            >
              {resettingHostKey ? (
                <Loader2 className="h-3 w-3 animate-spin" />
              ) : (
                <ShieldCheckIcon className="h-3 w-3" />
              )}
              <span>{t('host.hostKey.trustAndRetry')}</span>
            </Button>
          )}
        </Alert>
      )}
      {hostKeyResetError && (
        <Alert variant="danger" className="py-1.5 text-[11.5px]" data-testid="host-reset-key-error">
          {hostKeyResetError}
        </Alert>
      )}

      {/* Top Strip Row A: Compact Pipeline & Progressive Probe Stage Bar (~34px) */}
      {(onRunReadOnlyAudit || onLaunchFiveStepProvision || isStageProbing) && (
        <div
          className="rh-overview-pipeline rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-2.5 py-1.5"
          data-testid="host-pipeline-actions-bar"
        >
          <div className="flex min-w-0 flex-wrap items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
            <ActivityIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
            <span className="truncate font-semibold text-[var(--rh-text-primary)]">
              {t('host.pipeline.barTitle')}
            </span>
            {isStageProbing ? (
              <Badge
                variant="primary"
                className="gap-1 px-1.5 py-0 text-[10.5px]"
                data-testid="host-probe-stage-chip"
              >
                <Loader2 className="h-3 w-3 animate-spin" />
                <span>{stageLabel}</span>
              </Badge>
            ) : lastProbedText ? (
              <span className="inline-flex items-center gap-1 text-[11px] text-[var(--rh-text-muted)]">
                <span>·</span>
                <span>{tOr(locale, 'host.overview.lastProbedAt', '最近检测', 'Last checked')}</span>
                <span className="mono tabular-nums">{stripCjkInMono(lastProbedText)}</span>
              </span>
            ) : null}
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

      {/* Top Strip Row B: Single-Surface Compact Tag Ribbon (~34px, zero CardHeader bloat) */}
      <div
        className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5 shadow-[var(--rh-shadow-card)]"
        data-testid="host-tags-card"
      >
        {tagError && (
          <Alert variant="danger" className="py-1 text-[11px]" data-testid="host-tags-error">
            {tagError}
          </Alert>
        )}

        <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
          {/* Active Auto-Detected Tags */}
          <div className="flex flex-wrap items-center gap-1" data-testid="host-overview-auto-tags">
            {activeAutoTags.length === 0 ? (
              <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                {t('host.tags.emptyAuto')}
              </span>
            ) : (
              activeAutoTags.map((item) => {
                const ts = formatCompactTimestamp(item.entry.updatedAt);
                const hoverDetail = [
                  item.label,
                  item.entry.source ? `${t('host.tags.sourceLabel')}: ${item.entry.source}` : '',
                  ts ? `${t('host.tags.updatedLabel')}: ${ts}` : '',
                ]
                  .filter(Boolean)
                  .join(' · ');
                return (
                  <Tooltip key={item.dim}>
                    <TooltipTrigger
                      render={
                        <span
                          title={hoverDetail}
                          data-testid={`host-overview-autotag-${item.dim}`}
                          data-tag-source={item.entry.source}
                          className={`group inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] font-medium ${autoTagPillClasses(item.entry.tone)}`}
                        >
                          <span
                            className="h-1.5 w-1.5 shrink-0 rounded-full bg-current opacity-85"
                            aria-hidden="true"
                          />
                          <span>{item.label}</span>
                          <button
                            type="button"
                            disabled={tagBusy}
                            title={t('host.tags.muteBtn')}
                            aria-label={`${t('host.tags.muteBtn')} ${item.label}`}
                            data-testid={`host-overview-autotag-mute-${item.dim}`}
                            onClick={() =>
                              void handleUpdateMutedAutoTags(
                                Array.from(new Set([...parsedAutoTags.muted, item.dim])),
                              )
                            }
                            className="ml-0.5 inline-flex h-3.5 w-3.5 cursor-pointer items-center justify-center rounded-full opacity-55 transition-opacity hover:bg-black/10 hover:opacity-100 group-hover:opacity-90 focus-visible:opacity-100 disabled:cursor-not-allowed"
                          >
                            <XIcon className="h-2.5 w-2.5" />
                          </button>
                        </span>
                      }
                    />
                    <TooltipPopup side="top" className="text-[11px]">
                      {hoverDetail}
                    </TooltipPopup>
                  </Tooltip>
                );
              })
            )}
          </div>

          {activeAutoTags.length > 0 && manualTags.length > 0 && (
            <span
              className="h-3.5 w-px shrink-0 bg-[var(--rh-border-default)]"
              aria-hidden="true"
            />
          )}

          {/* Manual Tags + Inline Focus-Expanding Add Input */}
          <div
            className="flex flex-1 flex-wrap items-center gap-1"
            data-testid="host-overview-manual-tags"
          >
            {manualTags.map((tag, idx) => (
              <span
                key={`${tag}-${idx}`}
                data-testid={`host-overview-manual-tag-${idx}`}
                className="inline-flex items-center gap-1 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-0.5 text-[11px] text-[var(--rh-text-primary)]"
              >
                <span>{tag}</span>
                <button
                  type="button"
                  disabled={tagBusy}
                  title={t('host.tags.removeManualBtn')}
                  aria-label={`${t('host.tags.removeManualBtn')} ${tag}`}
                  data-testid={`host-overview-manual-tag-remove-${idx}`}
                  onClick={() =>
                    void handleSaveManualTags(manualTags.filter((_, i) => i !== idx))
                  }
                  className="ml-0.5 inline-flex h-3.5 w-3.5 cursor-pointer items-center justify-center rounded-full text-[var(--rh-text-muted)] hover:bg-black/10 hover:text-[var(--rh-text-primary)] disabled:cursor-not-allowed"
                >
                  <XIcon className="h-2.5 w-2.5" />
                </button>
              </span>
            ))}

            <div className="rh-overview-tag-input-wrap">
              <Input
                value={manualTagDraft}
                onChange={(e) => setManualTagDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    void handleAddManualTag();
                  }
                }}
                placeholder={t('host.tags.manualPlaceholder')}
                aria-label={t('host.tags.manualPlaceholder')}
                disabled={tagBusy}
                data-testid="host-overview-manual-tag-input"
                className="h-6 w-[112px] px-2 text-[11px] transition-[width] duration-150 focus:w-[158px]"
              />
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={tagBusy || !manualTagDraft.trim()}
                aria-label={t('host.tags.addManualBtn')}
                data-testid="host-overview-manual-tag-add-btn"
                onClick={() => void handleAddManualTag()}
                className="h-6 px-2 text-[11px]"
              >
                <PlusIcon className="h-3 w-3" />
                <span className="sr-only">{t('host.tags.addManualBtn')}</span>
              </Button>
            </div>
          </div>
        </div>

        {/* Muted Auto Tags (renders inline ONLY when muted.length > 0 -> 0px cost in common case) */}
        {hasMutedTags && (
          <div
            className="flex flex-wrap items-center justify-between gap-1.5 border-t border-dashed border-[var(--rh-border-subtle)] pt-1.5"
            data-testid="host-overview-muted-tags"
          >
            <div className="flex flex-wrap items-center gap-1">
              <span className="shrink-0 text-[10.5px] text-[var(--rh-text-muted)]">
                {t('host.tags.mutedGroup')}:
              </span>
              {mutedAutoTags.map((item) => {
                const ts = formatCompactTimestamp(item.entry.updatedAt);
                const hoverDetail = [
                  item.label,
                  item.entry.source ? `${t('host.tags.sourceLabel')}: ${item.entry.source}` : '',
                  ts ? `${t('host.tags.updatedLabel')}: ${ts}` : '',
                ]
                  .filter(Boolean)
                  .join(' · ');
                return (
                  <span
                    key={item.dim}
                    title={hoverDetail}
                    data-testid={`host-overview-muted-tag-${item.dim}`}
                    className="inline-flex items-center gap-1 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-0.5 text-[10.5px] text-[var(--rh-text-muted)]"
                  >
                    <span className="line-through">{item.label}</span>
                    <button
                      type="button"
                      disabled={tagBusy}
                      aria-label={`${t('host.tags.restoreBtn')} ${item.label}`}
                      data-testid={`host-overview-autotag-restore-${item.dim}`}
                      onClick={() =>
                        void handleUpdateMutedAutoTags(
                          parsedAutoTags.muted.filter((d) => d !== item.dim),
                        )
                      }
                      className="cursor-pointer font-medium text-[var(--rh-brand-text)] hover:underline disabled:cursor-not-allowed"
                    >
                      {t('host.tags.restoreBtn')}
                    </button>
                  </span>
                );
              })}
              {mutedOrphanDims.map((dim) => (
                <span
                  key={dim}
                  data-testid={`host-overview-muted-tag-${dim}`}
                  className="inline-flex items-center gap-1 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-0.5 text-[10.5px] text-[var(--rh-text-muted)]"
                >
                  <span className="mono line-through">{stripCjkInMono(dim)}</span>
                  <button
                    type="button"
                    disabled={tagBusy}
                    aria-label={`${t('host.tags.restoreBtn')} ${dim}`}
                    data-testid={`host-overview-autotag-restore-${dim}`}
                    onClick={() =>
                      void handleUpdateMutedAutoTags(
                        parsedAutoTags.muted.filter((d) => d !== dim),
                      )
                    }
                    className="cursor-pointer font-medium text-[var(--rh-brand-text)] hover:underline disabled:cursor-not-allowed"
                  >
                    {t('host.tags.restoreBtn')}
                  </button>
                </span>
              ))}
            </div>
            <Button
              size="xs"
              variant="ghost"
              disabled={tagBusy}
              aria-label={t('host.tags.restoreAllBtn')}
              data-testid="host-autotags-restore-all-btn"
              onClick={() => void handleUpdateMutedAutoTags([])}
              className="h-5 shrink-0 gap-1 px-1.5 text-[10.5px]"
            >
              <RotateCcwIcon className="h-2.5 w-2.5" />
              <span>{t('host.tags.restoreAllBtn')}</span>
            </Button>
          </div>
        )}
      </div>

      {/* Row 1: Container-Responsive 3-Col Vital Strip (Direct NIC | SSH Channel | Compute & Quota) */}
      <div className="rh-overview-vitals">
        {/* Card 1: Physical Direct NIC Probe (strictly separated from SSH Management Channel) */}
        <Card className="flex flex-col" data-testid="host-physical-direct-card">
          <CardHeader className="min-h-[34px] flex-nowrap items-center justify-between gap-1.5 border-b-0 px-3 pt-2.5 pb-1">
            <CardTitle className="flex min-w-0 items-center gap-1 truncate text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
              <NetworkIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
              <span className="truncate">{t('host.direct.cardTitle')}</span>
              <Tooltip>
                <TooltipTrigger
                  render={
                    <span
                      aria-label={t('host.direct.tunSeparatedNote')}
                      className="inline-flex shrink-0 cursor-help text-[var(--rh-text-muted)]"
                    >
                      <InfoIcon className="h-3 w-3" />
                    </span>
                  }
                />
                <TooltipPopup side="top" className="max-w-[240px] text-[11px]">
                  {t('host.direct.tunSeparatedNote')}
                </TooltipPopup>
              </Tooltip>
            </CardTitle>
            <div className="flex shrink-0 items-center gap-1">
              <Badge variant={directBadge.variant} className="shrink-0" data-testid="host-direct-status-badge">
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
          <CardContent className="flex flex-1 flex-col justify-between gap-1.5 px-3 pt-0.5 pb-2.5">
            <div className="flex items-baseline justify-between gap-2">
              <span
                className={`mono tabular-nums whitespace-nowrap text-[18px] font-semibold tracking-tight ${
                  hasDirect && direct?.physicalDirectReachable && (direct.physicalDirectRttMs ?? -1) >= 0
                    ? probingDirect
                      ? 'text-[var(--rh-text-primary)] opacity-60'
                      : 'text-[var(--rh-text-primary)]'
                    : 'text-[var(--rh-text-muted)]'
                }`}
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

            {hasDirect && direct?.physicalDirectReachable ? (
              <div
                className="flex min-w-0 items-center justify-between gap-1.5"
                data-testid="host-direct-meta"
              >
                {direct.tunBypassVerified !== false && (
                  <Badge
                    variant="neutral"
                    className="shrink-0 px-1.5 py-0 text-[10px]"
                    data-testid="host-direct-tun-badge"
                  >
                    {t('host.direct.tunBypassedShort')}
                  </Badge>
                )}
                {directResolvedIp &&
                directResolvedIp.toLowerCase() !== normalizedHostAddress.toLowerCase() ? (
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <span
                          tabIndex={0}
                          className="inline-flex min-w-0 cursor-help items-center gap-0.5 truncate rounded-[var(--rh-radius-xs)] text-[10.5px] text-[var(--rh-text-muted)] focus-visible:outline-1 focus-visible:outline-[var(--rh-primary)]"
                          data-testid="host-direct-resolved-ip"
                        >
                          <span aria-hidden="true">→</span>
                          <span className="mono truncate">{stripCjkInMono(directResolvedIp)}</span>
                        </span>
                      }
                    />
                    <TooltipPopup
                      side="top"
                      className="max-w-[280px] text-[11px]"
                      data-testid="host-direct-resolved-tooltip"
                    >
                      <div className="flex flex-col gap-0.5">
                        <span className="font-medium">{t('host.direct.resolvedTargetLabel')}</span>
                        <span className="mono break-all text-[10.5px] opacity-85">
                          {stripCjkInMono(
                            `${formatHostPort(directTargetHost, directTargetPortArg)} -> ${formatHostPort(directResolvedIp, directTargetPortArg)}`,
                          )}
                        </span>
                      </div>
                    </TooltipPopup>
                  </Tooltip>
                ) : null}
              </div>
            ) : directDiagnosis ? (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <div
                      tabIndex={0}
                      aria-label={directDiagnosis.tooltipPlain}
                      className="flex min-w-0 cursor-help items-center gap-1.5 rounded-[var(--rh-radius-xs)] focus-visible:outline-1 focus-visible:outline-[var(--rh-primary)]"
                      data-testid="host-direct-error"
                      data-error-code={directDiagnosis.code}
                    >
                      <Badge
                        variant={directDiagnosis.severity}
                        className="shrink-0 px-1.5 py-0 text-[10px]"
                        data-testid="host-direct-error-badge"
                      >
                        {directDiagnosis.title}
                      </Badge>
                      <span
                        className="min-w-0 flex-1 truncate text-[10.5px] text-[var(--rh-text-muted)]"
                        data-testid="host-direct-error-hint"
                      >
                        {directDiagnosis.shortHint}
                      </span>
                      <InfoIcon
                        className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)] opacity-75"
                        aria-hidden="true"
                      />
                    </div>
                  }
                />
                <TooltipPopup
                  side="top"
                  className="max-w-[320px] text-[11px]"
                  data-testid="host-direct-error-tooltip"
                >
                  <div className="flex flex-col gap-1.5">
                    <div className="flex items-center gap-1.5 font-medium">
                      <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0" />
                      <span>{directDiagnosis.title}</span>
                    </div>
                    <p className="leading-snug opacity-90">{directDiagnosis.detailHint}</p>
                    {directDiagnosis.targetSummary && (
                      <div className="flex flex-col gap-0.5 border-t border-current/15 pt-1 text-[10px] opacity-85">
                        <span>{t('host.direct.resolvedTargetLabel')}</span>
                        <span
                          className={
                            isAsciiOnly(directDiagnosis.targetSummary)
                              ? 'mono break-all'
                              : 'break-all'
                          }
                        >
                          {directDiagnosis.targetSummary}
                        </span>
                      </div>
                    )}
                    {directDiagnosis.rawError && (
                      <div className="flex flex-col gap-0.5 border-t border-current/15 pt-1 text-[10px] opacity-75">
                        <span>{t('host.direct.rawDetailLabel')}</span>
                        <span
                          className={
                            isAsciiOnly(directDiagnosis.rawError) ? 'mono break-all' : 'break-all'
                          }
                        >
                          {directDiagnosis.rawError}
                        </span>
                      </div>
                    )}
                  </div>
                </TooltipPopup>
              </Tooltip>
            ) : (
              <div
                className="flex min-w-0 items-center justify-between gap-1.5"
                data-testid="host-direct-pending-hint"
              >
                <span className="truncate text-[10.5px] text-[var(--rh-text-muted)]">
                  {t('host.direct.pendingHint')}
                </span>
              </div>
            )}
          </CardContent>
        </Card>

        {/* Card 2: SSH Management Channel */}
        <Card className="flex flex-col" data-testid="host-ssh-mgmt-card">
          <CardHeader className="min-h-[34px] flex-nowrap items-center justify-between gap-1.5 border-b-0 px-3 pt-2.5 pb-1">
            <CardTitle className="min-w-0 truncate text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
              {t('host.overview.sshMgmtTitle')}
            </CardTitle>
            <Badge variant={statusBadge.variant} className="shrink-0">
              {statusBadge.label}
            </Badge>
          </CardHeader>
          <CardContent className="flex flex-1 flex-col justify-between gap-1.5 px-3 pt-0.5 pb-2.5">
            <div className="flex items-baseline justify-between gap-2">
              <span className="mono tabular-nums whitespace-nowrap text-[18px] font-semibold tracking-tight text-[var(--rh-text-primary)]">
                {host.lastRttMs >= 0 ? `${host.lastRttMs}ms` : '--'}
              </span>
              <span className="whitespace-nowrap text-[11px] text-[var(--rh-text-muted)]">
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

        {/* Card 3: Compute (CPU / Live RAM / Disk%) & Monthly Quota */}
        <Card className="rh-overview-vital-compute flex flex-col" data-testid="host-bw-card">
          <CardHeader className="min-h-[34px] flex-nowrap items-center justify-between gap-1.5 border-b-0 px-3 pt-2.5 pb-1">
            <CardTitle className="min-w-0 truncate text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
              {tOr(
                locale,
                'host.overview.computeQuotaTitle',
                '实时资源与月配额',
                'Resources & Monthly Quota',
              )}
            </CardTitle>
            <div className="flex shrink-0 items-center gap-1">
              {isQuotaWarn && (
                <Badge
                  variant="danger"
                  className="px-1.5 py-0 text-[9.5px]"
                  data-testid="host-quota-warn-badge"
                >
                  {t('host.telemetry.quotaWarnBadge')}
                </Badge>
              )}
              <span
                data-testid="host-bw-pct"
                className={`mono text-[11px] tabular-nums ${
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
          </CardHeader>
          <CardContent className="flex flex-col gap-1.5 px-3 pt-0.5 pb-2.5">
            {/* Compact 3-Resource Strip: CPU / Live RAM / Disk (decorative meter bars so monthly quota remains the primary progressbar) */}
            <div className="grid grid-cols-3 gap-2" data-testid="host-compute-strip">
              <div className="flex min-w-0 flex-col gap-0.5">
                <div className="flex items-center justify-between text-[10px]">
                  <span className="text-[var(--rh-text-muted)]">CPU</span>
                  <span className="mono tabular-nums font-medium text-[var(--rh-text-primary)]">
                    {typeof liveCpuPct === 'number' ? `${Math.round(liveCpuPct)}%` : '--'}
                  </span>
                </div>
                <div
                  aria-hidden="true"
                  className="h-1 w-full overflow-hidden rounded-full bg-[var(--rh-bg-muted)]"
                >
                  <div
                    className="h-full rounded-full transition-[width] duration-200"
                    style={{
                      width: `${typeof liveCpuPct === 'number' ? Math.min(100, Math.max(0, Math.round(liveCpuPct))) : 0}%`,
                      backgroundColor:
                        typeof liveCpuPct === 'number' ? pctFillColor(liveCpuPct) : 'var(--rh-border-strong)',
                    }}
                  />
                </div>
              </div>
              <div className="flex min-w-0 flex-col gap-0.5">
                <div className="flex items-center justify-between text-[10px]">
                  <span className="truncate text-[var(--rh-text-muted)]">
                    {tOr(locale, 'host.overview.ramLabel', '内存', 'RAM')}
                  </span>
                  <span
                    className="mono tabular-nums font-medium text-[var(--rh-text-primary)]"
                    data-testid="host-live-ram-pct"
                  >
                    {typeof liveRamPct === 'number' ? `${liveRamPct}%` : '--'}
                  </span>
                </div>
                <div
                  aria-hidden="true"
                  className="h-1 w-full overflow-hidden rounded-full bg-[var(--rh-bg-muted)]"
                >
                  <div
                    className="h-full rounded-full transition-[width] duration-200"
                    style={{
                      width: `${typeof liveRamPct === 'number' ? liveRamPct : 0}%`,
                      backgroundColor:
                        typeof liveRamPct === 'number' ? pctFillColor(liveRamPct) : 'var(--rh-border-strong)',
                    }}
                  />
                </div>
              </div>
              <div className="flex min-w-0 flex-col gap-0.5">
                <div className="flex items-center justify-between text-[10px]">
                  <span className="truncate text-[var(--rh-text-muted)]">
                    {tOr(locale, 'host.overview.diskLabel', '磁盘', 'Disk')}
                  </span>
                  <span
                    className="mono tabular-nums font-medium text-[var(--rh-text-primary)]"
                    data-testid="host-live-disk-pct"
                  >
                    {typeof liveDiskPct === 'number' ? `${liveDiskPct}%` : '--'}
                  </span>
                </div>
                <div
                  aria-hidden="true"
                  className="h-1 w-full overflow-hidden rounded-full bg-[var(--rh-bg-muted)]"
                >
                  <div
                    className="h-full rounded-full transition-[width] duration-200"
                    style={{
                      width: `${typeof liveDiskPct === 'number' ? liveDiskPct : 0}%`,
                      backgroundColor:
                        typeof liveDiskPct === 'number' ? pctFillColor(liveDiskPct) : 'var(--rh-border-strong)',
                    }}
                  />
                </div>
              </div>
            </div>

            <div className="flex items-center justify-between gap-2 text-[10.5px]">
              <span className="mono tabular-nums font-medium text-[var(--rh-text-primary)]">
                {bwUsed.toFixed(0)} / {bwTotal > 0 ? bwTotal.toFixed(0) : '--'} GB
              </span>
              <span
                data-testid="host-bw-since-boot-note"
                className="truncate text-[10px] text-[var(--rh-text-muted)]"
                title={
                  telemetryMonthGb > 0
                    ? t('host.telemetry.monthUsageLabel')
                    : t('host.overview.bwSinceBoot')
                }
              >
                {telemetryMonthGb > 0
                  ? t('host.telemetry.monthUsageLabel')
                  : t('host.overview.bwSinceBoot')}
              </span>
            </div>
            <Progress value={bwProgressValue} variant={bwVariant} aria-label={t('host.overview.bwLoad')} />
          </CardContent>
        </Card>
      </div>

      {/* Row 2: Adaptive Single-Surface Live Telemetry Card (collapses to 36px bar when telemetry === null) */}
      {telemetry ? (
        <Card data-testid="host-telemetry-card">
          <CardHeader className="flex-nowrap items-center justify-between gap-2 px-3 py-1.5">
            <div className="flex min-w-0 items-center gap-2">
              <CardTitle className="flex min-w-0 items-center gap-1.5 truncate text-[12px]">
                <RadioIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                <span className="truncate">{t('host.telemetry.liveNetCardTitle')}</span>
              </CardTitle>
              <Badge
                variant={telemetry.online ? 'success' : 'danger'}
                className="shrink-0 gap-1 px-1.5 py-0 text-[10px]"
                data-testid="host-telemetry-status-badge"
              >
                {telemetry.online && (
                  <span
                    className="inline-block h-1.5 w-1.5 rounded-full bg-current animate-pulse motion-reduce:animate-none"
                    aria-hidden="true"
                  />
                )}
                <span>
                  {telemetry.online
                    ? t('host.telemetry.liveBadge')
                    : t('host.telemetry.offlineBadge')}
                </span>
              </Badge>
            </div>
            <div className="flex shrink-0 flex-wrap items-center gap-1">
              {telemetry.agentVersion && (
                <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                  {stripCjkInMono(telemetry.agentVersion)}
                </Badge>
              )}
              {safePanelUrl && (
                <Button
                  size="xs"
                  variant="ghost"
                  title={t('probeHub.cfsm.openPanelTooltip')}
                  aria-label={t('probeHub.cfsm.openPanelBtn')}
                  data-testid="host-open-panel-web-btn"
                  onClick={() => void openExternalPanelUrl(safePanelUrl)}
                >
                  <ExternalLinkIcon className="h-3 w-3" />
                  <span>{t('probeHub.cfsm.openPanelBtn')}</span>
                </Button>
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
          <CardContent className="px-3 py-2">
            <div className="rh-overview-telemetry-grid">
              <div className="rh-overview-telemetry-metrics text-[11.5px]">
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
                  <span
                    className="mono tabular-nums text-[var(--rh-text-secondary)]"
                    data-testid="host-telemetry-uptime"
                  >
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
                {hubDisconnected && (
                  <span
                    className="text-[10px] leading-tight text-[var(--rh-warning)]"
                    data-testid="host-telemetry-hub-hint"
                  >
                    {t('host.telemetry.hubDisconnectedHint')}
                  </span>
                )}
              </div>

              <TelemetrySparkline
                borderless
                points={telemetry.sparkline}
                carrierRttMs={telemetry.carrierRttMs}
                locale={locale}
                data-testid="host-telemetry-sparkline"
              />
            </div>
          </CardContent>
        </Card>
      ) : (
        <div
          className="flex min-h-[36px] flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-3 py-1.5 text-[11px]"
          data-testid="host-telemetry-card"
        >
          <div className="flex min-w-0 flex-wrap items-center gap-2" data-testid="host-telemetry-empty">
            <RadioIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
            <Badge
              variant="neutral"
              className="shrink-0 px-1.5 py-0 text-[10px]"
              data-testid="host-telemetry-status-badge"
            >
              {t('host.telemetry.noDataTitle')}
            </Badge>
            <span className="truncate text-[var(--rh-text-muted)]">{t('host.telemetry.noDataHint')}</span>
            {hubDisconnected && (
              <span
                className="text-[10.5px] text-[var(--rh-warning)]"
                data-testid="host-telemetry-hub-hint"
              >
                {t('host.telemetry.hubDisconnectedHint')}
              </span>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-1">
            {safePanelUrl && (
              <Button
                size="xs"
                variant="ghost"
                title={t('probeHub.cfsm.openPanelTooltip')}
                aria-label={t('probeHub.cfsm.openPanelBtn')}
                data-testid="host-open-panel-web-btn"
                onClick={() => void openExternalPanelUrl(safePanelUrl)}
              >
                <ExternalLinkIcon className="h-3 w-3" />
                <span>{t('probeHub.cfsm.openPanelBtn')}</span>
              </Button>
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
        </div>
      )}

      {/* Row 3: 2-Col Container-Aware Inspector Split (System & Container Profile | IPQuality & Unlock) */}
      <div className="rh-overview-split">
        <Card data-testid="host-facts-card">
          <CardHeader className="flex-nowrap items-center justify-between gap-2 px-3 py-2">
            <CardTitle className="min-w-0 truncate text-[12.5px]">{t('host.overview.factsTitle')}</CardTitle>
            {facts.serviceManager ? (
              <Badge
                variant={facts.serviceManager === 'none' ? 'warning' : 'neutral'}
                className="mono shrink-0 px-1.5 py-0 text-[10px]"
                data-testid="host-service-manager-badge"
              >
                {stripCjkInMono(facts.serviceManager)}
              </Badge>
            ) : isStageProbing && !hasFacts ? (
              <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-[var(--rh-primary)]" />
            ) : null}
          </CardHeader>
          <CardContent className="flex flex-col gap-1.5 px-3 py-2.5 text-[11.5px]">
            {facts.dnsWarning && (
              <Alert variant="warning" className="py-1.5 text-[11px]" data-testid="host-dns-warning">
                <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0" />
                <span className="min-w-0 flex-1">{facts.dnsWarning}</span>
              </Alert>
            )}

            {(() => {
              const virtTag = (facts.virt || 'unknown').toUpperCase();
              const virtOsText = hasFacts
                ? stripCjkInMono(`${virtTag} | ${facts.os || 'Unknown Linux'}`)
                : '--';
              const swapText =
                typeof facts.swapTotalMB === 'number' && facts.swapTotalMB > 0
                  ? ` | Swap ${facts.swapUsedMB ?? 0}/${facts.swapTotalMB} MB`
                  : '';
              const diskText =
                factsDiskTotalGb > 0
                  ? ` | Disk ${factsDiskUsedGb.toFixed(1)}/${factsDiskTotalGb.toFixed(1)} GB`
                  : '';
              const cpuRamText =
                hasFacts && (facts.cpuCores || effectiveRamTotalMb > 0 || factsDiskTotalGb > 0)
                  ? stripCjkInMono(
                      `${facts.cpuCores || '--'} vCPU | ${effectiveRamUsedMb}/${effectiveRamTotalMb} MB${swapText}${diskText}`,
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
              const showEmptyShimmer = isStageProbing && !hasFacts;

              return (
                <>
                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.overview.virtOs')}</span>
                    {showEmptyShimmer ? (
                      <div className="ml-auto h-3.5 w-32 animate-pulse rounded bg-[var(--rh-bg-muted)]" />
                    ) : (
                      <span
                        title={virtOsText}
                        className="mono truncate text-right font-medium text-[var(--rh-text-primary)]"
                        data-testid="host-virt-os-value"
                      >
                        {virtOsText}
                      </span>
                    )}
                  </div>

                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.overview.cpuRam')}</span>
                    {showEmptyShimmer ? (
                      <div className="ml-auto h-3.5 w-40 animate-pulse rounded bg-[var(--rh-bg-muted)]" />
                    ) : (
                      <span
                        title={facts.cpuModel ? `${facts.cpuModel} · ${cpuRamText}` : cpuRamText}
                        className="mono truncate text-right text-[var(--rh-text-secondary)]"
                        data-testid="host-cpu-ram-value"
                      >
                        {cpuRamText}
                      </span>
                    )}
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
                    {showEmptyShimmer ? (
                      <div className="ml-auto h-3.5 w-36 animate-pulse rounded bg-[var(--rh-bg-muted)]" />
                    ) : (
                      <span
                        title={kernelBbrText}
                        className="mono truncate text-right text-[var(--rh-text-secondary)]"
                      >
                        {kernelBbrText}
                      </span>
                    )}
                  </div>

                  <div className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3">
                    <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.facts.publicEgress')}</span>
                    <div className="flex min-w-0 items-center justify-end gap-1.5">
                      {isNat && (
                        <Badge
                          variant="warning"
                          className="mono shrink-0 px-1.5 py-0 text-[10px]"
                          data-testid="host-nat-badge"
                        >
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
                      {egressSummary && (
                        <button
                          type="button"
                          aria-label={tOr(locale, 'host.overview.copyTarget', '复制连接地址', 'Copy address')}
                          title={
                            copiedEgress
                              ? tOr(locale, 'host.overview.copied', '已复制', 'Copied')
                              : tOr(locale, 'host.overview.copyTarget', '复制连接地址', 'Copy address')
                          }
                          data-testid="host-copy-egress-btn"
                          onClick={() => {
                            void copyTextSafe(publicV4 || publicV6).then((ok) => {
                              if (!ok) return;
                              setCopiedEgress(true);
                              window.setTimeout(() => setCopiedEgress(false), 1400);
                            });
                          }}
                          className="inline-flex h-4 w-4 shrink-0 cursor-pointer items-center justify-center rounded text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
                        >
                          {copiedEgress ? (
                            <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
                          ) : (
                            <CopyIcon className="h-2.5 w-2.5" />
                          )}
                        </button>
                      )}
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
                      <span className="shrink-0 text-[var(--rh-text-muted)]">
                        {t('host.route.consoleUrlLabel')}
                      </span>
                      <div className="flex min-w-0 items-center justify-end gap-1.5">
                        {safeConsoleUrl ? (
                          <button
                            type="button"
                            data-testid="host-console-url-link"
                            title={tOr(
                              locale,
                              'host.overview.openConsoleTooltip',
                              '在浏览器中打开云商控制台',
                              'Open provider console in browser',
                            )}
                            onClick={() => void openExternalPanelUrl(safeConsoleUrl)}
                            className="mono inline-flex min-w-0 cursor-pointer items-center gap-1 truncate text-[11px] text-[var(--rh-brand-text)] hover:underline"
                          >
                            <ExternalLinkIcon className="h-3 w-3 shrink-0" />
                            <span className="truncate">{stripCjkInMono(safeConsoleUrl)}</span>
                          </button>
                        ) : host.consoleUrl ? (
                          <span
                            data-testid="host-console-url-plain"
                            className="truncate text-[11px] text-[var(--rh-text-muted)]"
                          >
                            {host.consoleUrl}
                          </span>
                        ) : null}
                        {host.consoleNote && (
                          <span className="truncate text-[11px] text-[var(--rh-text-muted)]">
                            {host.consoleNote}
                          </span>
                        )}
                      </div>
                    </div>
                  )}

                  {host.notes?.trim() && (
                    <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
                      <span className="shrink-0 text-[var(--rh-text-muted)]">{t('host.add.notes')}</span>
                      <span
                        title={host.notes}
                        data-testid="host-notes-value"
                        className="truncate text-right text-[11px] text-[var(--rh-text-secondary)]"
                      >
                        {host.notes}
                      </span>
                    </div>
                  )}
                </>
              );
            })()}

            <div className="mt-1 flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] pt-2">
              <div className="flex min-w-0 items-center gap-1.5">
                <KeyRoundIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                {host.credRef ? (
                  <span className="mono truncate text-[11px] text-[var(--rh-text-secondary)]">
                    {stripCjkInMono(host.credRef)}
                  </span>
                ) : (
                  <span className="truncate text-[11px] text-[var(--rh-text-muted)]">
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
          <CardHeader className="flex-nowrap items-center justify-between gap-2 px-3 py-2">
            <CardTitle className="flex min-w-0 items-center gap-1.5 truncate text-[12.5px]">
              <GlobeIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
              <span className="truncate">{t('host.ipq.cardTitle')}</span>
            </CardTitle>
            <Badge variant="primary" className="shrink-0" data-testid="host-ipq-unlock-count">
              {tOr(
                locale,
                'host.overview.unlockTestedDynamic',
                '{{tested}}/{{total}} 已检测',
                '{{tested}}/{{total}} tested',
                { tested: unlockTestedCount, total: unlockTotalCount },
              )}
            </Badge>
          </CardHeader>
          <CardContent className="flex flex-col gap-2 px-3 py-2.5">
            {/* Egress Classification & Blacklist Summary (hidden when completely empty -> 0 dead vertical gap) */}
            {hasIpqMetaBadges && (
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
            )}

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
                      className="flex items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 px-2 py-0.5 text-[11px]"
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

            {/* AI & Streaming Unlock Matrix (nested container-responsive 3/2/1-col grid) */}
            {unlockList.length === 0 && !isStageProbing ? (
              <div className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 p-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--rh-text-muted)]">
                  <span>
                    {tOr(
                      locale,
                      'host.overview.unprobedUnlockPrompt',
                      '尚未检测 IP 质量与流媒体解锁',
                      'IP quality & streaming unlock not checked yet',
                    )}
                  </span>
                  {onRunReadOnlyAudit && (
                    <Button
                      size="xs"
                      variant="outline"
                      disabled={auditing || probing}
                      onClick={onRunReadOnlyAudit}
                    >
                      <ShieldCheckIcon className="h-3 w-3" />
                      <span>{t('host.pipeline.readOnlyAuditBtn')}</span>
                    </Button>
                  )}
                </div>
                <div className="flex flex-wrap items-center gap-1">
                  {canonicalServices.map((svc) => (
                    <span
                      key={svc}
                      className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-1.5 py-0.5 text-[10.5px] text-[var(--rh-text-muted)]"
                    >
                      {svc}
                    </span>
                  ))}
                </div>
              </div>
            ) : (
              <div className="rh-overview-unlock-wrap">
                <div className="rh-overview-unlock-grid">
                  {displayedServices.map((svc) => {
                    const found = unlockList.find((u) => u.service === svc);
                    const norm = (found?.status || '').toLowerCase();
                    const unlocked = norm === 'unlocked' || norm === 'yes' || norm === 'pass';
                    const blocked = norm === 'blocked' || norm === 'no' || norm === 'fail';
                    const statusDisplay = found
                      ? unlocked && found.region
                        ? found.region
                        : `${unlockStatusLabel(found.status)}${found.region ? `:${found.region}` : ''}`
                      : unlockStatusLabel(undefined);
                    return (
                      <div
                        key={svc}
                        title={
                          found
                            ? `${svc}: ${unlockStatusLabel(found.status)}${found.region ? ` (${found.region})` : ''}`
                            : `${svc}: ${unlockStatusLabel(undefined)}`
                        }
                        className="flex min-w-0 items-center justify-between gap-1 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-2 py-1"
                      >
                        <span className="truncate text-[11px] font-medium text-[var(--rh-text-primary)]">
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
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      {/* Row 4: Optional Incremental Step 5 Speedtest v1 Summary Card */}
      {speedtest && Array.isArray(speedtest.protocols) && speedtest.protocols.length > 0 && (
        <Card data-testid="host-speedtest-v1-card">
          <CardHeader className="flex-nowrap items-center justify-between gap-2 px-3 py-1.5">
            <CardTitle className="flex items-center gap-1.5 text-[12px]">
              <GaugeIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span>{t('host.speedtest.cardTitle')}</span>
            </CardTitle>
            <div className="flex flex-wrap items-center gap-1.5">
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
          <CardContent className="rh-overview-speedtest-grid px-3 py-2 text-[11.5px]">
            {speedtest.protocols.map((p) => (
              <div
                key={p.protocol}
                className="flex min-w-0 items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-1.5"
              >
                <span className="mono truncate font-medium text-[var(--rh-text-primary)]">
                  {stripCjkInMono(p.protocol)}
                </span>
                <span
                  className={`${p.reachable ? 'mono ' : ''}shrink-0 whitespace-nowrap text-[11px] text-[var(--rh-text-secondary)]`}
                >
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

export const HostOverviewTab = memo(HostOverviewTabImpl);
