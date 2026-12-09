import {
  ArrowDownIcon,
  ArrowUpIcon,
  CpuIcon,
  ExternalLinkIcon,
  FolderIcon,
  GitBranchIcon,
  GlobeIcon,
  Loader2,
  NetworkIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  ShieldCheckIcon,
  Trash2Icon,
  WrenchIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useMemo, useRef } from 'react';
import {
  Badge,
  Button,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@/components/ui';
import {
  formatBytesAscii,
  formatSpeedAscii,
  isPureAscii,
  safeMonoAscii,
  tFallback,
  type CoreServiceStatus,
  type ExternalProxyProfile,
  type ProxyMode,
  type ProxyRuntimeStatus,
  type ProxySourceKind,
  type ProxySubscriptionProfileOption,
} from '@/lib/proxy-types';
import { useProxyTrafficHistory } from '@/lib/runtime-stores';

export type DashboardCardId =
  | 'uploadTraffic'
  | 'downloadTraffic'
  | 'status'
  | 'connections'
  | 'systemProxy'
  | 'tunMode'
  | 'clashMode'
  | 'profile';

export interface DashboardCardConfig {
  id: DashboardCardId;
  enabled: boolean;
}

export const DASHBOARD_CARDS_STORAGE_KEY = 'rh-proxy-dashboard-cards';

export const DEFAULT_DASHBOARD_CARDS: DashboardCardConfig[] = [
  { id: 'uploadTraffic', enabled: true },
  { id: 'downloadTraffic', enabled: true },
  { id: 'status', enabled: true },
  { id: 'connections', enabled: true },
  { id: 'systemProxy', enabled: true },
  { id: 'tunMode', enabled: true },
  { id: 'clashMode', enabled: true },
  { id: 'profile', enabled: true },
];

const VALID_CARD_IDS = new Set<DashboardCardId>(DEFAULT_DASHBOARD_CARDS.map((c) => c.id));

export function loadDashboardCards(): DashboardCardConfig[] {
  try {
    if (typeof window === 'undefined' || !window.localStorage) {
      return DEFAULT_DASHBOARD_CARDS.map((c) => ({ ...c }));
    }
    const raw = window.localStorage.getItem(DASHBOARD_CARDS_STORAGE_KEY);
    if (!raw) {
      return DEFAULT_DASHBOARD_CARDS.map((c) => ({ ...c }));
    }
    const parsed = JSON.parse(raw) as unknown;
    if (!Array.isArray(parsed)) {
      return DEFAULT_DASHBOARD_CARDS.map((c) => ({ ...c }));
    }
    const seen = new Set<DashboardCardId>();
    const result: DashboardCardConfig[] = [];
    for (const item of parsed) {
      if (
        item &&
        typeof item === 'object' &&
        'id' in item &&
        typeof (item as { id: unknown }).id === 'string'
      ) {
        const id = (item as { id: string }).id as DashboardCardId;
        if (VALID_CARD_IDS.has(id) && !seen.has(id)) {
          seen.add(id);
          result.push({
            id,
            enabled: id === 'profile' ? true : Boolean((item as { enabled?: unknown }).enabled ?? true),
          });
        }
      }
    }
    for (const def of DEFAULT_DASHBOARD_CARDS) {
      if (!seen.has(def.id)) {
        result.push({ ...def });
      }
    }
    return result;
  } catch {
    return DEFAULT_DASHBOARD_CARDS.map((c) => ({ ...c }));
  }
}

export function saveDashboardCards(cards: DashboardCardConfig[]): void {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return;
    window.localStorage.setItem(DASHBOARD_CARDS_STORAGE_KEY, JSON.stringify(cards));
  } catch {
    // ignore storage quota/privacy mode errors
  }
}

export interface ProxyOverviewViewProps {
  locale: string;
  status: ProxyRuntimeStatus;
  serviceStatus?: CoreServiceStatus | null;
  upHistory?: number[];
  downHistory?: number[];
  subscriptionProfiles: ProxySubscriptionProfileOption[];
  externalProfiles: ExternalProxyProfile[];
  dashboardCards?: DashboardCardConfig[];
  busyAction?: string | null;
  refreshingProfileId?: string | null;
  refreshingBuiltin?: boolean;
  onSelectMode: (mode: ProxyMode) => void | Promise<void>;
  onSelectProfile: (sourceKind: ProxySourceKind, profileId: string) => void | Promise<void>;
  onToggleSystemProxy: (enabled: boolean) => void | Promise<void>;
  onToggleTunMode?: (enabled: boolean) => void | Promise<void>;
  onInstallCoreService?: () => void | Promise<void>;
  onOpenAddProfile: () => void;
  onRefreshBuiltinProfile?: () => void | Promise<void>;
  onOpenEditBuiltinProfile?: () => void;
  onEditExternalProfile?: (profile: ExternalProxyProfile) => void;
  onRefreshRemoteProfile?: (id: string) => void | Promise<void>;
  onDeleteExternalProfile?: (id: string) => void | Promise<void>;
  onEditRoutingPolicy?: () => void;
}

