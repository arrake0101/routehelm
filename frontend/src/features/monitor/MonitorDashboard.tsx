import {
  ActivityIcon,
  BotIcon,
  CheckIcon,
  ChevronDownIcon,
  ExternalLinkIcon,
  EyeIcon,
  FolderOpenIcon,
  Link2Icon,
  Loader2,
  PaletteIcon,
  PlayIcon,
  PlusCircleIcon,
  RefreshCwIcon,
  RocketIcon,
  SearchIcon,
  ServerIcon,
  SettingsIcon,
  SparklesIcon,
  TerminalIcon,
  WrenchIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { lazy, memo, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Badge,
  Button,
  Input,
  Popover,
  PopoverPopup,
  PopoverTrigger,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  cn,
} from '@/components/ui';
import {
  CFSM_BUILTIN_THEME_CATALOG,
  detectRuntimeMode,
  HostsApi,
  LogsApi,
  ProbeApi,
  resolveCanonicalCFSMThemeId,
  SubscriptionsApi,
  type CFPanelServerDTO,
  type HostRecord,
  type LocalPanelInfoDTO,
  type MonitorCFSMThemeId,
  type MonitorDashboardLayout,
  type SetLocalCFSMThemeResult,
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import {
  applyMonitorSnapshot,
  getTelemetryByHostSnapshot,
  setHostsSnapshot,
  setMonitorMeta,
  subscribeTelemetryByHost,
  useHostsSnapshot,
  useMonitorMeta,
  usePanelServers,
  useProbeHubStatus,
  useTelemetryByHost,
} from '@/lib/runtime-stores';
import type { Settings } from '@/lib/settings-schema';
import type { ProxyNode } from '@/lib/subscription-types';
import {
  CfsmVirtualWsHub,
  handleCfsmVirtualRpc,
  type CFSMBridgeContext,
  type CFSMRpcRequestMessage,
  type CFSMWsCloseMessage,
  type CFSMWsOpenMessage,
  type CFSMWsSendMessage,
} from './cfsmVirtualBridge';
import {
  buildHostStaticMetaMap,
  buildMonitorFleet,
  isSafeHttpUrl,
  openExternalUrl,
  type MonitorItem,
} from './monitorUtils';

const LazyCloudThemeStoreDialog = lazy(() =>
  import('./CloudThemeStoreDialog').then((m) => ({ default: m.CloudThemeStoreDialog })),
);
const LazyMonitorDetailDialog = lazy(() =>
  import('./MonitorDetailDialog').then((m) => ({ default: m.MonitorDetailDialog })),
);

export interface MonitorDashboardProps {
  locale: string;
  settings: Settings;
  hosts?: HostRecord[];
  hostsRefreshTick?: number;
  openThemeStoreNonce?: number;
  onOpenHostSsh?: (hostId: string) => void;
  onOpenHostSftp?: (hostId: string) => void;
  onOpenHostOverview?: (hostId: string) => void;
  onRunHostFlow?: (hostId: string) => void;
  onOpenSubscriptions?: () => void;
  onOpenProbeSettings?: () => void;
  onAskAgent?: (payload: { hostIds: string[]; prompt: string }) => void;
  onRefreshHosts?: () => void;
  onSaveDashboardLayout?: (layout: MonitorDashboardLayout) => void | Promise<void>;
  onSaveDashboardTheme?: (theme: MonitorCFSMThemeId, localThemeUrl?: string) => void | Promise<void>;
}

const BUNDLED_THEMES = CFSM_BUILTIN_THEME_CATALOG.filter((t) => t.bundled);
const ON_DEMAND_THEMES = CFSM_BUILTIN_THEME_CATALOG.filter((t) => !t.bundled);
const BUNDLED_THEME_ID_SET = new Set<string>(BUNDLED_THEMES.map((t) => t.id));
const THEME_BY_ID = new Map(CFSM_BUILTIN_THEME_CATALOG.map((t) => [t.id, t]));

let cachedLocalPanelInfo: LocalPanelInfoDTO | null = null;

export function resetCachedLocalPanelInfo(): void {
  cachedLocalPanelInfo = null;
}

function buildStandaloneOptimisticInfo(settings: Settings): LocalPanelInfoDTO {
  const configured = (settings.probeHub?.dashboardTheme || 'sao').trim().toLowerCase() || 'sao';
  const canonical =
    configured === 'sync' ? 'sao' : resolveCanonicalCFSMThemeId(configured);
  const resolvedId = BUNDLED_THEME_ID_SET.has(canonical) ? canonical : 'sao';
  return {
    baseUrl: '',
    token: '',
    iframeUrl: `/__cfsm_preview/${resolvedId}/?v=1`,
    activeThemeId: resolvedId,
    activeThemeUrl: settings.probeHub?.localThemeUrl || THEME_BY_ID.get(resolvedId)?.themeUrl || '',
    configuredTheme: configured,
    siteTitle: '',
    themeSource: 'bundled',
    bundledThemes: BUNDLED_THEMES.map((t) => t.id),
    cachedThemes: [],
    revision: 1,
  };
}

function getThemeDisplayLabel(themeId: string, locale: string): string {
  const clean = (themeId || '').trim().toLowerCase();
  if (!clean || clean === 'sync') {
    return translate(locale, 'core.monitor.themeSwitcher.followCloud');
  }
  if (clean === 'custom') {
    return translate(locale, 'core.monitor.themeStore.customThemeLabel');
  }
  const canonical = resolveCanonicalCFSMThemeId(clean);
  if (canonical === 'official-default') {
    return translate(locale, 'core.monitor.themeStore.officialDefault');
  }
  return THEME_BY_ID.get(canonical)?.name ?? canonical;
}

export function appendReloadNonce(url: string, nonce: number): string {
  if (!url || nonce <= 0) return url;
  const hashIdx = url.indexOf('#');
  const beforeHash = hashIdx >= 0 ? url.slice(0, hashIdx) : url;
  const hashPart = hashIdx >= 0 ? url.slice(hashIdx) : '';
  const sep = beforeHash.includes('?') ? '&' : '?';
  return `${beforeHash}${sep}_r=${nonce}${hashPart}`;
}

function resolveExpectedIframeOrigin(
  isStandalone: boolean,
  info: LocalPanelInfoDTO | null,
): string {
  if (typeof window === 'undefined') return '';
  if (isStandalone) return window.location.origin;
  const candidate = (info?.baseUrl || info?.iframeUrl || '').trim();
  if (!candidate) return '';
  try {
    return new URL(candidate, window.location.origin).origin;
  } catch {
    return '';
  }
}

interface MonitorHeaderFleetBadgesProps {
  hosts: HostRecord[];
  panelServers: CFPanelServerDTO[];
  nodes: ProxyNode[];
  locale: string;
  monthlyQuotaWarnPct?: number;
  staticMetaByHost: ReturnType<typeof buildHostStaticMetaMap>;
  hubConfigured: boolean;
  isBackgroundSyncing: boolean;
  panelServersStale: boolean;
}

const MonitorHeaderFleetBadges = memo(function MonitorHeaderFleetBadges({
  hosts,
  panelServers,
  nodes,
  locale,
  monthlyQuotaWarnPct,
  staticMetaByHost,
  hubConfigured,
  isBackgroundSyncing,
  panelServersStale,
}: MonitorHeaderFleetBadgesProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const telemetryByHost = useTelemetryByHost();
  const { allItems, kpis } = useMemo(
    () =>
      buildMonitorFleet({
        hosts,
        telemetryByHost,
        panelServers,
        nodes,
        locale,
        monthlyQuotaWarnPct,
        staticMetaByHost,
      }),
    [hosts, telemetryByHost, panelServers, nodes, locale, monthlyQuotaWarnPct, staticMetaByHost],
  );
  const showSyncBadge =
    hubConfigured && (isBackgroundSyncing || (panelServersStale && allItems.length > 0));
  const syncBadgeLabel =
    allItems.length > 0 && isBackgroundSyncing
      ? t('core.monitor.cachedSyncingBadge')
      : allItems.length > 0 && panelServersStale
        ? t('core.monitor.cachedStaleBadge')
        : t('core.monitor.syncingBadge');

  return (
    <>
      <Badge
        variant="neutral"
        data-testid="monitor-online-badge"
        className="mono shrink-0 px-1.5 py-0 text-[10.5px] tabular-nums"
      >
        {`${kpis.onlineCount}/${kpis.totalCount}`}
      </Badge>
      {showSyncBadge && (
        <Badge
          variant="neutral"
          data-testid="monitor-sync-badge"
          className="hidden shrink-0 gap-1 px-1.5 py-0 text-[10.5px] text-[var(--rh-text-muted)] md:inline-flex"
        >
          {isBackgroundSyncing && <Loader2 className="h-2.5 w-2.5 animate-spin" />}
          <span>{syncBadgeLabel}</span>
        </Badge>
      )}
    </>
  );
});

interface MonitorQuickOpsAttentionBadgeProps {
  hosts: HostRecord[];
  panelServers: CFPanelServerDTO[];
  nodes: ProxyNode[];
  locale: string;
  monthlyQuotaWarnPct?: number;
  staticMetaByHost: ReturnType<typeof buildHostStaticMetaMap>;
}

const MonitorQuickOpsAttentionBadge = memo(function MonitorQuickOpsAttentionBadge({
  hosts,
  panelServers,
  nodes,
  locale,
  monthlyQuotaWarnPct,
  staticMetaByHost,
}: MonitorQuickOpsAttentionBadgeProps): React.ReactElement | null {
  const telemetryByHost = useTelemetryByHost();
  const attentionCount = useMemo(() => {
    const fleet = buildMonitorFleet({
      hosts,
      telemetryByHost,
      panelServers,
      nodes,
      locale,
      monthlyQuotaWarnPct,
      staticMetaByHost,
    });
    return fleet.unboundServers.length + fleet.unmonitoredHosts.length;
  }, [hosts, telemetryByHost, panelServers, nodes, locale, monthlyQuotaWarnPct, staticMetaByHost]);

  if (attentionCount <= 0) return null;
  return (
    <Badge
      variant="warning"
      data-testid="monitor-quick-ops-badge"
      className="mono px-1 py-0 text-[9.5px] leading-tight"
    >
      {attentionCount}
    </Badge>
  );
});

interface MonitorQuickOpsBodyProps {
  locale: string;
  hosts: HostRecord[];
  panelServers: CFPanelServerDTO[];
  nodes: ProxyNode[];
  monthlyQuotaWarnPct?: number;
  staticMetaByHost: ReturnType<typeof buildHostStaticMetaMap>;
  quickSearch: string;
  onQuickSearchChange: (q: string) => void;
  adoptingId: string | null;
  linkingServerId: string | null;
  linkTargetHostId: string;
  deployingHostId: string | null;
  onSetLinkingServerId: (id: string | null) => void;
  onSetLinkTargetHostId: (id: string) => void;
  onAdoptNewHost: (srv: CFPanelServerDTO) => Promise<void>;
  onConfirmLinkHost: (srv: CFPanelServerDTO) => Promise<void>;
  onDeployProbeToHost: (host: HostRecord) => Promise<void>;
  onInspectItem: (key: string) => void;
  onCloseQuickOps: () => void;
  onOpenHostSsh?: (hostId: string) => void;
  onOpenHostSftp?: (hostId: string) => void;
  onRunHostFlow?: (hostId: string) => void;
  onAskAgentAboutItem?: (item: MonitorItem) => void;
}

const MonitorQuickOpsBody = memo(function MonitorQuickOpsBody({
  locale,
  hosts,
  panelServers,
  nodes,
  monthlyQuotaWarnPct,
  staticMetaByHost,
  quickSearch,
  onQuickSearchChange,
  adoptingId,
  linkingServerId,
  linkTargetHostId,
  deployingHostId,
  onSetLinkingServerId,
  onSetLinkTargetHostId,
  onAdoptNewHost,
  onConfirmLinkHost,
  onDeployProbeToHost,
  onInspectItem,
  onCloseQuickOps,
  onOpenHostSsh,
  onOpenHostSftp,
  onRunHostFlow,
  onAskAgentAboutItem,
}: MonitorQuickOpsBodyProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const telemetryByHost = useTelemetryByHost();
  const { unboundServers, unmonitoredHosts, allItems, kpis } = useMemo(
    () =>
      buildMonitorFleet({
        hosts,
        telemetryByHost,
        panelServers,
        nodes,
        locale,
        monthlyQuotaWarnPct,
        staticMetaByHost,
      }),
    [hosts, telemetryByHost, panelServers, nodes, locale, monthlyQuotaWarnPct, staticMetaByHost],
  );
  const filteredQuickItems = useMemo(() => {
    const q = quickSearch.trim().toLowerCase();
    if (!q) return allItems;
    return allItems.filter((item) => item.searchHaystack.includes(q));
  }, [allItems, quickSearch]);

  return (
    <>
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-1.5">
          <ServerIcon className="h-3.5 w-3.5 text-[var(--rh-brand-text)]" />
          <span className="text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
            {t('core.monitor.quickOps.title')}
          </span>
        </div>
        <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
          {`${kpis.onlineCount}/${kpis.totalCount}`}
        </span>
      </div>

      <div className="relative flex items-center">
        <SearchIcon className="pointer-events-none absolute left-2.5 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
        <Input
          value={quickSearch}
          onChange={(e) => onQuickSearchChange(e.target.value)}
          placeholder={t('core.monitor.searchPlaceholder')}
          aria-label={t('core.monitor.searchPlaceholder')}
          data-testid="monitor-quick-ops-search"
          className="h-7 pr-7 pl-8 text-[11.5px]"
        />
        {quickSearch && (
          <button
            type="button"
            aria-label={t('core.monitor.searchClear')}
            onClick={() => onQuickSearchChange('')}
            className="absolute right-1.5 inline-flex h-4 w-4 cursor-pointer items-center justify-center rounded border-0 bg-transparent text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
          >
            <XIcon className="h-3 w-3" />
          </button>
        )}
      </div>

      <div className="flex min-h-0 flex-1 flex-col gap-2.5 overflow-y-auto pr-0.5">
        {unboundServers.length > 0 && (
          <div
            className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning)]/35 bg-[var(--rh-warning-soft)]/35 p-2"
            data-testid="monitor-quick-ops-unbound"
          >
            <div className="flex items-center justify-between gap-2 text-[11px] font-semibold text-[var(--rh-text-primary)]">
              <span>
                {t('core.monitor.quickOps.unboundTitle', { count: unboundServers.length })}
              </span>
            </div>
            {unboundServers.map((srv) => {
              const isLinking = linkingServerId === srv.serverId;
              return (
                <div
                  key={srv.serverId}
                  data-testid={`quick-ops-unbound-${srv.serverId}`}
                  className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="min-w-0">
                      <div className="truncate text-[11.5px] font-medium text-[var(--rh-text-primary)]">
                        {srv.name || srv.serverId}
                      </div>
                      <div className="mono truncate text-[10px] text-[var(--rh-text-muted)]">
                        {stripCjkInMono(srv.ip || srv.serverId)}
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <Button
                        type="button"
                        size="xs"
                        variant="primary"
                        disabled={Boolean(adoptingId)}
                        data-testid={`quick-ops-adopt-${srv.serverId}`}
                        onClick={() => void onAdoptNewHost(srv)}
                      >
                        <PlusCircleIcon className="h-3 w-3" />
                        <span>{t('core.monitor.reconcile.adoptBtn')}</span>
                      </Button>
                      {hosts.length > 0 && (
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          disabled={Boolean(adoptingId)}
                          onClick={() => {
                            onSetLinkingServerId(isLinking ? null : srv.serverId);
                            onSetLinkTargetHostId(hosts[0]?.id ?? '');
                          }}
                        >
                          <Link2Icon className="h-3 w-3" />
                          <span>{t('core.monitor.reconcile.linkBtn')}</span>
                        </Button>
                      )}
                    </div>
                  </div>
                  {isLinking && hosts.length > 0 && (
                    <div className="flex items-center gap-1.5 pt-0.5">
                      <Select
                        value={linkTargetHostId}
                        onValueChange={(v) => v && onSetLinkTargetHostId(v)}
                      >
                        <SelectTrigger className="h-6 flex-1 text-[11px]">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectPopup>
                          {hosts.map((h) => (
                            <SelectItem key={h.id} value={h.id}>
                              {h.name}
                            </SelectItem>
                          ))}
                        </SelectPopup>
                      </Select>
                      <Button
                        type="button"
                        size="xs"
                        variant="primary"
                        disabled={!linkTargetHostId || Boolean(adoptingId)}
                        onClick={() => void onConfirmLinkHost(srv)}
                      >
                        {t('core.monitor.reconcile.confirmLinkBtn')}
                      </Button>
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}

        <div className="flex flex-col gap-1.5" data-testid="monitor-quick-ops-hosts">
          <div className="text-[11px] font-semibold text-[var(--rh-text-secondary)]">
            {t('core.monitor.quickOps.hostsTitle')}
          </div>
          {filteredQuickItems.length === 0 ? (
            <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-3 py-4 text-center text-[11px] text-[var(--rh-text-muted)]">
              {t('core.monitor.quickOps.empty')}
            </div>
          ) : (
            filteredQuickItems.map((item) => {
              const itemSlug = item.hostId || item.serverId || item.key;
              return (
                <div
                  key={item.key}
                  data-testid={`quick-ops-item-${itemSlug}`}
                  className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-2.5 py-2"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span
                        className={cn(
                          'h-2 w-2 shrink-0 rounded-full',
                          item.online ? 'bg-[var(--rh-success)]' : 'bg-[var(--rh-text-muted)]',
                        )}
                        aria-hidden="true"
                      />
                      <span className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                        {item.name}
                      </span>
                      {item.regionCode && (
                        <Badge variant="neutral" className="mono px-1 py-0 text-[9.5px]">
                          {stripCjkInMono(item.regionCode)}
                        </Badge>
                      )}
                    </div>
                    <span className="mono shrink-0 text-[10.5px] tabular-nums text-[var(--rh-text-muted)]">
                      {`CPU ${Math.round(item.cpuPct)}% · MEM ${Math.round(item.memPct)}%`}
                    </span>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-1.5">
                    <span
                      className={cn(
                        'truncate text-[10.5px] text-[var(--rh-text-muted)]',
                        item.ip && !hasCjk(item.ip) && 'mono',
                      )}
                    >
                      {item.ip
                        ? hasCjk(item.ip)
                          ? item.ip
                          : stripCjkInMono(item.ip)
                        : item.osShort || item.os || '--'}
                    </span>
                    <div className="flex flex-wrap items-center gap-1">
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid={`quick-ops-detail-${itemSlug}`}
                        onClick={() => onInspectItem(item.key)}
                      >
                        <EyeIcon className="h-3 w-3" />
                        <span>{t('core.monitor.quickOps.detailBtn')}</span>
                      </Button>
                      {item.hostId && onOpenHostSsh && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          data-testid={`quick-ops-ssh-${item.hostId}`}
                          onClick={() => {
                            onCloseQuickOps();
                            onOpenHostSsh(item.hostId!);
                          }}
                        >
                          <TerminalIcon className="h-3 w-3" />
                          <span className="mono">SSH</span>
                        </Button>
                      )}
                      {item.hostId && onOpenHostSftp && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          data-testid={`quick-ops-sftp-${item.hostId}`}
                          onClick={() => {
                            onCloseQuickOps();
                            onOpenHostSftp(item.hostId!);
                          }}
                        >
                          <FolderOpenIcon className="h-3 w-3" />
                          <span className="mono">SFTP</span>
                        </Button>
                      )}
                      {item.hostId && onRunHostFlow && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          onClick={() => {
                            onCloseQuickOps();
                            onRunHostFlow(item.hostId!);
                          }}
                        >
                          <PlayIcon className="h-3 w-3" />
                          <span>{t('core.monitor.quickOps.flowBtn')}</span>
                        </Button>
                      )}
                      {onAskAgentAboutItem && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          onClick={() => onAskAgentAboutItem(item)}
                        >
                          <BotIcon className="h-3 w-3" />
                          <span>{t('core.monitor.quickOps.agentBtn')}</span>
                        </Button>
                      )}
                    </div>
                  </div>
                </div>
              );
            })
          )}
        </div>

        {unmonitoredHosts.length > 0 && (
          <div
            className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-2"
            data-testid="monitor-quick-ops-unmonitored"
          >
            <div className="text-[11px] font-semibold text-[var(--rh-text-secondary)]">
              {t('core.monitor.quickOps.unmonitoredTitle', {
                count: unmonitoredHosts.length,
              })}
            </div>
            {unmonitoredHosts.map((host) => (
              <div
                key={host.id}
                className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2 py-1.5"
              >
                <div className="min-w-0">
                  <div className="truncate text-[11.5px] font-medium text-[var(--rh-text-primary)]">
                    {host.name}
                  </div>
                  <div className="mono truncate text-[10px] text-[var(--rh-text-muted)]">
                    {stripCjkInMono(host.host)}
                  </div>
                </div>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  disabled={Boolean(deployingHostId)}
                  data-testid={`quick-ops-deploy-${host.id}`}
                  onClick={() => void onDeployProbeToHost(host)}
                >
                  {deployingHostId === host.id ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : (
                    <RocketIcon className="h-3 w-3" />
                  )}
                  <span>{t('core.monitor.deployProbeBtn')}</span>
                </Button>
              </div>
            ))}
          </div>
        )}
      </div>
    </>
  );
});

interface MonitorDetailDialogHostProps {
  detailItemKey: string;
  hosts: HostRecord[];
  panelServers: CFPanelServerDTO[];
  nodes: ProxyNode[];
  locale: string;
  monthlyQuotaWarnPct?: number;
  staticMetaByHost: ReturnType<typeof buildHostStaticMetaMap>;
  panelUrl: string;
  onClose: () => void;
  onSelectItem: (key: string) => void;
  onOpenHostSsh?: (hostId: string) => void;
  onOpenHostSftp?: (hostId: string) => void;
  onOpenHostOverview?: (hostId: string) => void;
  onRunHostFlow?: (hostId: string) => void;
  onAskAgent?: (item: MonitorItem) => void;
}

const MonitorDetailDialogHost = memo(function MonitorDetailDialogHost({
  detailItemKey,
  hosts,
  panelServers,
  nodes,
  locale,
  monthlyQuotaWarnPct,
  staticMetaByHost,
  panelUrl,
  onClose,
  onSelectItem,
  onOpenHostSsh,
  onOpenHostSftp,
  onOpenHostOverview,
  onRunHostFlow,
  onAskAgent,
}: MonitorDetailDialogHostProps): React.ReactElement | null {
  const telemetryByHost = useTelemetryByHost();
  const { allItems } = useMemo(
    () =>
      buildMonitorFleet({
        hosts,
        telemetryByHost,
        panelServers,
        nodes,
        locale,
        monthlyQuotaWarnPct,
        staticMetaByHost,
      }),
    [hosts, telemetryByHost, panelServers, nodes, locale, monthlyQuotaWarnPct, staticMetaByHost],
  );
  const activeDetailItem = useMemo(
    () => allItems.find((it) => it.key === detailItemKey) ?? null,
    [allItems, detailItemKey],
  );
  if (!activeDetailItem) return null;
  return (
    <Suspense fallback={null}>
      <LazyMonitorDetailDialog
        item={activeDetailItem}
        items={allItems}
        panelUrl={panelUrl}
        locale={locale}
        onClose={onClose}
        onSelectItem={onSelectItem}
        onOpenHostSsh={onOpenHostSsh}
        onOpenHostSftp={onOpenHostSftp}
        onOpenHostOverview={onOpenHostOverview}
        onRunHostFlow={onRunHostFlow}
        onAskAgent={onAskAgent}
      />
    </Suspense>
  );
});

function MonitorDashboardImpl({
  locale,
  settings,
  hosts: hostsProp,
  hostsRefreshTick = 0,
  openThemeStoreNonce = 0,
  onOpenHostSsh,
  onOpenHostSftp,
  onOpenHostOverview,
  onRunHostFlow,
  onOpenProbeSettings,
  onAskAgent,
  onRefreshHosts,
}: MonitorDashboardProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const isStandalone = detectRuntimeMode() === 'standalone';

  const hubStatus = useProbeHubStatus();
  const storeHosts = useHostsSnapshot();
  const panelServers = usePanelServers();
  const monitorMeta = useMonitorMeta();

  const hosts = hostsProp && hostsProp.length > 0 ? hostsProp : storeHosts;

  const [nodes, setNodes] = useState<ProxyNode[]>([]);
  const [localPanelInfo, setLocalPanelInfo] = useState<LocalPanelInfoDTO | null>(() => {
    if (cachedLocalPanelInfo) return cachedLocalPanelInfo;
    if (isStandalone) return buildStandaloneOptimisticInfo(settings);
    return null;
  });
  const [iframeReloadNonce, setIframeReloadNonce] = useState(0);
  const [switchingTheme, setSwitchingTheme] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');
  const [noticeMsg, setNoticeMsg] = useState('');

  const [quickOpsOpen, setQuickOpsOpen] = useState(false);
  const [themeMenuOpen, setThemeMenuOpen] = useState(false);
  const [quickSearch, setQuickSearch] = useState('');
  const [detailItemKey, setDetailItemKey] = useState<string | null>(null);
  const [themeStoreOpen, setThemeStoreOpen] = useState(false);

  const [adoptingId, setAdoptingId] = useState<string | null>(null);
  const [linkingServerId, setLinkingServerId] = useState<string | null>(null);
  const [linkTargetHostId, setLinkTargetHostId] = useState('');
  const [deployingHostId, setDeployingHostId] = useState<string | null>(null);

  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const wsHubRef = useRef<CfsmVirtualWsHub | null>(null);
  const getWsHub = useCallback((): CfsmVirtualWsHub => {
    if (!wsHubRef.current) {
      wsHubRef.current = new CfsmVirtualWsHub();
    }
    return wsHubRef.current;
  }, []);
  const wsTickRef = useRef(0);
  const lastThemeNonceRef = useRef(0);
  const lastHostsRefreshTickRef = useRef(hostsRefreshTick);
  const themeSwitchSeqRef = useRef(0);
  const nodesLoadedRef = useRef(false);
  const themeListRef = useRef<HTMLDivElement | null>(null);
  const iframeInteractedRef = useRef(false);
  const adminRecoveryAttemptedRef = useRef(false);
  const lastSettingsThemeKeyRef = useRef(
    `${(settings.probeHub?.dashboardTheme || '').trim().toLowerCase()}|${(settings.probeHub?.localThemeUrl || '').trim()}`,
  );

  const commitLocalPanelInfo = useCallback((info: LocalPanelInfoDTO) => {
    if (
      cachedLocalPanelInfo &&
      cachedLocalPanelInfo.baseUrl === info.baseUrl &&
      cachedLocalPanelInfo.token === info.token &&
      info.revision < cachedLocalPanelInfo.revision
    ) {
      return;
    }
    cachedLocalPanelInfo = info;
    setLocalPanelInfo((prev) => {
      if (
        prev &&
        prev.baseUrl === info.baseUrl &&
        prev.token === info.token &&
        info.revision < prev.revision
      ) {
        return prev;
      }
      return info;
    });
  }, []);

  useEffect(() => {
    if (openThemeStoreNonce > 0 && openThemeStoreNonce !== lastThemeNonceRef.current) {
      lastThemeNonceRef.current = openThemeStoreNonce;
      setThemeStoreOpen(true);
    }
  }, [openThemeStoreNonce]);

  const loadNodesIfNeeded = useCallback(async (force = false) => {
    if (!force && nodesLoadedRef.current) return;
    try {
      const nodeList = await SubscriptionsApi.listNodes();
      if (Array.isArray(nodeList)) {
        nodesLoadedRef.current = true;
        setNodes(nodeList);
      }
    } catch {
      void 0;
    }
  }, []);

  const hydrateLocal = useCallback(
    async (triggerBackgroundRefreshIfStale = false) => {
      setErrorMsg('');
      // Decouple local panel bootstrap from hosts/snapshot RPCs so the CFSM iframe starts
      // loading immediately on mount without waiting behind unrelated data fetches.
      const panelTask = ProbeApi.getLocalPanelInfo()
        .then((panelInfo) => {
          if (panelInfo) {
            commitLocalPanelInfo(panelInfo);
          }
        })
        .catch(() => null);

      const hostsTask = HostsApi.list()
        .then((hList) => {
          if (Array.isArray(hList)) {
            setHostsSnapshot(hList);
          }
        })
        .catch(() => null);

      const snapshotTask = ProbeApi.getMonitorSnapshot()
        .then((snap) => {
          if (snap) {
            applyMonitorSnapshot(snap);
            if (triggerBackgroundRefreshIfStale && snap.panelServersStale) {
              setMonitorMeta({ syncing: true });
              void ProbeApi.refreshMonitor()
                .then((nextSnap) => {
                  if (nextSnap) applyMonitorSnapshot(nextSnap);
                })
                .catch(() => {
                  setMonitorMeta({ syncing: false });
                });
            }
          }
        })
        .catch(() => null);

      try {
        await Promise.all([panelTask, hostsTask, snapshotTask]);
      } catch (err) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
    },
    [commitLocalPanelInfo],
  );

  const refreshManual = useCallback(async () => {
    setRefreshing(true);
    setErrorMsg('');
    try {
      const panelTask = ProbeApi.getLocalPanelInfo()
        .then((panelInfo) => {
          if (panelInfo) {
            commitLocalPanelInfo(panelInfo);
          }
        })
        .catch(() => null);

      const hostsTask = HostsApi.list()
        .then((hList) => {
          if (Array.isArray(hList)) {
            setHostsSnapshot(hList);
          }
        })
        .catch(() => null);

      const snapshotTask = ProbeApi.refreshMonitor()
        .then((snap) => {
          if (snap) {
            applyMonitorSnapshot(snap);
          }
        })
        .catch(() => null);

      const tasks: Promise<unknown>[] = [panelTask, hostsTask, snapshotTask];
      if (nodesLoadedRef.current || quickOpsOpen || detailItemKey) {
        tasks.push(loadNodesIfNeeded(true));
      }
      await Promise.all(tasks);
      setIframeReloadNonce((v) => v + 1);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setRefreshing(false);
    }
  }, [commitLocalPanelInfo, detailItemKey, loadNodesIfNeeded, quickOpsOpen]);

  useEffect(() => {
    if (quickOpsOpen || detailItemKey) {
      void loadNodesIfNeeded(false);
    }
  }, [quickOpsOpen, detailItemKey, loadNodesIfNeeded]);

  useEffect(() => {
    void hydrateLocal(true);
  }, [hydrateLocal]);

  useEffect(() => {
    if (hostsRefreshTick === lastHostsRefreshTickRef.current) return;
    lastHostsRefreshTickRef.current = hostsRefreshTick;
    void hydrateLocal(false);
  }, [hostsRefreshTick, hydrateLocal]);

  useEffect(() => {
    if (typeof document === 'undefined' || typeof document.addEventListener !== 'function') {
      return;
    }
    const onVisibility = () => {
      if (!document.hidden) {
        void ProbeApi.getMonitorSnapshot()
          .then((snap) => {
            if (snap) applyMonitorSnapshot(snap);
          })
          .catch(() => {});
      }
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, []);

  // Auto-refresh embedded local CFSM iframe and cloud metadata whenever backend cloud <-> local
  // theme synchronization completes (initial connect, periodic poll, cloud apply, or local push).
  useEffect(() => {
    if (typeof LogsApi?.subscribe !== 'function') return;
    let active = true;
    const unsub = LogsApi.subscribe(
      (ev, data) => {
        if (!active || ev !== 'probe:telemetry' || !data || typeof data !== 'object') return;
        const eventType = (data as { eventType?: string }).eventType;
        if (eventType !== 'theme_synced') return;
        const snapSeq = themeSwitchSeqRef.current;
        void ProbeApi.getLocalPanelInfo()
          .then((panelInfo) => {
            if (!active || !panelInfo) return;
            if (themeSwitchSeqRef.current !== snapSeq) return;
            commitLocalPanelInfo(panelInfo);
          })
          .catch(() => null);
        void ProbeApi.getMonitorSnapshot()
          .then((snap) => {
            if (active && snap) applyMonitorSnapshot(snap);
          })
          .catch(() => null);
      },
      { events: ['probe:telemetry'] },
    );
    return () => {
      active = false;
      unsub();
    };
  }, [commitLocalPanelInfo]);

  // Also keep local panel info in sync if settings.probeHub theme changes externally (e.g. via settings:updated).
  const settingsThemeKey = `${(settings.probeHub?.dashboardTheme || '').trim().toLowerCase()}|${(settings.probeHub?.localThemeUrl || '').trim()}`;
  useEffect(() => {
    if (settingsThemeKey === lastSettingsThemeKeyRef.current) return;
    lastSettingsThemeKeyRef.current = settingsThemeKey;
    const snapSeq = themeSwitchSeqRef.current;
    let active = true;
    void ProbeApi.getLocalPanelInfo()
      .then((panelInfo) => {
        if (!active || !panelInfo) return;
        if (themeSwitchSeqRef.current !== snapSeq) return;
        commitLocalPanelInfo(panelInfo);
      })
      .catch(() => null);
    return () => {
      active = false;
    };
  }, [settingsThemeKey, commitLocalPanelInfo]);

  const staticMetaByHost = useMemo(() => buildHostStaticMetaMap(hosts, locale), [hosts, locale]);

  const activeThemeId = localPanelInfo?.activeThemeId || 'sao';
  const configuredTheme =
    localPanelInfo?.configuredTheme || settings.probeHub?.dashboardTheme || 'sao';
  const cachedThemeSet = useMemo(
    () => new Set<string>(localPanelInfo?.cachedThemes ?? []),
    [localPanelInfo?.cachedThemes],
  );
  const bundledThemeSet = useMemo(
    () =>
      localPanelInfo?.bundledThemes && localPanelInfo.bundledThemes.length > 0
        ? new Set<string>(localPanelInfo.bundledThemes)
        : BUNDLED_THEME_ID_SET,
    [localPanelInfo?.bundledThemes],
  );

  const resolvedSiteTitle = (localPanelInfo?.siteTitle || monitorMeta.siteTitle || '').trim();

  const resolvedPanelUrl = useMemo(() => {
    const candidates = [
      hubStatus?.panelUrl,
      settings.probeHub?.endpoint,
      settings.probeHub?.cfCustomDomain
        ? settings.probeHub.cfCustomDomain.startsWith('http')
          ? settings.probeHub.cfCustomDomain
          : `https://${settings.probeHub.cfCustomDomain}`
        : '',
      settings.probeHub?.cfWorkerUrl,
      hubStatus?.activeEndpoint,
    ];
    for (const c of candidates) {
      if (isSafeHttpUrl(c)) return (c || '').trim();
    }
    return '';
  }, [
    hubStatus?.panelUrl,
    hubStatus?.activeEndpoint,
    settings.probeHub?.endpoint,
    settings.probeHub?.cfCustomDomain,
    settings.probeHub?.cfWorkerUrl,
  ]);

  const baseIframeUrl = localPanelInfo?.iframeUrl || '';
  const effectiveIframeUrl = useMemo(() => {
    if (!baseIframeUrl) return '';
    return appendReloadNonce(baseIframeUrl, iframeReloadNonce);
  }, [baseIframeUrl, iframeReloadNonce]);

  const bridgeInputsRef = useRef({
    hosts,
    panelServers,
    nodes,
    locale,
    monthlyQuotaWarnPct: settings.probeHub?.monthlyQuotaWarnPct,
    staticMetaByHost,
    activeThemeId,
    siteTitle: resolvedSiteTitle,
  });
  bridgeInputsRef.current = {
    hosts,
    panelServers,
    nodes,
    locale,
    monthlyQuotaWarnPct: settings.probeHub?.monthlyQuotaWarnPct,
    staticMetaByHost,
    activeThemeId,
    siteTitle: resolvedSiteTitle,
  };

  const buildCurrentBridgeCtx = useCallback((): CFSMBridgeContext => {
    const inputs = bridgeInputsRef.current;
    const telemetryByHost = getTelemetryByHostSnapshot();
    const { allItems } = buildMonitorFleet({
      hosts: inputs.hosts,
      telemetryByHost,
      panelServers: inputs.panelServers,
      nodes: inputs.nodes,
      locale: inputs.locale,
      monthlyQuotaWarnPct: inputs.monthlyQuotaWarnPct,
      staticMetaByHost: inputs.staticMetaByHost,
    });
    return {
      items: allItems,
      hosts: inputs.hosts,
      telemetryByHost,
      activeThemeId: inputs.activeThemeId,
      siteTitle: inputs.siteTitle,
      locale: inputs.locale,
    };
  }, []);

  const onOpenProbeSettingsRef = useRef(onOpenProbeSettings);
  onOpenProbeSettingsRef.current = onOpenProbeSettings;

  const expectedIframeOriginRef = useRef('');
  expectedIframeOriginRef.current = resolveExpectedIframeOrigin(isStandalone, localPanelInfo);

  useEffect(() => {
    wsHubRef.current?.clear();
    iframeInteractedRef.current = false;
  }, [effectiveIframeUrl]);

  useEffect(() => {
    adminRecoveryAttemptedRef.current = false;
  }, [baseIframeUrl]);

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onWindowBlur = () => {
      if (document.activeElement === iframeRef.current) {
        iframeInteractedRef.current = true;
      }
    };
    window.addEventListener('blur', onWindowBlur);
    return () => {
      window.removeEventListener('blur', onWindowBlur);
    };
  }, []);

  useEffect(() => {
    if (!isStandalone) return;
    if (wsHubRef.current && wsHubRef.current.size() > 0) {
      wsHubRef.current.broadcast(buildCurrentBridgeCtx(), wsTickRef.current);
    }
  }, [hosts, panelServers, nodes, activeThemeId, resolvedSiteTitle, locale, isStandalone, buildCurrentBridgeCtx]);

  useEffect(() => {
    if (!isStandalone) return;
    return subscribeTelemetryByHost(() => {
      if (wsHubRef.current && wsHubRef.current.size() > 0) {
        wsHubRef.current.broadcast(buildCurrentBridgeCtx(), wsTickRef.current);
      }
    });
  }, [isStandalone, buildCurrentBridgeCtx]);

  useEffect(() => {
    if (typeof window === 'undefined') return;

    const onMessage = (ev: MessageEvent) => {
      const iframeWin = iframeRef.current?.contentWindow;
      if (!iframeWin || ev.source !== iframeWin) return;
      const expectedOrigin = expectedIframeOriginRef.current;
      if (expectedOrigin && expectedOrigin !== 'null' && ev.origin !== expectedOrigin) {
        return;
      }
      const data = ev.data as Record<string, unknown> | null;
      if (!data || typeof data !== 'object') return;
      const type = data.type;

      if (type === 'rh-cfsm-open-settings') {
        if (data.userInitiated === false) return;
        const explicitUserGesture = data.userInitiated === true;
        const iframeFocused =
          typeof document !== 'undefined' && document.activeElement === iframeRef.current;
        if (!explicitUserGesture && !iframeInteractedRef.current && !iframeFocused) {
          return;
        }
        onOpenProbeSettingsRef.current?.();
        return;
      }

      if (type === 'rh-cfsm-admin-redirect-blocked') {
        if (!adminRecoveryAttemptedRef.current) {
          adminRecoveryAttemptedRef.current = true;
          void ProbeApi.getLocalPanelInfo()
            .then((freshInfo) => {
              if (freshInfo) {
                cachedLocalPanelInfo = freshInfo;
                setLocalPanelInfo(freshInfo);
              }
              setIframeReloadNonce((v) => v + 1);
            })
            .catch(() => {
              setIframeReloadNonce((v) => v + 1);
            });
        }
        return;
      }

      if (type === 'rh-cfsm-theme-fallback') {
        const requested = typeof data.requestedTheme === 'string' ? data.requestedTheme.trim() : '';
        const fallback = typeof data.fallbackTheme === 'string' ? data.fallbackTheme.trim() : 'sao';
        if (requested) {
          const reqLabel = getThemeDisplayLabel(requested, bridgeInputsRef.current.locale);
          const fbLabel = getThemeDisplayLabel(fallback, bridgeInputsRef.current.locale);
          setNoticeMsg(`${reqLabel} unavailable offline; showing bundled ${fbLabel}`);
        }
        return;
      }

      if (type === 'rh-cfsm-open-external') {
        const url = typeof data.url === 'string' ? data.url : '';
        if (isSafeHttpUrl(url)) {
          void openExternalUrl(url);
        }
        return;
      }

      if (!isStandalone) return;

      const targetOrigin =
        expectedOrigin && expectedOrigin !== 'null' ? expectedOrigin : window.location.origin;
      const postToIframe = (payload: Record<string, unknown>) => {
        try {
          iframeWin.postMessage(payload, targetOrigin);
        } catch {
          void 0;
        }
      };

      if (type === 'rh-cfsm-rpc') {
        const rpcMsg = data as unknown as CFSMRpcRequestMessage;
        const res = handleCfsmVirtualRpc(rpcMsg, buildCurrentBridgeCtx());
        postToIframe({
          type: 'rh-cfsm-rpc-response',
          id: rpcMsg.id,
          status: res.status,
          body: res.body,
          ...(res.headers ? { headers: res.headers } : {}),
        });
        return;
      }

      if (type === 'rh-cfsm-ws-open') {
        getWsHub().open(data as unknown as CFSMWsOpenMessage, postToIframe);
        return;
      }

      if (type === 'rh-cfsm-ws-send') {
        getWsHub().handleSend(data as unknown as CFSMWsSendMessage, buildCurrentBridgeCtx());
        return;
      }

      if (type === 'rh-cfsm-ws-close') {
        wsHubRef.current?.close((data as unknown as CFSMWsCloseMessage).wsId);
      }
    };

    window.addEventListener('message', onMessage);
    let timer: ReturnType<typeof setInterval> | null = null;
    if (isStandalone) {
      timer = setInterval(() => {
        if (wsHubRef.current && wsHubRef.current.size() > 0) {
          wsTickRef.current += 1;
          wsHubRef.current.broadcast(buildCurrentBridgeCtx(), wsTickRef.current);
        }
      }, 2500);
    }

    return () => {
      window.removeEventListener('message', onMessage);
      if (timer) clearInterval(timer);
      wsHubRef.current?.clear();
    };
  }, [isStandalone, buildCurrentBridgeCtx, getWsHub]);

  useEffect(() => {
    if (!themeMenuOpen) return;
    if (typeof window === 'undefined' || typeof window.requestAnimationFrame !== 'function') return;
    const raf = window.requestAnimationFrame(() => {
      const selectedEl = themeListRef.current?.querySelector<HTMLElement>('[data-selected="true"]');
      if (selectedEl && typeof selectedEl.scrollIntoView === 'function') {
        selectedEl.scrollIntoView({ block: 'nearest' });
      }
    });
    return () => window.cancelAnimationFrame(raf);
  }, [themeMenuOpen]);

  useEffect(() => {
    if (!noticeMsg) return;
    const timer = setTimeout(() => {
      setNoticeMsg('');
    }, 3500);
    return () => clearTimeout(timer);
  }, [noticeMsg]);

  const handleSelectLocalTheme = useCallback(
    async (nextThemeId: string) => {
      if (!nextThemeId) return;
      const reqSeq = ++themeSwitchSeqRef.current;
      setThemeMenuOpen(false);
      setSwitchingTheme(true);
      setErrorMsg('');
      setNoticeMsg('');
      try {
        const canonicalRequested =
          nextThemeId === 'sync' ? 'sync' : resolveCanonicalCFSMThemeId(nextThemeId);
        const entry =
          canonicalRequested !== 'sync' ? THEME_BY_ID.get(canonicalRequested) : undefined;
        const res = await ProbeApi.setLocalCFSMTheme({
          themeId: nextThemeId,
          ...(entry ? { themeUrl: entry.themeUrl } : {}),
          persist: true,
        });
        if (reqSeq !== themeSwitchSeqRef.current) {
          return;
        }
        if (res.info) {
          commitLocalPanelInfo(res.info);
        }
        if (nextThemeId === 'sync') {
          setNoticeMsg(translate(locale, 'core.monitor.themeSwitcher.syncedNotice'));
        } else if (res.info && res.info.activeThemeId === canonicalRequested) {
          setNoticeMsg(
            translate(locale, 'core.monitor.themeStore.appliedLocalNotice', {
              skin: getThemeDisplayLabel(res.info.activeThemeId, locale),
            }),
          );
        } else if (res.message) {
          setNoticeMsg(res.message);
        }
      } catch (err) {
        if (reqSeq === themeSwitchSeqRef.current) {
          setErrorMsg(err instanceof Error ? err.message : String(err));
        }
      } finally {
        if (reqSeq === themeSwitchSeqRef.current) {
          setSwitchingTheme(false);
        }
      }
    },
    [commitLocalPanelInfo, locale],
  );

  const handleLocalThemeAppliedFromStore = useCallback(
    (res: SetLocalCFSMThemeResult) => {
      themeSwitchSeqRef.current += 1;
      setSwitchingTheme(false);
      if (res.info) {
        commitLocalPanelInfo(res.info);
      }
      if (res.info?.configuredTheme === 'sync') {
        setNoticeMsg(translate(locale, 'core.monitor.themeSwitcher.syncedNotice'));
      } else if (
        res.info &&
        res.info.activeThemeId === resolveCanonicalCFSMThemeId(res.info.configuredTheme)
      ) {
        setNoticeMsg(
          translate(locale, 'core.monitor.themeStore.appliedLocalNotice', {
            skin: getThemeDisplayLabel(res.info.activeThemeId, locale),
          }),
        );
      } else if (res.message) {
        setNoticeMsg(res.message);
      }
    },
    [commitLocalPanelInfo, locale],
  );

  const handleInspectItem = useCallback((key: string) => {
    setQuickOpsOpen(false);
    setDetailItemKey(key);
  }, []);

  const handleCloseDetail = useCallback(() => {
    setDetailItemKey(null);
  }, []);

  const handleAdoptNewHost = async (srv: CFPanelServerDTO) => {
    if (adoptingId) return;
    setAdoptingId(srv.serverId);
    setErrorMsg('');
    setNoticeMsg('');
    try {
      const res = await ProbeApi.adoptPanelServer({
        serverId: srv.serverId,
        name: srv.name || srv.serverId,
        ip: srv.ip,
        os: srv.os,
      });
      setNoticeMsg(
        t('core.monitor.reconcile.adoptedNotice', { name: res.hostName || srv.name || srv.serverId }),
      );
      onRefreshHosts?.();
      await hydrateLocal(false);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setAdoptingId(null);
    }
  };

  const handleConfirmLinkHost = async (srv: CFPanelServerDTO) => {
    if (!linkTargetHostId || adoptingId) return;
    setAdoptingId(srv.serverId);
    setErrorMsg('');
    setNoticeMsg('');
    try {
      const res = await ProbeApi.adoptPanelServer({
        serverId: srv.serverId,
        hostId: linkTargetHostId,
      });
      setNoticeMsg(
        t('core.monitor.reconcile.linkedNotice', { name: res.hostName || linkTargetHostId }),
      );
      setLinkingServerId(null);
      setLinkTargetHostId('');
      onRefreshHosts?.();
      await hydrateLocal(false);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setAdoptingId(null);
    }
  };

  const handleDeployProbeToHost = async (host: HostRecord) => {
    if (deployingHostId) return;
    setDeployingHostId(host.id);
    setErrorMsg('');
    setNoticeMsg('');
    try {
      const res = await ProbeApi.deployProbeToHosts({ hostIds: [host.id] });
      const first = res.results?.[0];
      if (first && !first.ok) {
        setErrorMsg(first.error || first.message || res.message || `Deploy failed: ${host.name}`);
      } else {
        setNoticeMsg(
          first?.message
            ? `${t('core.monitor.deployProbeSuccess', { name: host.name })} (${first.message})`
            : t('core.monitor.deployProbeSuccess', { name: host.name }),
        );
        onRefreshHosts?.();
        await refreshManual();
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setDeployingHostId(null);
    }
  };

  const handleAskAgentAboutItem = useCallback(
    (item: MonitorItem) => {
      if (!onAskAgent) return;
      setQuickOpsOpen(false);
      const summary = [
        `${item.name} (${item.ip || item.serverId || ''})`,
        `status=${item.online ? 'online' : 'offline'}`,
        `cpu=${item.cpuPct.toFixed(1)}% mem=${item.memPct.toFixed(1)}% disk=${Math.round(item.diskUsedPct)}%`,
        `rtt=CT:${Math.round(item.carrierRttMs.CT)}ms/CU:${Math.round(item.carrierRttMs.CU)}ms/CM:${Math.round(item.carrierRttMs.CM)}ms loss=${item.lossPct.toFixed(1)}%`,
      ].join(' | ');
      onAskAgent({
        hostIds: item.hostId ? [item.hostId] : [],
        prompt: `${item.hostId ? `@${item.name} ` : ''}${translate(locale, 'core.monitor.detail.askAgentBtn')}: ${summary}`,
      });
    },
    [locale, onAskAgent],
  );

  const handleCloseQuickOps = useCallback(() => {
    setQuickOpsOpen(false);
  }, []);

  const connState = hubStatus?.connectionState ?? 'disconnected';
  const hubConfigured = Boolean(
    resolvedPanelUrl ||
      (hubStatus && hubStatus.activeBackend !== 'none' && connState !== 'disabled'),
  );
  const connBadge =
    connState === 'connected'
      ? { variant: 'success' as const, label: t('core.monitor.livePushBadge') }
      : connState === 'fallback_http'
        ? { variant: 'warning' as const, label: t('core.monitor.httpFallbackBadge') }
        : !hubConfigured && (hosts.length > 0 || Boolean(localPanelInfo?.iframeUrl))
          ? { variant: 'primary' as const, label: t('core.monitor.localModeBadge') }
          : { variant: 'neutral' as const, label: t('core.monitor.disconnectedBadge') };

  const isBackgroundSyncing = monitorMeta.syncing || connState === 'connecting';

  const selectedSwitcherId =
    configuredTheme === 'sync'
      ? 'sync'
      : configuredTheme === 'custom'
        ? 'custom'
        : THEME_BY_ID.has(resolveCanonicalCFSMThemeId(configuredTheme))
          ? resolveCanonicalCFSMThemeId(configuredTheme)
          : '';

  const switcherDisplayText =
    configuredTheme === 'sync'
      ? `${t('core.monitor.themeSwitcher.followCloud')} · ${getThemeDisplayLabel(activeThemeId, locale)}`
      : configuredTheme === 'custom'
        ? t('core.monitor.themeStore.customThemeLabel')
        : getThemeDisplayLabel(activeThemeId, locale);

  return (
    <div
      className="flex h-full min-h-0 flex-1 flex-col overflow-hidden bg-[var(--rh-bg-canvas)]"
      data-testid="monitor-dashboard"
      data-active-cfsm-theme={activeThemeId}
    >
      <div className="flex h-[40px] min-h-[40px] shrink-0 items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3">
        <div className="flex min-w-0 items-center gap-2">
          <ActivityIcon className="h-4 w-4 shrink-0 text-[var(--rh-brand-text)]" />
          <h1 className="m-0 shrink-0 text-[13.5px] font-semibold text-[var(--rh-text-primary)]">
            {t('core.monitor.title')}
          </h1>
          {resolvedSiteTitle && (
            <Badge
              variant="neutral"
              data-testid="monitor-site-title"
              className="hidden max-w-[160px] truncate px-1.5 py-0 text-[10.5px] lg:inline-flex"
              title={resolvedSiteTitle}
            >
              {resolvedSiteTitle}
            </Badge>
          )}
          <Badge variant={connBadge.variant} data-testid="monitor-conn-badge" className="shrink-0 gap-1.5">
            {connState === 'connected' && (
              <span
                className="relative inline-flex h-2 w-2 items-center justify-center"
                aria-hidden="true"
              >
                <span className="rh-live-ping-ring absolute inline-flex h-full w-full rounded-full bg-current" />
                <span className="relative inline-flex h-1.5 w-1.5 rounded-full bg-current" />
              </span>
            )}
            <span>{connBadge.label}</span>
          </Badge>
          <MonitorHeaderFleetBadges
            hosts={hosts}
            panelServers={panelServers}
            nodes={nodes}
            locale={locale}
            monthlyQuotaWarnPct={settings.probeHub?.monthlyQuotaWarnPct}
            staticMetaByHost={staticMetaByHost}
            hubConfigured={hubConfigured}
            isBackgroundSyncing={isBackgroundSyncing}
            panelServersStale={monitorMeta.panelServersStale}
          />
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          <Popover open={themeMenuOpen} onOpenChange={setThemeMenuOpen}>
            <PopoverTrigger
              type="button"
              aria-label={t('core.monitor.themeSwitcher.label')}
              aria-haspopup="listbox"
              aria-expanded={themeMenuOpen}
              data-testid="monitor-skin-select"
              data-switching={switchingTheme ? 'true' : undefined}
              className={cn(
                'inline-flex h-7 w-auto min-w-[156px] max-w-[230px] cursor-pointer items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2 text-[11px] font-medium text-[var(--rh-text-primary)] transition-colors hover:bg-[var(--rh-bg-subtle)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]',
                themeMenuOpen &&
                  'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)]/50 text-[var(--rh-brand-text)]',
              )}
            >
              <span className="inline-flex min-w-0 items-center gap-1.5 pr-1">
                {switchingTheme ? (
                  <Loader2 className="h-3 w-3 shrink-0 animate-spin text-[var(--rh-brand-text)]" />
                ) : (
                  <SparklesIcon className="h-3 w-3 shrink-0 text-[var(--rh-brand-text)]" />
                )}
                <span className="truncate">{switcherDisplayText}</span>
              </span>
              <ChevronDownIcon
                className={cn(
                  'h-3 w-3 shrink-0 text-[var(--rh-text-muted)] transition-transform',
                  themeMenuOpen && 'rotate-180',
                )}
              />
            </PopoverTrigger>
            <PopoverPopup
              side="bottom"
              align="end"
              sideOffset={6}
              data-testid="monitor-skin-popover"
              className="flex max-h-[360px] w-[276px] flex-col overflow-hidden p-1"
            >
              <div
                ref={themeListRef}
                role="listbox"
                aria-label={t('core.monitor.themeSwitcher.label')}
                className="flex min-h-0 flex-1 flex-col gap-0.5 overflow-y-auto pr-0.5"
              >
                <button
                  type="button"
                  role="option"
                  aria-selected={selectedSwitcherId === 'sync'}
                  data-selected={selectedSwitcherId === 'sync' ? 'true' : undefined}
                  data-testid="monitor-skin-option-sync"
                  onClick={() => void handleSelectLocalTheme('sync')}
                  className={cn(
                    'flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border-0 px-2 py-1.5 text-left text-[11.5px] transition-colors',
                    selectedSwitcherId === 'sync'
                      ? 'bg-[var(--rh-primary-soft)] font-medium text-[var(--rh-brand-text)]'
                      : 'bg-transparent text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-subtle)]',
                  )}
                >
                  <span className="inline-flex min-w-0 items-center gap-1.5">
                    <span className="inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center">
                      {selectedSwitcherId === 'sync' && <CheckIcon className="h-3 w-3" />}
                    </span>
                    <span className="truncate">{t('core.monitor.themeSwitcher.followCloud')}</span>
                  </span>
                  <span className="shrink-0 text-[10px] text-[var(--rh-text-muted)]">1:1</span>
                </button>

                <div className="px-2 pt-1.5 pb-0.5 text-[10px] font-semibold text-[var(--rh-text-muted)]">
                  {t('core.monitor.themeSwitcher.bundledGroup')}
                </div>
                {BUNDLED_THEMES.map((theme) => {
                  const isSelected = selectedSwitcherId === theme.id;
                  return (
                    <button
                      key={theme.id}
                      type="button"
                      role="option"
                      aria-selected={isSelected}
                      data-selected={isSelected ? 'true' : undefined}
                      data-testid={`monitor-skin-option-${theme.id}`}
                      onClick={() => void handleSelectLocalTheme(theme.id)}
                      className={cn(
                        'flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border-0 px-2 py-1.5 text-left text-[11.5px] transition-colors',
                        isSelected
                          ? 'bg-[var(--rh-primary-soft)] font-medium text-[var(--rh-brand-text)]'
                          : 'bg-transparent text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-subtle)]',
                      )}
                    >
                      <span className="inline-flex min-w-0 items-center gap-1.5">
                        <span className="inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center">
                          {isSelected && <CheckIcon className="h-3 w-3" />}
                        </span>
                        <span className="truncate">
                          {theme.official
                            ? t('core.monitor.themeStore.officialDefault')
                            : theme.name}
                        </span>
                      </span>
                      <span className="shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                        {theme.official
                          ? t('core.monitor.themeStore.officialBadge')
                          : bundledThemeSet.has(theme.id)
                            ? t('core.monitor.themeStore.bundledBadge')
                            : ''}
                      </span>
                    </button>
                  );
                })}

                <div className="my-1 border-t border-[var(--rh-border-subtle)]" />
                <div className="px-2 pt-1 pb-0.5 text-[10px] font-semibold text-[var(--rh-text-muted)]">
                  {t('core.monitor.themeSwitcher.onDemandGroup')}
                </div>
                {ON_DEMAND_THEMES.map((theme) => {
                  const isSelected = selectedSwitcherId === theme.id;
                  return (
                    <button
                      key={theme.id}
                      type="button"
                      role="option"
                      aria-selected={isSelected}
                      data-selected={isSelected ? 'true' : undefined}
                      data-testid={`monitor-skin-option-${theme.id}`}
                      onClick={() => void handleSelectLocalTheme(theme.id)}
                      className={cn(
                        'flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border-0 px-2 py-1.5 text-left text-[11.5px] transition-colors',
                        isSelected
                          ? 'bg-[var(--rh-primary-soft)] font-medium text-[var(--rh-brand-text)]'
                          : 'bg-transparent text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-subtle)]',
                      )}
                    >
                      <span className="inline-flex min-w-0 items-center gap-1.5">
                        <span className="inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center">
                          {isSelected && <CheckIcon className="h-3 w-3" />}
                        </span>
                        <span className="truncate">
                          {theme.official
                            ? t('core.monitor.themeStore.officialDefault')
                            : theme.name}
                        </span>
                      </span>
                      <span className="shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                        {cachedThemeSet.has(theme.id)
                          ? t('core.monitor.themeStore.cachedBadge')
                          : t('core.monitor.themeStore.onDemandBadge')}
                      </span>
                    </button>
                  );
                })}
              </div>
            </PopoverPopup>
          </Popover>

          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid="monitor-open-theme-store"
            onClick={() => setThemeStoreOpen(true)}
          >
            <PaletteIcon className="h-3 w-3" />
            <span className="hidden sm:inline">{t('core.monitor.themeStoreBtn')}</span>
          </Button>

          <Popover open={quickOpsOpen} onOpenChange={setQuickOpsOpen}>
            <PopoverTrigger
              data-testid="monitor-quick-ops-btn"
              className={cn(
                'inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2 text-[11.5px] font-medium text-[var(--rh-text-primary)] transition-colors hover:bg-[var(--rh-bg-subtle)]',
                quickOpsOpen && 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]',
              )}
            >
              <WrenchIcon className="h-3 w-3" />
              <span className="hidden md:inline">{t('core.monitor.quickOps.btn')}</span>
              <MonitorQuickOpsAttentionBadge
                hosts={hosts}
                panelServers={panelServers}
                nodes={nodes}
                locale={locale}
                monthlyQuotaWarnPct={settings.probeHub?.monthlyQuotaWarnPct}
                staticMetaByHost={staticMetaByHost}
              />
            </PopoverTrigger>
            <PopoverPopup
              align="end"
              sideOffset={6}
              data-testid="monitor-quick-ops-popover"
              className="flex max-h-[76vh] w-[460px] max-w-[calc(100vw-24px)] flex-col gap-2.5 overflow-hidden p-3"
            >
              {quickOpsOpen && (
                <MonitorQuickOpsBody
                  locale={locale}
                  hosts={hosts}
                  panelServers={panelServers}
                  nodes={nodes}
                  monthlyQuotaWarnPct={settings.probeHub?.monthlyQuotaWarnPct}
                  staticMetaByHost={staticMetaByHost}
                  quickSearch={quickSearch}
                  onQuickSearchChange={setQuickSearch}
                  adoptingId={adoptingId}
                  linkingServerId={linkingServerId}
                  linkTargetHostId={linkTargetHostId}
                  deployingHostId={deployingHostId}
                  onSetLinkingServerId={setLinkingServerId}
                  onSetLinkTargetHostId={setLinkTargetHostId}
                  onAdoptNewHost={handleAdoptNewHost}
                  onConfirmLinkHost={handleConfirmLinkHost}
                  onDeployProbeToHost={handleDeployProbeToHost}
                  onInspectItem={handleInspectItem}
                  onCloseQuickOps={handleCloseQuickOps}
                  onOpenHostSsh={onOpenHostSsh}
                  onOpenHostSftp={onOpenHostSftp}
                  onRunHostFlow={onRunHostFlow}
                  onAskAgentAboutItem={onAskAgent ? handleAskAgentAboutItem : undefined}
                />
              )}
            </PopoverPopup>
          </Popover>

          <Button
            type="button"
            size="xs"
            variant="ghost"
            disabled={refreshing}
            data-testid="monitor-refresh-btn"
            title={t('core.monitor.refreshBtn')}
            aria-label={t('core.monitor.refreshBtn')}
            onClick={() => void refreshManual()}
          >
            <RefreshCwIcon className={cn('h-3.5 w-3.5', refreshing && 'animate-spin')} />
          </Button>

          {resolvedPanelUrl && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              data-testid="monitor-open-panel-btn"
              title={t('core.monitor.openWebPanelBtn')}
              aria-label={t('core.monitor.openWebPanelBtn')}
              onClick={() => void openExternalUrl(resolvedPanelUrl)}
            >
              <ExternalLinkIcon className="h-3.5 w-3.5" />
            </Button>
          )}

          {onOpenProbeSettings && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              data-testid="monitor-open-settings-btn"
              title={t('core.monitor.hubSettingsBtn')}
              aria-label={t('core.monitor.hubSettingsBtn')}
              onClick={onOpenProbeSettings}
            >
              <SettingsIcon className="h-3.5 w-3.5" />
            </Button>
          )}
        </div>
      </div>

      {(errorMsg || noticeMsg) && (
        <div
          className={cn(
            'flex shrink-0 items-center justify-between gap-2 border-b px-3 py-1 text-[11.5px]',
            errorMsg
              ? 'border-[var(--rh-danger)]/30 bg-[var(--rh-danger-soft)] text-[var(--rh-danger)]'
              : 'border-[var(--rh-success)]/30 bg-[var(--rh-success-soft)] text-[var(--rh-success)]',
          )}
          data-testid={errorMsg ? 'monitor-error-banner' : 'monitor-notice-banner'}
        >
          <span className="truncate">{errorMsg || noticeMsg}</span>
          <button
            type="button"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => {
              setErrorMsg('');
              setNoticeMsg('');
            }}
            className="inline-flex h-4 w-4 shrink-0 cursor-pointer items-center justify-center rounded border-0 bg-transparent text-current opacity-75 hover:opacity-100"
          >
            <XIcon className="h-3 w-3" />
          </button>
        </div>
      )}

      <div
        className="relative min-h-0 flex-1 overflow-hidden"
        onPointerDown={() => {
          iframeInteractedRef.current = true;
        }}
        onMouseDown={() => {
          iframeInteractedRef.current = true;
        }}
      >
        {effectiveIframeUrl ? (
          <iframe
            key={effectiveIframeUrl}
            ref={iframeRef}
            data-testid="cfsm-panel-iframe"
            title={resolvedSiteTitle || t('core.monitor.title')}
            src={effectiveIframeUrl}
            className={cn(
              'block h-full w-full border-0',
              (themeMenuOpen || quickOpsOpen) && 'pointer-events-none',
            )}
            allow="autoplay; clipboard-write"
          />
        ) : (
          <div
            className="flex h-full w-full items-center justify-center gap-2 text-[12px] text-[var(--rh-text-muted)]"
            data-testid="cfsm-panel-connecting"
          >
            <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-brand-text)]" />
            <span>{t('core.monitor.panelStarting')}</span>
          </div>
        )}
      </div>

      {themeStoreOpen && (
        <Suspense fallback={null}>
          <LazyCloudThemeStoreDialog
            open={themeStoreOpen}
            locale={locale}
            activeLocalTheme={configuredTheme}
            activeLocalThemeId={activeThemeId}
            activeLocalThemeUrl={localPanelInfo?.activeThemeUrl}
            cachedThemeIds={localPanelInfo?.cachedThemes}
            onOpenChange={setThemeStoreOpen}
            onLocalThemeApplied={handleLocalThemeAppliedFromStore}
            onThemeApplied={() => {
              void hydrateLocal(false);
            }}
            onThemeLoaded={(st) => {
              setMonitorMeta({
                activeThemeName: st.activeThemeName,
                activeThemeUrl: st.activeThemeUrl,
                siteTitle: st.siteTitle ?? '',
              });
            }}
          />
        </Suspense>
      )}

      {detailItemKey && (
        <MonitorDetailDialogHost
          detailItemKey={detailItemKey}
          hosts={hosts}
          panelServers={panelServers}
          nodes={nodes}
          locale={locale}
          monthlyQuotaWarnPct={settings.probeHub?.monthlyQuotaWarnPct}
          staticMetaByHost={staticMetaByHost}
          panelUrl={resolvedPanelUrl}
          onClose={handleCloseDetail}
          onSelectItem={handleInspectItem}
          onOpenHostSsh={onOpenHostSsh}
          onOpenHostSftp={onOpenHostSftp}
          onOpenHostOverview={onOpenHostOverview}
          onRunHostFlow={onRunHostFlow}
          onAskAgent={onAskAgent ? handleAskAgentAboutItem : undefined}
        />
      )}
    </div>
  );
}

export const MonitorDashboard = memo(MonitorDashboardImpl);
