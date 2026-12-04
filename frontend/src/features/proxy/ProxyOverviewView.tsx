import {
  ArrowDownIcon,
  ArrowUpIcon,
  CpuIcon,
  ExternalLinkIcon,
  FolderIcon,
  GitBranchIcon,
  NetworkIcon,
  PlusIcon,
  ShieldCheckIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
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
import { hasCjk } from '@/lib/i18n';
import {
  formatBytesAscii,
  formatSpeedAscii,
  safeMonoAscii,
  tFallback,
  type ExternalProxyProfile,
  type ProxyMode,
  type ProxyRuntimeStatus,
  type ProxySourceKind,
  type ProxySubscriptionProfileOption,
} from '@/lib/proxy-types';

export interface ProxyOverviewViewProps {
  locale: string;
  status: ProxyRuntimeStatus;
  upHistory: number[];
  downHistory: number[];
  subscriptionProfiles: ProxySubscriptionProfileOption[];
  externalProfiles: ExternalProxyProfile[];
  busyAction?: string | null;
  onSelectMode: (mode: ProxyMode) => void | Promise<void>;
  onSelectProfile: (sourceKind: ProxySourceKind, profileId: string) => void | Promise<void>;
  onToggleSystemProxy: (enabled: boolean) => void | Promise<void>;
  onOpenImportExternal: () => void;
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

const CARD_CLS =
  'flex min-w-0 flex-col gap-3 rounded-[14px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-4 shadow-[0_1px_2px_rgba(15,23,42,0.03)]';

export function ProxyOverviewView({
  locale,
  status,
  upHistory,
  downHistory,
  subscriptionProfiles,
  externalProfiles,
  busyAction,
  onSelectMode,
  onSelectProfile,
  onToggleSystemProxy,
  onOpenImportExternal,
  onDeleteExternalProfile,
  onEditRoutingPolicy,
}: ProxyOverviewViewProps): React.ReactElement {
  const t = (key: string, zh: string, en: string, vars?: Record<string, string | number>) =>
    tFallback(locale, key, zh, en, vars);

  const upSpark = buildSparklinePaths(upHistory);
  const downSpark = buildSparklinePaths(downHistory);

  const selectedValue = encodeProfileValue(status.activeSourceKind, status.activeProfileId);
  const activeExternal =
    status.activeSourceKind === 'external_file'
      ? externalProfiles.find((p) => p.id === status.activeProfileId)
      : undefined;

  const modes: { id: ProxyMode; label: string }[] = [
    { id: 'rule', label: 'Rule' },
    { id: 'global', label: 'Global' },
    { id: 'direct', label: 'Direct' },
  ];

  return (
    <section
      className="flex min-w-0 flex-col gap-3.5"
      aria-label={t('proxy.overview.aria', '仪表盘概述', 'Proxy Overview')}
      data-testid="proxy-view-overview"
    >
      {/* Row 1: Upload & Download */}
      <div className="grid grid-cols-1 gap-3.5 @[540px]:grid-cols-2">
        <div className={CARD_CLS} data-testid="proxy-card-upload">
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
          <div className="mt-0.5 flex h-[38px] items-end justify-end">
            <svg width="176" height="36" viewBox="0 0 176 36" aria-hidden="true" className="max-w-full">
              <path d={upSpark.areaPath} fill="var(--rh-bg-muted)" />
              <polyline
                fill="none"
                stroke="var(--rh-text-primary)"
                strokeWidth="1.5"
                strokeLinejoin="round"
                points={upSpark.linePoints}
              />
            </svg>
          </div>
        </div>

        <div className={CARD_CLS} data-testid="proxy-card-download">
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
          <div className="mt-0.5 flex h-[38px] items-end justify-end">
            <svg width="176" height="36" viewBox="0 0 176 36" aria-hidden="true" className="max-w-full">
              <path d={downSpark.areaPath} fill="var(--rh-bg-muted)" />
              <polyline
                fill="none"
                stroke="var(--rh-text-primary)"
                strokeWidth="1.5"
                strokeLinejoin="round"
                points={downSpark.linePoints}
              />
            </svg>
          </div>
        </div>
      </div>

      {/* Row 2: Status & Connections */}
      <div className="grid grid-cols-1 gap-3.5 @[540px]:grid-cols-2">
        <div className={CARD_CLS} data-testid="proxy-card-status">
          <div className="flex items-center justify-between gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
            <span className="inline-flex items-center gap-2">
              <CpuIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
              <span>{t('proxy.overview.status', '状态', 'Status')}</span>
            </span>
            <Badge variant={status.running ? 'success' : 'neutral'}>
              {status.running
                ? t('proxy.state.running', '运行中', 'Running')
                : t('proxy.state.stopped', '已停止', 'Stopped')}
            </Badge>
          </div>
          <div className="flex flex-col gap-1.5 text-[13px]">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--rh-text-muted)]">
                {t('proxy.overview.memory', '内存', 'Memory')}
              </span>
              <span className="mono font-medium text-[var(--rh-text-primary)]">
                {formatBytesAscii(status.memoryBytes)}
              </span>
            </div>
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--rh-text-muted)]">
                {t('proxy.overview.pidGuard', '进程守护', 'Process / Guard')}
              </span>
              <span className="mono font-medium text-[var(--rh-text-primary)]">
                {status.running && status.pid > 0 ? `PID ${status.pid} | JobObject` : 'Idle'}
              </span>
            </div>
          </div>
        </div>

        <div className={CARD_CLS} data-testid="proxy-card-connections">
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
              <span className="mono font-medium text-[var(--rh-text-primary)]">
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
      </div>

      {/* Row 3: Mode Switcher */}
      <div className={CARD_CLS} data-testid="proxy-card-mode">
        <div className="flex items-center justify-between gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
          <span className="inline-flex items-center gap-2">
            <GitBranchIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
            <span>{t('proxy.overview.mode', '模式', 'Mode')}</span>
          </span>
          <span className="text-[11.5px] font-normal text-[var(--rh-text-muted)]">
            {status.mode === 'rule'
              ? t('proxy.mode.ruleDesc', '按分流规则智能路由', 'Smart split routing by rules')
              : status.mode === 'global'
                ? t('proxy.mode.globalDesc', '全局代理（仍保留防自环直连）', 'Global proxy (Anti-Loop Direct preserved)')
                : t('proxy.mode.directDesc', '全部流量直连', 'Direct connection for all traffic')}
          </span>
        </div>
        <div
          className="grid grid-cols-3 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-[3px]"
          role="radiogroup"
          aria-label={t('proxy.overview.modeAria', '代理模式', 'Proxy mode')}
          data-testid="proxy-mode-track"
        >
          {modes.map((m) => {
            const active = status.mode === m.id;
            return (
              <button
                key={m.id}
                type="button"
                role="radio"
                aria-checked={active}
                disabled={busyAction === 'mode'}
                data-testid={`proxy-mode-${m.id}`}
                onClick={() => void onSelectMode(m.id)}
                className={
                  active
                    ? 'mono h-[31px] cursor-pointer rounded-full bg-[var(--rh-bg-surface)] text-[12.5px] font-semibold text-[var(--rh-text-primary)] shadow-[0_1px_3px_rgba(0,0,0,0.08)] transition-all'
                    : 'mono h-[31px] cursor-pointer rounded-full bg-transparent text-[12.5px] font-medium text-[var(--rh-text-secondary)] transition-all hover:text-[var(--rh-text-primary)]'
                }
              >
                {m.label}
              </button>
            );
          })}
        </div>
      </div>

      {/* Row 4: Dual-Source Profile & System Proxy */}
      <div className={CARD_CLS} data-testid="proxy-card-profile">
        <div className="flex flex-wrap items-center justify-between gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
          <span className="inline-flex items-center gap-2">
            <FolderIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
            <span>{t('proxy.overview.profile', '配置', 'Profile')}</span>
            <Badge variant={status.activeSourceKind === 'external_file' ? 'warning' : 'primary'}>
              {status.activeSourceKind === 'external_file'
                ? t('proxy.profile.sourceExternal', '外部配置', 'External File')
                : t('proxy.profile.sourceSubscription', '订阅方案', 'Subscription')}
            </Badge>
          </span>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              size="xs"
              variant="default"
              data-testid="proxy-import-external-btn"
              onClick={onOpenImportExternal}
            >
              <PlusIcon className="h-3 w-3" />
              <span>{t('proxy.profile.importExternal', '导入外部配置', 'Import External')}</span>
            </Button>
            {onEditRoutingPolicy && (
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

        <div className="flex items-center gap-2">
          <div className="min-w-0 flex-1">
            <Select
              value={selectedValue}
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
                className="h-9 rounded-[10px] bg-[var(--rh-bg-subtle)] text-[13px]"
              >
                <SelectValue>
                  {status.activeProfileName || status.activeProfileId || t('proxy.profile.none', '未选择配置', 'No profile selected')}
                </SelectValue>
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
                    {t('proxy.profile.groupExternal', '外部 sing-box JSON/JSONC 配置', 'External JSON / JSONC Profiles')}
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
          {activeExternal && onDeleteExternalProfile && (
            <Button
              size="icon"
              variant="ghost"
              aria-label={t('proxy.profile.deleteExternal', '移除外部配置', 'Remove external profile')}
              data-testid="proxy-delete-external-btn"
              onClick={() => void onDeleteExternalProfile(activeExternal.id)}
            >
              <Trash2Icon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
            </Button>
          )}
        </div>

        {activeExternal && (
          <div className="text-[11.5px] text-[var(--rh-text-muted)]">
            <span>{t('proxy.profile.externalPath', '配置文件路径', 'Config path')}: </span>
            <span className={hasCjk(activeExternal.path) ? 'break-all' : 'mono break-all'}>
              {hasCjk(activeExternal.path) ? activeExternal.path : safeMonoAscii(activeExternal.path)}
            </span>
          </div>
        )}

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] pt-2.5 text-[12.5px]">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-[var(--rh-text-muted)]">
            <ShieldCheckIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" />
            <span>{t('proxy.overview.sysProxyRow', '系统代理', 'System Proxy')}</span>
            <span className="mono text-[var(--rh-text-secondary)]">
              ({safeMonoAscii(status.mixedListen || `127.0.0.1:${status.mixedPort || 7897}`)})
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
          <Switch
            checked={status.systemProxyEnabled}
            disabled={busyAction === 'sysproxy'}
            aria-label={t('proxy.overview.sysProxySwitch', '系统代理开关', 'Toggle system proxy')}
            data-testid="proxy-overview-sysproxy-switch"
            onCheckedChange={(checked) => void onToggleSystemProxy(checked)}
          />
        </div>
      </div>
    </section>
  );
}