function buildSparklinePaths(samples: number[], width = 176, height = 36): {
  linePoints: string;
  areaPath: string;
} {
  const clean = samples.length >= 2 ? samples.slice(-60) : [0, ...samples, 0];
  const maxVal = Math.max(1, ...clean);
  const padX = 2;
  const padTop = 4;
  const baseY = height - 2;
  const usableW = width - padX * 2;
  const usableH = baseY - padTop;
  const stepX = clean.length > 1 ? usableW / (clean.length - 1) : usableW;

  const coords = clean.map((v, i) => {
    const x = padX + i * stepX;
    const ratio = Math.max(0, Math.min(1, v / maxVal));
    const y = baseY - ratio * usableH;
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  });

  const linePoints = coords.join(' ');
  const firstX = padX.toFixed(1);
  const lastX = (padX + (clean.length - 1) * stepX).toFixed(1);
  const areaPath = `M${coords[0]} ${coords
    .slice(1)
    .map((pt) => `L${pt}`)
    .join(' ')} L${lastX},${baseY} L${firstX},${baseY} Z`;

  return { linePoints, areaPath };
}

function encodeProfileValue(sourceKind: ProxySourceKind, profileId: string): string {
  return `${sourceKind}::${profileId}`;
}

function decodeProfileValue(raw: string): { sourceKind: ProxySourceKind; profileId: string } | null {
  const sep = raw.indexOf('::');
  if (sep <= 0) return null;
  const kind = raw.slice(0, sep);
  const id = raw.slice(sep + 2);
  if ((kind === 'subscription_profile' || kind === 'external_file') && id) {
    return { sourceKind: kind, profileId: id };
  }
  return null;
}

function formatShortTimestampAscii(iso?: string): string {
  if (!iso) return '--';
  const parsed = Date.parse(iso);
  if (!Number.isFinite(parsed)) {
    return safeMonoAscii(iso.slice(0, 19));
  }
  const d = new Date(parsed);
  const yyyy = d.getFullYear();
  const mm = String(d.getMonth() + 1).padStart(2, '0');
  const dd = String(d.getDate()).padStart(2, '0');
  const hh = String(d.getHours()).padStart(2, '0');
  const mi = String(d.getMinutes()).padStart(2, '0');
  return `${yyyy}-${mm}-${dd} ${hh}:${mi}`;
}

function formatRelativeTimeLocalized(locale: string, iso?: string): string {
  if (!iso) return '--';
  const parsed = Date.parse(iso);
  if (!Number.isFinite(parsed)) return iso.slice(0, 16);
  const diffSec = Math.max(0, Math.floor((Date.now() - parsed) / 1000));
  if (diffSec < 60) {
    return tFallback(locale, 'proxy.profile.justNow', '刚刚', 'just now');
  }
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) {
    return tFallback(locale, 'proxy.profile.minsAgo', '{{count}} 分钟前', '{{count}}m ago', {
      count: mins,
    });
  }
  const hours = Math.floor(mins / 60);
  if (hours < 24) {
    return tFallback(locale, 'proxy.profile.hoursAgo', '{{count}} 小时前', '{{count}}h ago', {
      count: hours,
    });
  }
  return formatShortTimestampAscii(iso);
}

const CARD_CLS =
  'flex min-w-0 flex-col gap-3 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-4 shadow-[var(--rh-shadow-card)]';

function isWindowsHost(): boolean {
  if (typeof navigator === 'undefined') return true;
  return /win/i.test(navigator.platform || navigator.userAgent || '');
}

function pairGroupOf(id: DashboardCardId): 'traffic' | 'statistics' | 'proxyControls' | null {
  if (id === 'uploadTraffic' || id === 'downloadTraffic') return 'traffic';
  if (id === 'status' || id === 'connections') return 'statistics';
  if (id === 'systemProxy' || id === 'tunMode') return 'proxyControls';
  return null;
}

function modeGridColsClass(count: number): string {
  if (count === 2) return 'grid-cols-2';
  if (count === 4) return 'grid-cols-4';
  return 'grid-cols-3';
}

const ProxyTrafficSparkline = memo(function ProxyTrafficSparkline({
  kind,
  samplesOverride,
}: {
  kind: 'up' | 'down';
  samplesOverride?: number[];
}): React.ReactElement {
  const history = useProxyTrafficHistory();
  const samples = samplesOverride ?? (kind === 'up' ? history.upHistory : history.downHistory);
  const spark = useMemo(() => buildSparklinePaths(samples), [samples]);
  return (
    <div className="mt-0.5 flex h-[38px] items-end justify-end">
      <svg width="176" height="36" viewBox="0 0 176 36" aria-hidden="true" className="max-w-full">
        <path d={spark.areaPath} fill="var(--rh-bg-muted)" />
        <polyline
          fill="none"
          stroke="var(--rh-text-primary)"
          strokeWidth="1.5"
          strokeLinejoin="round"
          points={spark.linePoints}
        />
      </svg>
    </div>
  );
});

