import {
  ActivityIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  BotIcon,
  CheckIcon,
  CopyIcon,
  CpuIcon,
  ExternalLinkIcon,
  FolderOpenIcon,
  HardDriveIcon,
  InfoIcon,
  PlayIcon,
  ServerIcon,
  Share2Icon,
  TerminalIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useId, useMemo, useState } from 'react';
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Progress,
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
} from '@/components/ui';
import { hasCjk, resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';
import { formatBps, formatUptimeShort } from '@/lib/probe-types';
import { AnimatedMetric } from './AnimatedMetric';
import {
  buildSvgAreaPath,
  buildSvgLinePath,
  formatBytesCompact,
  formatDiskSpec,
  formatMemSpec,
  formatShortTime,
  getCpuNetSparklinePoints,
  getRttSparklinePoints,
  getSvgLastPoint,
  openExternalUrl,
  type MonitorItem,
} from './monitorUtils';

export interface MonitorDetailDialogProps {
  item: MonitorItem | null;
  panelUrl?: string;
  locale: string;
  onClose: () => void;
  onOpenHostSsh?: (hostId: string) => void;
  onOpenHostSftp?: (hostId: string) => void;
  onOpenHostOverview?: (hostId: string) => void;
  onRunHostFlow?: (hostId: string) => void;
  onAskAgent?: (item: MonitorItem) => void;
}

function tOr(locale: string, key: string, zh: string, en: string): string {
  const translated = translate(locale, key);
  if (translated !== key) return translated;
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh') ? zh : en;
}

function parseStrictHttpUrl(raw?: string): string | null {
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

function usageVariant(pct: number): 'default' | 'warning' | 'danger' {
  if (pct >= 85) return 'danger';
  if (pct >= 70) return 'warning';
  return 'default';
}

function MultiSeriesRttChart({
  item,
  locale,
}: {
  item: MonitorItem;
  locale: string;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const gradId = useId();
  const w = 660;
  const h = 116;
  // Filter strictly to real positive carrier RTT points so 2s CPU-only ticks never cause false 0ms drops
  const rttPoints = getRttSparklinePoints(item, 48);
  const ctSeries = rttPoints.map((p) => p.CT);
  const cuSeries = rttPoints.map((p) => p.CU);
  const cmSeries = rttPoints.map((p) => p.CM);
  const hasCt = ctSeries.some((v) => v > 0);
  const hasCu = cuSeries.some((v) => v > 0);
  const hasCm = cmSeries.some((v) => v > 0);
  const hasCarrierRtt = rttPoints.length > 0 && (hasCt || hasCu || hasCm);

  const maxRtt = Math.max(
    40,
    ...ctSeries,
    ...cuSeries,
    ...cmSeries,
    item.carrierRttMs.CT,
    item.carrierRttMs.CU,
    item.carrierRttMs.CM,
  );
  const ctPath = hasCt ? buildSvgLinePath(ctSeries, w, h, maxRtt, 8, 10) : '';
  const ctArea = hasCt ? buildSvgAreaPath(ctSeries, w, h, maxRtt, 8, 10) : '';
  const cuPath = hasCu ? buildSvgLinePath(cuSeries, w, h, maxRtt, 8, 10) : '';
  const cmPath = hasCm ? buildSvgLinePath(cmSeries, w, h, maxRtt, 8, 10) : '';
  const primaryRttLast = hasCt
    ? getSvgLastPoint(ctSeries, w, h, maxRtt, 8, 10)
    : hasCu
      ? getSvgLastPoint(cuSeries, w, h, maxRtt, 8, 10)
      : hasCm
        ? getSvgLastPoint(cmSeries, w, h, maxRtt, 8, 10)
        : null;
  const primaryRttColor = hasCt
    ? 'var(--rh-primary)'
    : hasCu
      ? 'var(--rh-success)'
      : 'var(--rh-warning)';

  // When carrier RTT history is absent, render a compact 1-line summary instead of duplicating CpuNetChart below.
  if (!hasCarrierRtt) {
    return (
      <div
        className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-2 text-[11.5px]"
        data-testid="monitor-detail-rtt-chart"
        data-mode="summary"
      >
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-semibold text-[var(--rh-text-primary)]">
            {t('core.monitor.card.carrierRtt')} / {t('core.monitor.card.loss')}
          </span>
          <span className="text-[11px] text-[var(--rh-text-muted)]">
            {tOr(
              locale,
              'core.monitor.detail.carrierRttPending',
              '暂未上报三网延迟序列',
              'No carrier RTT series reported yet',
            )}
          </span>
        </div>
        <div className="mono flex flex-wrap items-center gap-3 text-[11px] tabular-nums">
          <span className="text-[var(--rh-primary)]">
            CT {item.carrierRttMs.CT > 0 ? `${Math.round(item.carrierRttMs.CT)}ms` : '--'}
          </span>
          <span className="text-[var(--rh-success)]">
            CU {item.carrierRttMs.CU > 0 ? `${Math.round(item.carrierRttMs.CU)}ms` : '--'}
          </span>
          <span className="text-[var(--rh-warning)]">
            CM {item.carrierRttMs.CM > 0 ? `${Math.round(item.carrierRttMs.CM)}ms` : '--'}
          </span>
          <span
            className={
              item.lossPct >= 5
                ? 'font-semibold text-[var(--rh-danger)]'
                : 'text-[var(--rh-text-muted)]'
            }
          >
            LOSS <AnimatedMetric value={item.lossPct} format={(v) => `${v.toFixed(1)}%`} />
          </span>
        </div>
      </div>
    );
  }

  return (
    <div
      className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-3"
      data-testid="monitor-detail-rtt-chart"
      data-mode="rtt"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 text-[11.5px]">
        <div className="flex items-center gap-2">
          <span className="font-semibold text-[var(--rh-text-primary)]">
            {t('core.monitor.card.carrierRtt')} / {t('core.monitor.card.loss')}
          </span>
          <span className="mono text-[10px] text-[var(--rh-text-muted)]">{`0-${Math.round(maxRtt)}ms`}</span>
        </div>
        <div className="mono flex flex-wrap items-center gap-3 text-[11px] tabular-nums">
          <span className="text-[var(--rh-primary)]">
            CT{' '}
            {item.carrierRttMs.CT > 0 ? (
              <AnimatedMetric value={item.carrierRttMs.CT} format={(v) => `${Math.round(v)}ms`} />
            ) : (
              '--'
            )}
          </span>
          <span className="text-[var(--rh-success)]">
            CU{' '}
            {item.carrierRttMs.CU > 0 ? (
              <AnimatedMetric value={item.carrierRttMs.CU} format={(v) => `${Math.round(v)}ms`} />
            ) : (
              '--'
            )}
          </span>
          <span className="text-[var(--rh-warning)]">
            CM{' '}
            {item.carrierRttMs.CM > 0 ? (
              <AnimatedMetric value={item.carrierRttMs.CM} format={(v) => `${Math.round(v)}ms`} />
            ) : (
              '--'
            )}
          </span>
          <span
            className={
              item.lossPct >= 5
                ? 'font-semibold text-[var(--rh-danger)]'
                : 'text-[var(--rh-text-muted)]'
            }
          >
            LOSS <AnimatedMetric value={item.lossPct} format={(v) => `${v.toFixed(1)}%`} />
          </span>
        </div>
      </div>

      <div className="relative w-full" style={{ height: h }}>
        <svg
          viewBox={`0 0 ${w} ${h}`}
          preserveAspectRatio="none"
          className="block h-full w-full overflow-visible"
          role="img"
          aria-label="RTT"
          data-mode="rtt"
        >
          <defs>
            <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--rh-primary)" stopOpacity="0.2" />
              <stop offset="100%" stopColor="var(--rh-primary)" stopOpacity="0.01" />
            </linearGradient>
          </defs>
          {[0.25, 0.5, 0.75].map((ratio) => {
            const y = 10 + (h - 20) * ratio;
            return (
              <line
                key={ratio}
                x1={8}
                y1={y}
                x2={w - 8}
                y2={y}
                stroke="var(--rh-border-subtle)"
                strokeDasharray="3 3"
                strokeWidth="1"
                vectorEffect="non-scaling-stroke"
              />
            );
          })}
          {ctArea && <path d={ctArea} fill={`url(#${gradId})`} />}
          {ctPath && (
            <path
              d={ctPath}
              fill="none"
              stroke="var(--rh-primary)"
              strokeWidth="1.8"
              strokeLinecap="round"
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
            />
          )}
          {cuPath && (
            <path
              d={cuPath}
              fill="none"
              stroke="var(--rh-success)"
              strokeWidth="1.5"
              strokeLinecap="round"
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
            />
          )}
          {cmPath && (
            <path
              d={cmPath}
              fill="none"
              stroke="var(--rh-warning)"
              strokeWidth="1.5"
              strokeLinecap="round"
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
            />
          )}
        </svg>
        {primaryRttLast && (
          <span
            aria-hidden="true"
            className="pointer-events-none absolute h-[7px] w-[7px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-[var(--rh-bg-surface)]"
            style={{
              left: `${(primaryRttLast.x / w) * 100}%`,
              top: `${(primaryRttLast.y / h) * 100}%`,
              backgroundColor: primaryRttColor,
            }}
          />
        )}
      </div>
    </div>
  );
}

function CpuNetChart({
  item,
  locale,
}: {
  item: MonitorItem;
  locale: string;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');
  const gradId = useId();
  const w = 660;
  const h = 112;
  // Strictly filter to real CPU/Net points — never pad ping[]-only entries into fake flat lines
  const cpuPoints = getCpuNetSparklinePoints(item, 60);
  const cpuSeries = cpuPoints.map((p) => (typeof p.cpuPct === 'number' ? p.cpuPct : 0));
  const rxSeries = cpuPoints.map((p) => (typeof p.rxBps === 'number' ? p.rxBps : 0));
  const maxCpu = Math.max(25, Math.min(100, Math.ceil(Math.max(0, ...cpuSeries) / 10) * 10));
  const maxRx = Math.max(1024, ...rxSeries);
  const cpuPath = buildSvgLinePath(cpuSeries, w, h, maxCpu, 8, 10);
  const cpuArea = buildSvgAreaPath(cpuSeries, w, h, maxCpu, 8, 10);
  const rxPath = buildSvgLinePath(rxSeries, w, h, maxRx, 8, 10);
  const lastCpuPt = getSvgLastPoint(cpuSeries, w, h, maxCpu, 8, 10);

  return (
    <div
      className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-3"
      data-testid="monitor-detail-cpu-chart"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 text-[11.5px]">
        <div className="flex items-center gap-2">
          <span className="font-semibold text-[var(--rh-text-primary)]">
            {t('core.monitor.card.cpu')} / {t('core.monitor.card.network')}
          </span>
          <span className="mono text-[10px] text-[var(--rh-text-muted)]">{`0-${maxCpu}%`}</span>
        </div>
        <div className="mono flex items-center gap-3 text-[11px] tabular-nums">
          <span className="text-[var(--rh-primary)]">
            CPU <AnimatedMetric value={item.cpuPct} format={(v) => `${v.toFixed(1)}%`} />
          </span>
          <span className="inline-flex items-center gap-0.5 text-[var(--rh-success)]">
            <ArrowDownIcon className="h-3 w-3" />
            <AnimatedMetric value={item.netRxBps} format={(v) => formatBps(v)} />
          </span>
          <span className="inline-flex items-center gap-0.5 text-[var(--rh-brand-text)]">
            <ArrowUpIcon className="h-3 w-3" />
            <AnimatedMetric value={item.netTxBps} format={(v) => formatBps(v)} />
          </span>
        </div>
      </div>

      {cpuPoints.length >= 1 ? (
        <div className="relative w-full" style={{ height: h }}>
          <svg
            viewBox={`0 0 ${w} ${h}`}
            preserveAspectRatio="none"
            className="block h-full w-full overflow-visible"
            role="img"
            aria-label="CPU"
          >
            <defs>
              <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="var(--rh-primary)" stopOpacity="0.24" />
                <stop offset="100%" stopColor="var(--rh-primary)" stopOpacity="0.01" />
              </linearGradient>
            </defs>
            {[0.25, 0.5, 0.75].map((ratio) => {
              const y = 10 + (h - 20) * ratio;
              return (
                <line
                  key={ratio}
                  x1={8}
                  y1={y}
                  x2={w - 8}
                  y2={y}
                  stroke="var(--rh-border-subtle)"
                  strokeDasharray="3 3"
                  strokeWidth="1"
                  vectorEffect="non-scaling-stroke"
                />
              );
            })}
            {cpuArea && <path d={cpuArea} fill={`url(#${gradId})`} />}
            {cpuPath && (
              <path
                d={cpuPath}
                fill="none"
                stroke="var(--rh-primary)"
                strokeWidth="1.8"
                strokeLinecap="round"
                strokeLinejoin="round"
                vectorEffect="non-scaling-stroke"
              />
            )}
            {rxSeries.some((v) => v > 0) && rxPath && (
              <path
                d={rxPath}
                fill="none"
                stroke="var(--rh-success)"
                strokeDasharray="4 2"
                strokeWidth="1.4"
                strokeLinecap="round"
                strokeLinejoin="round"
                vectorEffect="non-scaling-stroke"
              />
            )}
          </svg>
          {lastCpuPt && (
            <span
              aria-hidden="true"
              className="pointer-events-none absolute h-[7px] w-[7px] -translate-x-1/2 -translate-y-1/2 rounded-full bg-[var(--rh-primary)] ring-2 ring-[var(--rh-bg-surface)]"
              style={{
                left: `${(lastCpuPt.x / w) * 100}%`,
                top: `${(lastCpuPt.y / h) * 100}%`,
              }}
            />
          )}
          <span className="mono pointer-events-none absolute left-1.5 top-0.5 text-[9.5px] text-[var(--rh-text-muted)]/80">
            {`${maxCpu}%`}
          </span>
          <span className="mono pointer-events-none absolute bottom-0.5 left-1.5 text-[9.5px] text-[var(--rh-text-muted)]/80">
            0%
          </span>
        </div>
      ) : (
        <div className="grid grid-cols-3 gap-2 pt-1">
          <div className="flex flex-col gap-1">
            <div className="flex justify-between text-[11px]">
              <span className="text-[var(--rh-text-muted)]">{t('core.monitor.card.cpu')}</span>
              <span className="mono">
                <AnimatedMetric value={item.cpuPct} format={(v) => `${Math.round(v)}%`} />
              </span>
            </div>
            <Progress value={Math.min(100, Math.round(item.cpuPct))} />
          </div>
          <div className="flex flex-col gap-1">
            <div className="flex justify-between text-[11px]">
              <span className="text-[var(--rh-text-muted)]">{t('core.monitor.card.memory')}</span>
              <span className="mono">
                <AnimatedMetric value={item.memPct} format={(v) => `${Math.round(v)}%`} />
              </span>
            </div>
            <Progress value={Math.min(100, Math.round(item.memPct))} />
          </div>
          <div className="flex flex-col gap-1">
            <div className="flex justify-between text-[11px]">
              <span className="text-[var(--rh-text-muted)]">{t('core.monitor.card.disk')}</span>
              <span className="mono">
                <AnimatedMetric value={item.diskUsedPct} format={(v) => `${Math.round(v)}%`} />
              </span>
            </div>
            <Progress value={Math.min(100, Math.round(item.diskUsedPct))} />
          </div>
        </div>
      )}

      {item.isSharedContainer && (
        <div
          data-testid="monitor-container-cpu-hint"
          className="flex items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]/75 px-2 py-1 text-[11px] text-[var(--rh-text-muted)]"
        >
          <InfoIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
          <span>
            {isZh
              ? `共享容器环境（${item.virt || 'container'}）下 /proc/stat 可能反映宿主机波动，不代表当前容器满载。`
              : `Shared container (${item.virt || 'container'}) /proc/stat may reflect physical host load rather than container saturation.`}
          </span>
        </div>
      )}
    </div>
  );
}

export function MonitorDetailDialog({
  item,
  panelUrl,
  locale,
  onClose,
  onOpenHostSsh,
  onOpenHostSftp,
  onOpenHostOverview,
  onRunHostFlow,
  onAskAgent,
}: MonitorDetailDialogProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [tab, setTab] = useState<'overview' | 'facts' | 'nodes'>('overview');
  const [copiedIp, setCopiedIp] = useState(false);

  const itemKey = item?.key ?? '';
  useEffect(() => {
    setTab('overview');
    setCopiedIp(false);
  }, [itemKey]);

  const safePanelUrl = parseStrictHttpUrl(panelUrl);
  const safeConsoleUrl = parseStrictHttpUrl(item?.hostRecord?.consoleUrl);
  const hostNotes = item?.hostRecord?.notes?.trim() ?? '';

  const factsRows = useMemo(() => {
    if (!item) return [];
    const regionProvider = [item.region, item.provider].filter(Boolean).join(' · ') || '--';
    return [
      { label: t('core.monitor.detail.factOs'), val: item.os || '--', mono: !hasCjk(item.os) },
      { label: t('core.monitor.detail.factArch'), val: item.arch || '--', mono: true },
      { label: t('core.monitor.detail.factIp'), val: item.ip || '--', mono: true },
      { label: t('core.monitor.detail.factRegion'), val: regionProvider, mono: false },
      {
        label: t('core.monitor.detail.factCpuCores'),
        val: item.cpuCores > 0 ? t('core.monitor.card.cores', { count: item.cpuCores }) : '--',
        mono: false,
      },
      {
        label: t('core.monitor.detail.factMemorySpec'),
        val: formatMemSpec(item.memUsedMb, item.memTotalMb),
        mono: true,
      },
      {
        label: t('core.monitor.detail.factDiskSpec'),
        val: formatDiskSpec(item.diskUsedGb, item.diskTotalGb, item.diskUsedPct),
        mono: true,
      },
      {
        label: t('core.monitor.detail.factAgentVer'),
        val: item.agentVersion || '--',
        mono: true,
      },
      {
        label: t('core.monitor.detail.factLastReport'),
        val: formatShortTime(item.lastReportAt),
        mono: true,
      },
      {
        label: t('core.monitor.card.uptime'),
        val: item.uptimeSec > 0 ? formatUptimeShort(item.uptimeSec) : '--',
        mono: true,
      },
    ];
  }, [item, locale]);

  const handleCopyIp = (rawIp: string) => {
    const clean = rawIp.trim();
    if (!clean || typeof navigator === 'undefined' || !navigator.clipboard?.writeText) return;
    void navigator.clipboard
      .writeText(clean)
      .then(() => {
        setCopiedIp(true);
        window.setTimeout(() => setCopiedIp(false), 1400);
      })
      .catch(() => {});
  };

  return (
    <Dialog
      open={Boolean(item)}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <DialogPopup
        className="flex max-h-[86vh] w-[94vw] max-w-[780px] flex-col overflow-hidden"
        closeLabel={t('core.agent.drawer.close')}
        data-testid="monitor-detail-dialog"
      >
        {item && (
          <>
            <DialogHeader className="pb-2">
              <div className="flex flex-wrap items-center gap-2">
                <DialogTitle className="flex items-center gap-2">
                  <ActivityIcon className="h-4 w-4 text-[var(--rh-primary)]" />
                  <span>{item.name}</span>
                </DialogTitle>
                <Badge variant={item.online ? 'success' : 'danger'}>
                  {item.online ? t('core.monitor.card.online') : t('core.monitor.card.offline')}
                </Badge>
                {!item.bound && (
                  <Badge variant="warning">{t('core.monitor.card.unboundBadge')}</Badge>
                )}
                {item.agentVersion && (
                  <Badge variant="neutral" className="mono text-[10px]">
                    {stripCjkInMono(item.agentVersion)}
                  </Badge>
                )}
              </div>
              <DialogDescription className="flex flex-wrap items-center gap-2">
                {item.ip && (
                  <button
                    type="button"
                    data-testid="monitor-detail-copy-ip-btn"
                    aria-label={tOr(
                      locale,
                      'core.monitor.detail.copyIp',
                      '复制 IP 地址',
                      'Copy IP address',
                    )}
                    title={
                      copiedIp
                        ? tOr(locale, 'host.overview.copied', '已复制', 'Copied')
                        : tOr(
                            locale,
                            'core.monitor.detail.copyIp',
                            '复制 IP 地址',
                            'Copy IP address',
                          )
                    }
                    onClick={() => handleCopyIp(item.ip)}
                    className="inline-flex cursor-pointer items-center gap-1 rounded px-1 py-0.5 text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
                  >
                    <span className="mono">{stripCjkInMono(item.ip)}</span>
                    {copiedIp ? (
                      <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
                    ) : (
                      <CopyIcon className="h-2.5 w-2.5 opacity-70" />
                    )}
                  </button>
                )}
                {item.region && <span>· {item.region}</span>}
                {item.provider && <span>· {item.provider}</span>}
                {item.lastReportAt && (
                  <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                    · SYNC {formatShortTime(item.lastReportAt)}
                  </span>
                )}
              </DialogDescription>
            </DialogHeader>

            <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 py-3 text-[12px]">
              {!item.bound && (
                <Alert variant="warning">
                  <AlertDescription>{t('core.monitor.detail.unboundNotice')}</AlertDescription>
                </Alert>
              )}

              {/* Unified Single <Tabs> Root for Proper ARIA Linkage & Keyboard Nav */}
              <Tabs
                value={tab}
                onValueChange={(v) => setTab(v as 'overview' | 'facts' | 'nodes')}
                className="flex flex-col gap-3"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <TabsList variant="segmented" aria-label={t('core.monitor.detail.title')}>
                    <TabsTab
                      value="overview"
                      variant="segmented"
                      data-testid="monitor-detail-tab-overview"
                    >
                      {t('core.monitor.detail.tabOverview')}
                    </TabsTab>
                    <TabsTab
                      value="facts"
                      variant="segmented"
                      data-testid="monitor-detail-tab-facts"
                    >
                      {t('core.monitor.detail.tabFacts')}
                    </TabsTab>
                    <TabsTab
                      value="nodes"
                      variant="segmented"
                      data-testid="monitor-detail-tab-nodes"
                    >
                      {t('core.monitor.detail.tabNodes')} ({item.nodes.length})
                    </TabsTab>
                  </TabsList>

                  <div className="flex flex-wrap items-center gap-1.5">
                    {item.bound && item.hostId && onOpenHostSsh && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="monitor-detail-ssh-btn"
                        onClick={() => {
                          onClose();
                          onOpenHostSsh(item.hostId as string);
                        }}
                      >
                        <TerminalIcon className="h-3 w-3" />
                        <span>{t('core.monitor.detail.openSshBtn')}</span>
                      </Button>
                    )}
                    {item.bound && item.hostId && onOpenHostSftp && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="monitor-detail-sftp-btn"
                        onClick={() => {
                          onClose();
                          onOpenHostSftp(item.hostId as string);
                        }}
                      >
                        <FolderOpenIcon className="h-3 w-3" />
                        <span>{t('core.monitor.detail.openSftpBtn')}</span>
                      </Button>
                    )}
                    {item.bound && item.hostId && onRunHostFlow && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="monitor-detail-flow-btn"
                        onClick={() => {
                          onClose();
                          onRunHostFlow(item.hostId as string);
                        }}
                      >
                        <PlayIcon className="h-3 w-3" />
                        <span>{t('core.monitor.detail.runFlowBtn')}</span>
                      </Button>
                    )}
                    {onAskAgent && (
                      <Button
                        type="button"
                        size="xs"
                        variant="agent"
                        data-testid="monitor-detail-agent-btn"
                        onClick={() => {
                          onClose();
                          onAskAgent(item);
                        }}
                      >
                        <BotIcon className="h-3 w-3" />
                        <span>{t('core.monitor.detail.askAgentBtn')}</span>
                      </Button>
                    )}
                  </div>
                </div>

                <TabsPanel value="overview" className="flex flex-col gap-2.5">
                  {/* Live Metrics 4-tile summary with cohesive semantic Progress bars */}
                  <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                    <div className="flex flex-col justify-between gap-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-2.5">
                      <div className="flex items-center justify-between text-[11px] text-[var(--rh-text-muted)]">
                        <span className="flex items-center gap-1">
                          <span>{t('core.monitor.card.cpu')}</span>
                          {item.isSharedContainer && (
                            <span
                              className="mono rounded bg-[var(--rh-bg-surface)] px-1 text-[9.5px] text-[var(--rh-text-muted)]"
                              title={
                                resolveEffectiveLocale(locale).toLowerCase().startsWith('zh')
                                  ? '共享容器环境下 /proc/stat 可能反映宿主机波动'
                                  : 'Shared container /proc/stat may reflect physical host load'
                              }
                            >
                              {stripCjkInMono(item.virt || 'container')}
                            </span>
                          )}
                        </span>
                        <CpuIcon className="h-3 w-3" />
                      </div>
                      <div className="mono text-[15px] font-semibold">
                        <AnimatedMetric value={item.cpuPct} format={(v) => `${v.toFixed(1)}%`} />
                      </div>
                      <Progress
                        value={Math.min(100, Math.round(item.cpuPct))}
                        variant={item.isSharedContainer ? 'default' : usageVariant(item.cpuPct)}
                      />
                    </div>

                    <div className="flex flex-col justify-between gap-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-2.5">
                      <div className="flex items-center justify-between text-[11px] text-[var(--rh-text-muted)]">
                        <span>{t('core.monitor.card.memory')}</span>
                        <ServerIcon className="h-3 w-3" />
                      </div>
                      <div className="flex items-baseline justify-between gap-1">
                        <span className="mono text-[15px] font-semibold">
                          <AnimatedMetric value={item.memPct} format={(v) => `${v.toFixed(1)}%`} />
                        </span>
                        <span className="mono truncate text-[10px] text-[var(--rh-text-muted)]">
                          <AnimatedMetric
                            value={item.memUsedMb}
                            format={(v) => formatMemSpec(v, item.memTotalMb)}
                          />
                        </span>
                      </div>
                      <Progress
                        value={Math.min(100, Math.round(item.memPct))}
                        variant={usageVariant(item.memPct)}
                      />
                    </div>

                    <div className="flex flex-col justify-between gap-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-2.5">
                      <div className="flex items-center justify-between text-[11px] text-[var(--rh-text-muted)]">
                        <span>{t('core.monitor.card.disk')}</span>
                        <HardDriveIcon className="h-3 w-3" />
                      </div>
                      <div className="flex items-baseline justify-between gap-1">
                        <span className="mono text-[15px] font-semibold">
                          <AnimatedMetric
                            value={item.diskUsedPct}
                            format={(v) => `${Math.round(v)}%`}
                          />
                        </span>
                        <span className="mono truncate text-[10px] text-[var(--rh-text-muted)]">
                          {formatDiskSpec(item.diskUsedGb, item.diskTotalGb, item.diskUsedPct)}
                        </span>
                      </div>
                      <Progress
                        value={Math.min(100, Math.round(item.diskUsedPct))}
                        variant={usageVariant(item.diskUsedPct)}
                      />
                    </div>

                    <div className="flex flex-col justify-between gap-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-2.5">
                      <div className="flex items-center justify-between text-[11px] text-[var(--rh-text-muted)]">
                        <span className="truncate">{t('core.monitor.card.monthlyTraffic')}</span>
                        {item.monthlyQuotaGb > 0 && (
                          <span
                            className={`mono text-[10px] ${
                              item.quotaWarn ? 'font-semibold text-[var(--rh-danger)]' : ''
                            }`}
                          >
                            {item.quotaPct}%
                          </span>
                        )}
                      </div>
                      <div className="flex items-baseline justify-between gap-1">
                        <span className="mono text-[14px] font-semibold">
                          <AnimatedMetric
                            value={item.monthRxBytes + item.monthTxBytes}
                            format={(v) => formatBytesCompact(v)}
                          />
                        </span>
                        <span className="mono truncate text-[10px] text-[var(--rh-text-muted)]">
                          {item.monthlyQuotaGb > 0 ? `/ ${item.monthlyQuotaGb} GB` : '--'}
                        </span>
                      </div>
                      <Progress
                        value={item.monthlyQuotaGb > 0 ? Math.min(100, item.quotaPct) : 0}
                        variant={
                          item.quotaWarn || item.quotaPct >= 90
                            ? 'danger'
                            : item.quotaPct >= 75
                              ? 'warning'
                              : 'default'
                        }
                      />
                    </div>
                  </div>

                  <MultiSeriesRttChart item={item} locale={locale} />
                  <CpuNetChart item={item} locale={locale} />
                </TabsPanel>

                <TabsPanel value="facts" className="flex flex-col gap-3">
                  <div
                    className="grid grid-cols-1 gap-2 sm:grid-cols-2"
                    data-testid="monitor-detail-facts-grid"
                  >
                    {factsRows.map((row) => (
                      <div
                        key={row.label}
                        className="flex flex-col gap-0.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-3 py-2"
                      >
                        <span className="text-[11px] text-[var(--rh-text-muted)]">{row.label}</span>
                        <span
                          className={`${row.mono ? 'mono ' : ''}truncate text-[12.5px] font-medium text-[var(--rh-text-primary)]`}
                        >
                          {row.mono ? stripCjkInMono(row.val) : row.val}
                        </span>
                      </div>
                    ))}

                    {safeConsoleUrl && (
                      <div className="flex flex-col gap-0.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-3 py-2">
                        <span className="text-[11px] text-[var(--rh-text-muted)]">
                          {t('host.route.consoleUrlLabel')}
                        </span>
                        <button
                          type="button"
                          data-testid="monitor-detail-console-url-link"
                          onClick={() => void openExternalUrl(safeConsoleUrl)}
                          className="mono inline-flex min-w-0 cursor-pointer items-center gap-1 truncate text-left text-[12px] font-medium text-[var(--rh-brand-text)] hover:underline"
                        >
                          <ExternalLinkIcon className="h-3 w-3 shrink-0" />
                          <span className="truncate">{stripCjkInMono(safeConsoleUrl)}</span>
                        </button>
                      </div>
                    )}

                    {hostNotes && (
                      <div className="flex flex-col gap-0.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-3 py-2">
                        <span className="text-[11px] text-[var(--rh-text-muted)]">
                          {t('host.add.notes')}
                        </span>
                        <span
                          data-testid="monitor-detail-host-notes"
                          className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]"
                          title={hostNotes}
                        >
                          {hostNotes}
                        </span>
                      </div>
                    )}
                  </div>

                  {item.tags.length > 0 && (
                    <div className="flex flex-wrap items-center gap-1.5">
                      {item.tags.map((tag) => (
                        <Badge key={tag} variant="neutral" className="text-[10.5px]">
                          {tag}
                        </Badge>
                      ))}
                    </div>
                  )}
                </TabsPanel>

                <TabsPanel value="nodes" className="flex flex-col gap-2">
                  {item.nodes.length === 0 ? (
                    <div className="rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-subtle)] py-8 text-center text-[11.5px] text-[var(--rh-text-muted)]">
                      {t('core.monitor.detail.nodesEmpty')}
                    </div>
                  ) : (
                    item.nodes.map((node) => (
                      <div
                        key={node.id}
                        className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-3 py-2"
                      >
                        <div className="flex min-w-0 items-center gap-2">
                          <Share2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                          <div className="min-w-0">
                            <div className="truncate font-medium text-[var(--rh-text-primary)]">
                              {node.name}
                            </div>
                            <div className="mono truncate text-[10.5px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(`${node.protocol.toUpperCase()} · ${node.server}:${node.port}`)}
                            </div>
                          </div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <Badge variant="primary" className="mono text-[10px]">
                            {stripCjkInMono(node.tier)}
                          </Badge>
                          {node.throughputMbps > 0 && (
                            <Badge variant="success" className="mono text-[10px]">
                              {`${node.throughputMbps.toFixed(1)} Mbps`}
                            </Badge>
                          )}
                          {node.rttMs > 0 && (
                            <Badge variant="neutral" className="mono text-[10px]">
                              {`${node.rttMs}ms`}
                            </Badge>
                          )}
                        </div>
                      </div>
                    ))
                  )}
                </TabsPanel>
              </Tabs>
            </div>

            <DialogFooter className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                {item.bound && item.hostId && onOpenHostOverview && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="monitor-detail-open-host-btn"
                    onClick={() => {
                      onClose();
                      onOpenHostOverview(item.hostId as string);
                    }}
                  >
                    <ServerIcon className="h-3 w-3" />
                    <span>{t('core.monitor.detail.openHostBtn')}</span>
                  </Button>
                )}
                {safePanelUrl && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="monitor-detail-open-panel-btn"
                    onClick={() => void openExternalUrl(safePanelUrl)}
                  >
                    <ExternalLinkIcon className="h-3 w-3" />
                    <span>{t('core.monitor.openWebPanelBtn')}</span>
                  </Button>
                )}
              </div>
              <Button type="button" size="sm" variant="primary" onClick={onClose}>
                {t('core.agent.capsModal.close')}
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogPopup>
    </Dialog>
  );
}