function ProxyOverviewViewImpl({
  locale,
  status,
  serviceStatus,
  upHistory,
  downHistory,
  subscriptionProfiles,
  externalProfiles,
  dashboardCards = DEFAULT_DASHBOARD_CARDS,
  busyAction,
  refreshingProfileId,
  refreshingBuiltin = false,
  onSelectMode,
  onSelectProfile,
  onToggleSystemProxy,
  onToggleTunMode,
  onInstallCoreService,
  onOpenAddProfile,
  onRefreshBuiltinProfile,
  onOpenEditBuiltinProfile,
  onEditExternalProfile,
  onRefreshRemoteProfile,
  onDeleteExternalProfile,
  onEditRoutingPolicy,
}: ProxyOverviewViewProps): React.ReactElement {
  const t = (key: string, zh: string, en: string, vars?: Record<string, string | number>) =>
    tFallback(locale, key, zh, en, vars);

  const modeRefs = useRef<Record<string, HTMLButtonElement | null>>({});

  const totalProfilesCount = subscriptionProfiles.length + externalProfiles.length;

  const allProfileOptions = useMemo(
    () => [
      ...subscriptionProfiles.map((p) => ({
        value: encodeProfileValue('subscription_profile', p.id),
        name: p.name,
      })),
      ...externalProfiles.map((p) => ({
        value: encodeProfileValue('external_file', p.id),
        name: p.name,
      })),
    ],
    [subscriptionProfiles, externalProfiles],
  );

  const rawSelectedValue = status.activeProfileId
    ? encodeProfileValue(status.activeSourceKind, status.activeProfileId)
    : '';
  const matchedOption = allProfileOptions.find((o) => o.value === rawSelectedValue);
  const selectedValue = matchedOption ? matchedOption.value : '';
  const displayProfileName =
    matchedOption?.name ||
    status.activeProfileName ||
    t('proxy.profile.none', '未选择配置', 'No profile selected');

  const activeExternal =
    status.activeSourceKind === 'external_file'
      ? externalProfiles.find((p) => p.id === status.activeProfileId)
      : undefined;

  const effectiveModeList = useMemo(() => {
    const raw = status.modeList ?? [];
    const seen = new Set<string>();
    const out: string[] = [];
    for (const item of raw) {
      const trimmed = item.trim();
      if (!trimmed) continue;
      const key = trimmed.toLowerCase();
      if (seen.has(key)) continue;
      seen.add(key);
      out.push(trimmed);
    }
    return out;
  }, [status.modeList]);

  const activeModeLower = (status.mode || '').trim().toLowerCase();
  const matchedModeCanonical =
    effectiveModeList.find((m) => m.toLowerCase() === activeModeLower) ??
    effectiveModeList[0] ??
    status.mode;

  const processGuardLabel = isWindowsHost() ? 'JobObject' : 'Guarded';

  const renderProfileCard = () => {
    const isRemote = activeExternal?.type === 'remote';
    const isRefreshingThis = Boolean(activeExternal && refreshingProfileId === activeExternal.id);

    return (
      <div className={CARD_CLS} data-testid="proxy-card-profile" key="profile">
        <div className="flex flex-wrap items-center justify-between gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
          <span className="inline-flex items-center gap-2">
            <FolderIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
            <span>{t('proxy.overview.profile', '配置', 'Profile')}</span>
          </span>
          <Button
            size="xs"
            variant="default"
            aria-label={t('proxy.profile.addNew', '新建或导入配置', 'Add or import profile')}
            title={t('proxy.profile.addNew', '新建或导入配置', 'Add or import profile')}
            data-testid="proxy-add-profile-btn"
            onClick={onOpenAddProfile}
          >
            <PlusIcon className="h-3.5 w-3.5" />
            <span>{t('proxy.profile.addBtn', '新建配置', 'New Profile')}</span>
          </Button>
        </div>

        {totalProfilesCount === 0 ? (
          <div
            className="flex flex-col items-center justify-center gap-2.5 rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-4 py-6 text-center"
            data-testid="proxy-profile-empty-state"
          >
            <div className="text-[13px] font-medium text-[var(--rh-text-muted)]">
              {t('proxy.profile.emptyTitle', '无配置', 'No profiles')}
            </div>
            <div className="max-w-[360px] text-[12px] text-[var(--rh-text-muted)]">
              {t(
                'proxy.profile.emptyHint',
                '暂无可用配置，请先新建本地/远程配置或在订阅中心创建方案。',
                'No profiles available yet. Create a local/remote profile or add a subscription profile.',
              )}
            </div>
            <Button
              size="sm"
              variant="primary"
              data-testid="proxy-profile-empty-add-btn"
              onClick={onOpenAddProfile}
            >
              <PlusIcon className="h-3.5 w-3.5" />
              <span>{t('proxy.profile.addBtn', '新建配置', 'New Profile')}</span>
            </Button>
          </div>
        ) : (
          <>
            <div className="min-w-0">
              <Select
                value={selectedValue || null}
                onValueChange={(val) => {
                  if (typeof val !== 'string') return;
                  const decoded = decodeProfileValue(val);
                  if (decoded) {
                    void onSelectProfile(decoded.sourceKind, decoded.profileId);
                  }
                }}
              >
                <SelectTrigger
                  aria-label={t('proxy.profile.selectAria', '当前生效配置', 'Active proxy profile')}
                  data-testid="proxy-profile-select"
                  className="h-9 rounded-[var(--rh-radius-md)] bg-[var(--rh-bg-subtle)] text-[13px]"
                >
                  <SelectValue>{displayProfileName}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  {subscriptionProfiles.length > 0 && (
                    <div className="px-2 py-1 text-[10.5px] font-semibold text-[var(--rh-text-muted)]">
                      {t('proxy.profile.groupBuiltin', '内置节点订阅方案', 'Built-in Subscription Profiles')}
                    </div>
                  )}
                  {subscriptionProfiles.map((p) => (
                    <SelectItem
                      key={`sub-${p.id}`}
                      value={encodeProfileValue('subscription_profile', p.id)}
                      data-testid={`proxy-profile-opt-sub-${p.id}`}
                    >
                      {p.name}
                    </SelectItem>
                  ))}
                  {externalProfiles.length > 0 && (
                    <div className="mt-1 border-t border-[var(--rh-border-subtle)] px-2 pt-1.5 pb-1 text-[10.5px] font-semibold text-[var(--rh-text-muted)]">
                      {t('proxy.profile.groupExternal', '本地与远程 sing-box 配置', 'Local & Remote sing-box Profiles')}
                    </div>
                  )}
                  {externalProfiles.map((p) => (
                    <SelectItem
                      key={`ext-${p.id}`}
                      value={encodeProfileValue('external_file', p.id)}
                      data-testid={`proxy-profile-opt-ext-${p.id}`}
                    >
                      {p.name}
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </div>

            {/* Metadata & Action Row */}
            <div
              className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] pt-2.5 text-[12px]"
              data-testid="proxy-profile-meta-row"
            >
              <div className="flex min-w-0 flex-wrap items-center gap-2 text-[var(--rh-text-muted)]">
                {status.activeSourceKind === 'external_file' ? (
                  isRemote ? (
                    <Badge variant="warning" data-testid="proxy-profile-type-badge">
                      <GlobeIcon className="h-3 w-3" />
                      <span>{t('proxy.profile.typeRemote', '远程 URL', 'Remote URL')}</span>
                    </Badge>
                  ) : (
                    <Badge variant="neutral" data-testid="proxy-profile-type-badge">
                      <span>{t('proxy.profile.typeLocal', '本地配置', 'Local Profile')}</span>
                    </Badge>
                  )
                ) : (
                  <>
                    <Badge variant="primary" data-testid="proxy-profile-type-badge">
                      <span>{t('proxy.profile.typeBuiltin', '内置订阅方案', 'Built-in Subscription')}</span>
                    </Badge>
                    <span
                      className="inline-flex items-center gap-1 text-[11.5px]"
                      data-testid="proxy-builtin-version"
                    >
                      <span>{t('proxy.profile.currentVersion', '当前版本', 'Version')}</span>
                      <span className="mono font-medium text-[var(--rh-text-secondary)]">
                        {typeof status.activeProfileVersion === 'number' &&
                        status.activeProfileVersion > 0
                          ? `v${status.activeProfileVersion}`
                          : '--'}
                      </span>
                    </span>
                    <span
                      className="inline-flex items-center gap-1 text-[11.5px]"
                      data-testid="proxy-builtin-last-updated"
                    >
                      <span>{t('proxy.profile.lastUpdatedShort', '最后更新', 'Last updated')} ·</span>
                      <span className="text-[var(--rh-text-secondary)]">
                        {formatRelativeTimeLocalized(locale, status.activeProfileLastUpdated)}
                      </span>
                    </span>
                    <span
                      className="text-[11.5px] text-[var(--rh-text-secondary)]"
                      data-testid="proxy-builtin-auto-status"
                    >
                      {status.activeProfileAutoUpdate
                        ? t('proxy.profile.autoUpdateOn', '自动更新：开', 'Auto-Update: On')
                        : t('proxy.profile.autoUpdateOff', '自动更新：关', 'Auto-Update: Off')}
                    </span>
                  </>
                )}

                {activeExternal && isRemote && (
                  <span className="inline-flex items-center gap-1 text-[11.5px]" data-testid="proxy-profile-last-updated">
                    <span>{t('proxy.profile.lastUpdated', '上次更新', 'Last updated')}:</span>
                    <span className="mono text-[var(--rh-text-secondary)]">
                      {formatShortTimestampAscii(activeExternal.lastUpdated || activeExternal.updatedAt)}
                    </span>
                  </span>
                )}

                {activeExternal && !isRemote && activeExternal.path && (
                  <span className="max-w-[340px] truncate text-[11.5px]" title={activeExternal.path}>
                    <span className={isPureAscii(activeExternal.path) ? 'mono' : ''}>
                      {isPureAscii(activeExternal.path)
                        ? safeMonoAscii(activeExternal.path)
                        : activeExternal.path}
                    </span>
                  </span>
                )}
              </div>

              <div className="flex flex-wrap items-center gap-1.5">
                {activeExternal && isRemote && onRefreshRemoteProfile && (
                  <Button
                    size="xs"
                    variant="default"
                    disabled={isRefreshingThis}
                    data-testid="proxy-refresh-remote-btn"
                    onClick={() => void onRefreshRemoteProfile(activeExternal.id)}
                  >
                    <RefreshCwIcon className={isRefreshingThis ? 'h-3 w-3 animate-spin' : 'h-3 w-3'} />
                    <span>{t('proxy.profile.updateRemote', '更新', 'Update')}</span>
                  </Button>
                )}

                {activeExternal && onEditExternalProfile && (
                  <Button
                    size="xs"
                    variant="default"
                    data-testid="proxy-edit-profile-btn"
                    onClick={() => onEditExternalProfile(activeExternal)}
                  >
                    <PencilIcon className="h-3 w-3" />
                    <span>
                      {isRemote
                        ? t('proxy.profile.editViewJson', '编辑 / 查看 JSON', 'Edit / View JSON')
                        : t('proxy.profile.editJson', '编辑 JSON', 'Edit JSON')}
                    </span>
                  </Button>
                )}

                {activeExternal && onDeleteExternalProfile && (
                  <Button
                    size="xs"
                    variant="ghost"
                    aria-label={t('proxy.profile.deleteExternal', '删除配置', 'Delete profile')}
                    data-testid="proxy-delete-external-btn"
                    onClick={() => void onDeleteExternalProfile(activeExternal.id)}
                  >
                    <Trash2Icon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
                    <span>{t('proxy.common.delete', '删除', 'Delete')}</span>
                  </Button>
                )}

                {status.activeSourceKind === 'subscription_profile' && onRefreshBuiltinProfile && (
                  <Button
                    size="xs"
                    variant="default"
                    disabled={refreshingBuiltin || Boolean(busyAction)}
                    data-testid="proxy-refresh-builtin-btn"
                    onClick={() => void onRefreshBuiltinProfile()}
                  >
                    <RefreshCwIcon
                      className={refreshingBuiltin ? 'h-3 w-3 animate-spin' : 'h-3 w-3'}
                    />
                    <span>{t('proxy.profile.refreshBuiltinBtn', '更新订阅', 'Update Subscription')}</span>
                  </Button>
                )}

                {status.activeSourceKind === 'subscription_profile' && onOpenEditBuiltinProfile && (
                  <Button
                    size="xs"
                    variant="default"
                    disabled={Boolean(busyAction)}
                    data-testid="proxy-edit-builtin-btn"
                    onClick={onOpenEditBuiltinProfile}
                  >
                    <PencilIcon className="h-3 w-3" />
                    <span>{t('proxy.profile.editBuiltinBtn', '编辑配置', 'Edit Profile')}</span>
                  </Button>
                )}

                {status.activeSourceKind === 'subscription_profile' && onEditRoutingPolicy && (
                  <Button
                    size="xs"
                    variant="ghost"
                    data-testid="proxy-edit-routing-btn"
                    onClick={onEditRoutingPolicy}
                  >
                    <span>{t('proxy.profile.editRouting', '编辑分流策略', 'Edit Routing')}</span>
                    <ExternalLinkIcon className="h-3 w-3" />
                  </Button>
                )}
              </div>
            </div>

            {status.activeSourceKind === 'subscription_profile' &&
              typeof status.latestPublishedVersion === 'number' &&
              status.latestPublishedVersion > (status.activeProfileVersion ?? 0) && (
                <div
                  className="text-[11.5px] text-[var(--rh-text-muted)]"
                  data-testid="proxy-profile-update-hint"
                >
                  {t(
                    'proxy.profile.newPublishedHint',
                    '发布中心有新版 v{{version}}',
                    'New version v{{version}} available in Publish Center',
                    { version: status.latestPublishedVersion },
                  )}
                </div>
              )}
          </>
        )}
      </div>
    );
  };

  // Stopped state (authentic SFW): ONLY render the permanent Profile card!
  if (!status.running) {
    return (
      <section
        className="flex min-w-0 flex-col gap-3.5"
        aria-label={t('proxy.overview.aria', '仪表盘概述', 'Proxy Overview')}
        data-testid="proxy-view-overview"
      >
        {renderProfileCard()}
      </section>
    );
  }

  const renderSingleCard = (id: DashboardCardId): React.ReactNode => {
    switch (id) {
      case 'uploadTraffic':
        return (
          <div className={CARD_CLS} data-testid="proxy-card-upload" key="uploadTraffic">
            <div className="flex items-center justify-between gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
              <span className="inline-flex items-center gap-2">
                <ArrowUpIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
                <span>{t('proxy.overview.upload', '上传', 'Upload')}</span>
              </span>
            </div>
            <div>
              <div className="mono text-[24px] leading-[1.15] font-medium tracking-[-0.02em] text-[var(--rh-text-primary)]">
                {formatSpeedAscii(status.upRateBps)}
              </div>
              <div className="mono mt-1 text-[12.5px] text-[var(--rh-text-muted)]">
                {formatBytesAscii(status.upTotalBytes)}
              </div>
            </div>
            <ProxyTrafficSparkline kind="up" samplesOverride={upHistory} />
          </div>
        );

      case 'downloadTraffic':
        return (
          <div className={CARD_CLS} data-testid="proxy-card-download" key="downloadTraffic">
            <div className="flex items-center justify-between gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
              <span className="inline-flex items-center gap-2">
                <ArrowDownIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
                <span>{t('proxy.overview.download', '下载', 'Download')}</span>
              </span>
            </div>
            <div>
              <div className="mono text-[24px] leading-[1.15] font-medium tracking-[-0.02em] text-[var(--rh-text-primary)]">
                {formatSpeedAscii(status.downRateBps)}
              </div>
              <div className="mono mt-1 text-[12.5px] text-[var(--rh-text-muted)]">
                {formatBytesAscii(status.downTotalBytes)}
              </div>
            </div>
            <ProxyTrafficSparkline kind="down" samplesOverride={downHistory} />
          </div>
        );

      case 'status':
        return (
          <div className={CARD_CLS} data-testid="proxy-card-status" key="status">
            <div className="flex items-center justify-between gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
              <span className="inline-flex items-center gap-2">
                <CpuIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
                <span>{t('proxy.overview.status', '状态', 'Status')}</span>
              </span>
              <Badge variant="success" data-testid="proxy-overview-state-badge">
                {t('proxy.state.running', '运行中', 'Running')}
              </Badge>
            </div>
            <div className="flex flex-col gap-1.5 text-[13px]">
              <div className="flex items-center justify-between gap-2">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.overview.memory', '内存', 'Memory')}
                </span>
                <span
                  className="mono font-medium text-[var(--rh-text-primary)]"
                  data-testid="proxy-overview-memory"
                >
                  {formatBytesAscii(status.memoryBytes)}
                </span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.overview.pidGuard', '进程守护', 'Process / Guard')}
                </span>
                <span className="mono font-medium text-[var(--rh-text-primary)]">
                  {status.pid > 0 ? `PID ${status.pid} | ${processGuardLabel}` : processGuardLabel}
                </span>
              </div>
            </div>
          </div>
        );

      case 'connections':
        return (
          <div className={CARD_CLS} data-testid="proxy-card-connections" key="connections">
            <div className="flex items-center justify-between gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
              <span className="inline-flex items-center gap-2">
                <NetworkIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
                <span>{t('proxy.overview.connections', '连接', 'Connections')}</span>
              </span>
            </div>
            <div className="flex flex-col gap-1.5 text-[13px]">
              <div className="flex items-center justify-between gap-2">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.overview.activeConn', '活跃连接', 'Active')}
                </span>
                <span
                  className="mono font-medium text-[var(--rh-text-primary)]"
                  data-testid="proxy-overview-active-connections"
                >
                  {status.activeConnections}
                </span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.overview.mixedInbound', 'Mixed 监听', 'Mixed Inbound')}
                </span>
                <span className="mono font-medium text-[var(--rh-text-primary)]">
                  {safeMonoAscii(status.mixedListen || `127.0.0.1:${status.mixedPort || 7897}`)}
                </span>
              </div>
            </div>
          </div>
        );

      case 'systemProxy':
        return (
          <div className={CARD_CLS} data-testid="proxy-sysproxy-card" key="systemProxy">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex min-w-0 flex-col gap-1">
                <div className="inline-flex items-center gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
                  <ShieldCheckIcon className="h-4 w-4 shrink-0 text-[var(--rh-success)]" />
                  <span>{t('proxy.overview.sysHttpProxy', '系统 HTTP 代理', 'System HTTP Proxy')}</span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5 text-[12px] text-[var(--rh-text-muted)]">
                  <span className="mono text-[var(--rh-text-secondary)]">
                    {safeMonoAscii(status.mixedListen || `127.0.0.1:${status.mixedPort || 7897}`)}
                  </span>
                  <span>·</span>
                  <span>
                    {t(
                      'proxy.overview.antiLoopExempt',
                      '已豁免 {{count}} 台纳管主机直连',
                      '{{count}} managed hosts exempted Direct',
                      { count: status.antiLoopHostCount },
                    )}
                  </span>
                </div>
              </div>
              <Switch
                checked={status.systemProxyEnabled}
                disabled={busyAction === 'sysproxy'}
                aria-label={t('proxy.overview.sysProxySwitch', '系统代理开关', 'Toggle system proxy')}
                data-testid="proxy-overview-sysproxy-switch"
                onCheckedChange={(checked) => void onToggleSystemProxy(checked)}
              />
            </div>
          </div>
        );

      case 'tunMode': {
        const tunActive = Boolean(status.tunEnabled);
        const serviceInstalled = Boolean(serviceStatus?.installed ?? status.serviceInstalled);
        const serviceRunning = Boolean(serviceStatus?.running ?? status.serviceRunning);
        const serviceSupported = serviceStatus ? serviceStatus.supported : true;
        const tunStackLabel = status.tunStack || 'mixed';
        const tunIfaceLabel = status.tunInterface || 'RouteHelmTun';
        const startupMs = status.startupMs ?? 0;
        const cachedRuleSets = status.cachedRuleSets ?? 0;

        return (
          <div className={CARD_CLS} data-testid="proxy-tun-card" key="tunMode">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex min-w-0 flex-col gap-1">
                <div className="flex flex-wrap items-center gap-1.5 text-[13px] font-semibold text-[var(--rh-text-primary)]">
                  <NetworkIcon
                    className={
                      tunActive
                        ? 'h-4 w-4 shrink-0 text-[var(--rh-brand-text)]'
                        : 'h-4 w-4 shrink-0 text-[var(--rh-text-muted)]'
                    }
                  />
                  <span>{t('proxy.tun.cardTitle', 'TUN 模式', 'TUN Mode')}</span>
                  {tunActive && (
                    <Badge variant="primary" data-testid="proxy-tun-priv-badge">
                      <span className="mono">
                        {safeMonoAscii(status.runningViaService ? 'Service' : 'Admin')}
                      </span>
                    </Badge>
                  )}
                  {tunActive && startupMs > 0 && (
                    <Badge variant="neutral" data-testid="proxy-tun-startup-badge">
                      <span className="mono">{safeMonoAscii(`${startupMs}ms`)}</span>
                    </Badge>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-1.5 text-[12px] text-[var(--rh-text-muted)]">
                  {tunActive ? (
                    <>
                      <span
                        className="mono text-[var(--rh-text-secondary)]"
                        data-testid="proxy-tun-stack-iface"
                      >
                        {safeMonoAscii(`${tunStackLabel} | ${tunIfaceLabel}`)}
                      </span>
                      {cachedRuleSets > 0 && (
                        <>
                          <span>·</span>
                          <span data-testid="proxy-tun-cached-rulesets">
                            {t(
                              'proxy.tun.cachedRuleSetsShort',
                              '{{count}} 项规则缓存',
                              '{{count}} cached rule-sets',
                              { count: cachedRuleSets },
                            )}
                          </span>
                        </>
                      )}
                    </>
                  ) : serviceRunning ? (
                    <span>
                      {t(
                        'proxy.tun.readyWithService',
                        '核心服务已运行，可一键透明接管全局流量',
                        'Core Service ready for transparent full-tunnel routing',
                      )}
                    </span>
                  ) : !serviceInstalled && serviceSupported ? (
                    <>
                      <span>
                        {t(
                          'proxy.tun.serviceNotInstalledHint',
                          '未安装核心服务',
                          'Core Service not installed',
                        )}
                      </span>
                      {onInstallCoreService && (
                        <Button
                          size="xs"
                          variant="default"
                          disabled={busyAction === 'service' || busyAction === 'tun'}
                          data-testid="proxy-overview-install-service-btn"
                          onClick={() => void onInstallCoreService()}
                        >
                          {busyAction === 'service' ? (
                            <Loader2 className="h-3 w-3 animate-spin" />
                          ) : (
                            <WrenchIcon className="h-3 w-3" />
                          )}
                          <span>{t('proxy.service.installBtnShort', '安装服务', 'Install Service')}</span>
                        </Button>
                      )}
                    </>
                  ) : (
                    <span>
                      {t(
                        'proxy.tun.offDesc',
                        '开启后接管终端与全系统流量',
                        'Transparent virtual interface for desktop and CLI traffic',
                      )}
                    </span>
                  )}
                </div>
              </div>
              <Switch
                checked={tunActive}
                disabled={busyAction === 'tun' || busyAction === 'service' || !onToggleTunMode}
                aria-label={t('proxy.tun.switchAria', 'TUN 模式开关', 'Toggle TUN mode')}
                data-testid="proxy-overview-tun-switch"
                onCheckedChange={(checked) => void onToggleTunMode?.(checked)}
              />
            </div>
          </div>
        );
      }

      case 'clashMode': {
        if (effectiveModeList.length <= 1) {
          return null;
        }
        const modeDesc =
          activeModeLower === 'rule'
            ? t('proxy.mode.ruleDesc', '按分流规则智能路由', 'Smart split routing by rules')
            : activeModeLower === 'global'
              ? t(
                  'proxy.mode.globalDesc',
                  '全局代理（仍保留防自环直连）',
                  'Global proxy (Anti-Loop Direct preserved)',
                )
              : activeModeLower === 'direct'
                ? t('proxy.mode.directDesc', '全部流量直连', 'Direct connection for all traffic')
                : t('proxy.mode.customDesc', '配置自定义路由模式', 'Custom config routing mode');

        return (
          <div className={CARD_CLS} data-testid="proxy-card-mode" key="clashMode">
            <div className="flex items-center justify-between gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
              <span className="inline-flex items-center gap-2">
                <GitBranchIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
                <span>{t('proxy.overview.mode', '模式', 'Mode')}</span>
              </span>
              <span className="text-[11.5px] font-normal text-[var(--rh-text-muted)]">
                {modeDesc}
              </span>
            </div>

            {effectiveModeList.length <= 4 ? (
              <div
                className={`grid ${modeGridColsClass(effectiveModeList.length)} rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-[3px]`}
                role="radiogroup"
                aria-label={t('proxy.overview.modeAria', '代理模式', 'Proxy mode')}
                data-testid="proxy-mode-track"
                onKeyDown={(e) => {
                  if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
                  const idx = effectiveModeList.findIndex(
                    (item) => item.toLowerCase() === activeModeLower,
                  );
                  if (idx < 0) return;
                  e.preventDefault();
                  const nextIdx =
                    e.key === 'ArrowRight'
                      ? (idx + 1) % effectiveModeList.length
                      : (idx - 1 + effectiveModeList.length) % effectiveModeList.length;
                  const nextMode = effectiveModeList[nextIdx];
                  modeRefs.current[nextMode]?.focus();
                  void onSelectMode(nextMode);
                }}
              >
                {effectiveModeList.map((modeName) => {
                  const active = modeName.toLowerCase() === activeModeLower;
                  const ascii = isPureAscii(modeName);
                  return (
                    <button
                      key={modeName}
                      ref={(el) => {
                        modeRefs.current[modeName] = el;
                      }}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      tabIndex={active ? 0 : -1}
                      disabled={busyAction === 'mode'}
                      data-testid={`proxy-mode-${modeName.toLowerCase()}`}
                      onClick={() => void onSelectMode(modeName)}
                      className={
                        active
                          ? `${ascii ? 'mono ' : ''}h-[31px] cursor-pointer truncate rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2 text-[12.5px] font-semibold text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-card)] transition-all [[data-theme=dark]_&]:border-[var(--rh-border-default)] [[data-theme=dark]_&]:bg-[var(--rh-bg-muted)]`
                          : `${ascii ? 'mono ' : ''}h-[31px] cursor-pointer truncate rounded-full border border-transparent bg-transparent px-2 text-[12.5px] font-medium text-[var(--rh-text-secondary)] transition-all hover:text-[var(--rh-text-primary)]`
                      }
                    >
                      {ascii ? safeMonoAscii(modeName) : modeName}
                    </button>
                  );
                })}
              </div>
            ) : (
              <Select
                value={matchedModeCanonical}
                onValueChange={(val) => {
                  if (typeof val === 'string' && val) {
                    void onSelectMode(val);
                  }
                }}
              >
                <SelectTrigger
                  aria-label={t('proxy.overview.modeAria', '代理模式', 'Proxy mode')}
                  data-testid="proxy-mode-select"
                  className="h-9 rounded-[var(--rh-radius-md)] bg-[var(--rh-bg-subtle)] text-[13px]"
                >
                  <SelectValue>{matchedModeCanonical}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  {effectiveModeList.map((modeName) => (
                    <SelectItem
                      key={modeName}
                      value={modeName}
                      data-testid={`proxy-mode-opt-${modeName.toLowerCase()}`}
                    >
                      {modeName}
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            )}
          </div>
        );
      }

      case 'profile':
        return renderProfileCard();

      default:
        return null;
    }
  };

  // Group enabled cards into rows: paired cards render 2-col when adjacent & both enabled,
  // or auto-expand full-width when only 1 of the pair is enabled.
  const enabledCards = dashboardCards.filter((c) => {
    if (c.id === 'profile') return true;
    if (!c.enabled) return false;
    if (c.id === 'clashMode' && effectiveModeList.length <= 1) return false;
    return true;
  });

  const rows: React.ReactNode[] = [];
  for (let i = 0; i < enabledCards.length; i += 1) {
    const curr = enabledCards[i];
    const next = enabledCards[i + 1];
    const currGroup = pairGroupOf(curr.id);
    if (currGroup && next && pairGroupOf(next.id) === currGroup) {
      rows.push(
        <div
          key={`pair-${curr.id}-${next.id}`}
          className="grid grid-cols-1 gap-3.5 @[540px]:grid-cols-2"
        >
          {renderSingleCard(curr.id)}
          {renderSingleCard(next.id)}
        </div>,
      );
      i += 1;
    } else {
      const rendered = renderSingleCard(curr.id);
      if (rendered) {
        rows.push(
          <div key={`single-${curr.id}`} className="grid grid-cols-1">
            {rendered}
          </div>,
        );
      }
    }
  }

  return (
    <section
      className="flex min-w-0 flex-col gap-3.5"
      aria-label={t('proxy.overview.aria', '仪表盘概述', 'Proxy Overview')}
      data-testid="proxy-view-overview"
    >
      {rows}
    </section>
  );
}

export const ProxyOverviewView = memo(ProxyOverviewViewImpl);
ProxyOverviewView.displayName = 'ProxyOverviewView';
