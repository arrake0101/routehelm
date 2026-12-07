import {
  ActivityIcon,
  BotIcon,
  CommandIcon,
  GaugeIcon,
  RouteIcon,
  SearchIcon,
  ServerIcon,
  SettingsIcon,
  Share2Icon,
  ShieldCheckIcon,
  SparklesIcon,
  WaypointsIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo } from 'react';
import { Tooltip, TooltipPopup, TooltipTrigger } from '@/components/ui';
import { resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';

export type ActiveRoute =
  | 'hosts'
  | 'agent'
  | 'monitor'
  | 'workflows'
  | 'subscriptions'
  | 'speedtest'
  | 'routetrace'
  | 'proxy'
  | 'settings';

export interface ActiveSessionItem {
  sessionId: string;
  hostId: string;
  hostName: string;
  kind: 'SSH' | 'SFTP' | 'CRON' | string;
}

export interface NavRailProps {
  expanded: boolean;
  activeRoute: ActiveRoute;
  agentDrawerOpen: boolean;
  locale: string;
  hasMonitorOfflineAlert?: boolean;
  hasProxyActive?: boolean;
  hasUpdateNotice?: boolean;
  hasAgentUnread?: boolean;
  activeSessions?: ActiveSessionItem[];
  onSelectRoute: (route: ActiveRoute) => void;
  onSelectSession?: (session: ActiveSessionItem) => void;
  onOpenPalette: () => void;
  onToggleAgentDrawer: () => void;
  onPrefetchRoute?: (route: ActiveRoute) => void;
  onPrefetchAgent?: () => void;
}

interface RailIconButtonProps {
  expanded: boolean;
  label: string;
  shortcut?: string;
  active?: boolean;
  agentActive?: boolean;
  ariaCurrent?: React.AriaAttributes['aria-current'];
  ariaExpanded?: boolean;
  badgeDot?: boolean;
  onClick: () => void;
  onIntent?: () => void;
  icon: React.ReactNode;
  testId?: string;
}

function RailItem({
  expanded,
  label,
  shortcut,
  active,
  agentActive,
  ariaCurrent,
  ariaExpanded,
  badgeDot,
  onClick,
  onIntent,
  icon,
  testId,
}: RailIconButtonProps): React.ReactElement {
  const cls = [
    'rh-rail-item',
    active ? 'is-active' : '',
    agentActive ? 'is-agent-active' : '',
  ]
    .filter(Boolean)
    .join(' ');

  const fullLabel = shortcut ? `${label} (${shortcut})` : label;

  const btn = (
    <button
      type="button"
      className={cls}
      aria-label={fullLabel}
      aria-current={ariaCurrent}
      aria-expanded={ariaExpanded}
      title={expanded ? fullLabel : undefined}
      data-testid={testId}
      onClick={onClick}
      onMouseEnter={onIntent}
      onFocus={onIntent}
    >
      {icon}
      {expanded && (
        <span className="flex min-w-0 flex-1 items-center justify-between gap-1">
          <span className="min-w-0 truncate">{label}</span>
          {shortcut && (
            <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
              {stripCjkInMono(shortcut)}
            </span>
          )}
        </span>
      )}
      {badgeDot && <span className="rh-rail-badge-dot" aria-hidden="true" />}
    </button>
  );

  if (expanded) return btn;

  return (
    <Tooltip>
      <TooltipTrigger render={btn} />
      <TooltipPopup side="right">{fullLabel}</TooltipPopup>
    </Tooltip>
  );
}

function NavRailImpl({
  expanded,
  activeRoute,
  agentDrawerOpen,
  locale,
  hasMonitorOfflineAlert = false,
  hasProxyActive = false,
  hasUpdateNotice = false,
  hasAgentUnread = false,
  activeSessions = [],
  onSelectRoute,
  onSelectSession,
  onOpenPalette,
  onToggleAgentDrawer,
  onPrefetchRoute,
  onPrefetchAgent,
}: NavRailProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const tFallback = (k: string, fallbackZh: string, fallbackEn: string): string => {
    const out = translate(locale, k);
    if (out !== k) return out;
    return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh') ? fallbackZh : fallbackEn;
  };

  return (
    <aside
      aria-label={t('core.shell.rail.primaryNavAria')}
      data-testid="nav-rail"
      className={expanded ? 'rh-rail is-expanded' : 'rh-rail'}
    >
      <div className="rh-rail-group">
        {expanded && (
          <button
            type="button"
            className="rh-rail-search"
            aria-label={t('core.shell.nav.palette')}
            onClick={onOpenPalette}
          >
            <span className="inline-flex min-w-0 items-center gap-1.5">
              <SearchIcon className="h-3 w-3 shrink-0" />
              <span className="truncate">{t('core.shell.rail.search')}</span>
            </span>
            <span className="mono shrink-0 text-[10.5px]">Ctrl+K</span>
          </button>
        )}

        <RailItem
          expanded={expanded}
          label={t('core.shell.nav.hosts')}
          active={activeRoute === 'hosts'}
          ariaCurrent={activeRoute === 'hosts' ? 'page' : undefined}
          onClick={() => onSelectRoute('hosts')}
          icon={<ServerIcon className="h-4 w-4 shrink-0" />}
          testId="rail-hosts"
        />
        <RailItem
          expanded={expanded}
          label={t('core.shell.nav.agentWorkspace')}
          active={activeRoute === 'agent'}
          ariaCurrent={activeRoute === 'agent' ? 'page' : undefined}
          badgeDot={hasAgentUnread && activeRoute !== 'agent'}
          onClick={() => onSelectRoute('agent')}
          onIntent={onPrefetchRoute ? () => onPrefetchRoute('agent') : undefined}
          icon={<SparklesIcon className="h-4 w-4 shrink-0" />}
          testId="rail-agent-workspace"
        />
        <RailItem
          expanded={expanded}
          label={tFallback('core.shell.nav.monitor', '监控大盘', 'Monitor')}
          active={activeRoute === 'monitor'}
          ariaCurrent={activeRoute === 'monitor' ? 'page' : undefined}
          badgeDot={hasMonitorOfflineAlert}
          onClick={() => onSelectRoute('monitor')}
          onIntent={onPrefetchRoute ? () => onPrefetchRoute('monitor') : undefined}
          icon={<ActivityIcon className="h-4 w-4 shrink-0" />}
          testId="nav-monitor"
        />
        <RailItem
          expanded={expanded}
          label={t('core.shell.nav.workflows')}
          active={activeRoute === 'workflows'}
          ariaCurrent={activeRoute === 'workflows' ? 'page' : undefined}
          onClick={() => onSelectRoute('workflows')}
          onIntent={onPrefetchRoute ? () => onPrefetchRoute('workflows') : undefined}
          icon={<WaypointsIcon className="h-4 w-4 shrink-0" />}
          testId="rail-workflows"
        />
        <RailItem
          expanded={expanded}
          label={tFallback('core.shell.nav.subscriptions', '节点与订阅', 'Subscriptions')}
          active={activeRoute === 'subscriptions'}
          ariaCurrent={activeRoute === 'subscriptions' ? 'page' : undefined}
          onClick={() => onSelectRoute('subscriptions')}
          onIntent={onPrefetchRoute ? () => onPrefetchRoute('subscriptions') : undefined}
          icon={<Share2Icon className="h-4 w-4 shrink-0" />}
          testId="nav-subscriptions"
        />
        <RailItem
          expanded={expanded}
          label={tFallback('core.shell.nav.speedtest', '节点测速', 'Speedtest')}
          active={activeRoute === 'speedtest'}
          ariaCurrent={activeRoute === 'speedtest' ? 'page' : undefined}
          onClick={() => onSelectRoute('speedtest')}
          onIntent={onPrefetchRoute ? () => onPrefetchRoute('speedtest') : undefined}
          icon={<GaugeIcon className="h-4 w-4 shrink-0" />}
          testId="nav-speedtest"
        />
        <RailItem
          expanded={expanded}
          label={tFallback('core.shell.nav.routetrace', '线路轨迹', 'Route Trace')}
          active={activeRoute === 'routetrace'}
          ariaCurrent={activeRoute === 'routetrace' ? 'page' : undefined}
          onClick={() => onSelectRoute('routetrace')}
          onIntent={onPrefetchRoute ? () => onPrefetchRoute('routetrace') : undefined}
          icon={<RouteIcon className="h-4 w-4 shrink-0" />}
          testId="nav-routetrace"
        />
        <RailItem
          expanded={expanded}
          label={tFallback('core.shell.nav.proxy', '本机代理', 'Local Proxy')}
          active={activeRoute === 'proxy'}
          ariaCurrent={activeRoute === 'proxy' ? 'page' : undefined}
          badgeDot={hasProxyActive}
          onClick={() => onSelectRoute('proxy')}
          onIntent={onPrefetchRoute ? () => onPrefetchRoute('proxy') : undefined}
          icon={<ShieldCheckIcon className="h-4 w-4 shrink-0" />}
          testId="nav-proxy"
        />

        {expanded && activeSessions.length > 0 && (
          <>
            <div className="rh-rail-section-label">{t('core.shell.rail.activeSessions')}</div>
            <div className="rh-rail-sessions flex max-h-[160px] flex-col gap-0.5 overflow-y-auto">
              {activeSessions.map((sess) => (
                <button
                  key={sess.sessionId}
                  type="button"
                  className="rh-rail-session"
                  aria-label={t('core.shell.rail.sessionAria', {
                    host: sess.hostName,
                    kind: sess.kind,
                  })}
                  data-testid={
                    sess.kind === 'SSH' || sess.kind === 'SFTP'
                      ? `rail-session-${sess.hostId}`
                      : `rail-session-${sess.sessionId}`
                  }
                  onClick={() => {
                    if (onSelectSession) onSelectSession(sess);
                    else
                      onSelectRoute(
                        sess.kind === 'CRON' || sess.kind === 'WORKFLOW' ? 'workflows' : 'hosts',
                      );
                  }}
                >
                  <span className="truncate">{sess.hostName}</span>
                  <span
                    className={`mono shrink-0 text-[10.5px] ${
                      sess.kind === 'CRON'
                        ? 'text-[var(--rh-brand-text)]'
                        : 'text-[var(--rh-success)]'
                    }`}
                  >
                    {stripCjkInMono(sess.kind)}
                  </span>
                </button>
              ))}
            </div>
          </>
        )}
      </div>

      <div className="rh-rail-group">
        <RailItem
          expanded={expanded}
          label={t('core.shell.nav.palette')}
          shortcut="Ctrl+K"
          onClick={onOpenPalette}
          icon={<CommandIcon className="h-4 w-4 shrink-0" />}
          testId="rail-palette"
        />
        <RailItem
          expanded={expanded}
          label={t('core.shell.nav.agent')}
          shortcut="Ctrl+J"
          agentActive={activeRoute !== 'agent' && agentDrawerOpen}
          ariaExpanded={activeRoute === 'agent' ? undefined : agentDrawerOpen}
          badgeDot={activeRoute !== 'agent' && hasAgentUnread}
          onClick={onToggleAgentDrawer}
          onIntent={onPrefetchAgent}
          icon={<BotIcon className="h-4 w-4 shrink-0" />}
          testId="rail-agent"
        />
        <RailItem
          expanded={expanded}
          label={t('core.shell.nav.settings')}
          active={activeRoute === 'settings'}
          ariaCurrent={activeRoute === 'settings' ? 'page' : undefined}
          badgeDot={hasUpdateNotice}
          onClick={() => onSelectRoute('settings')}
          onIntent={onPrefetchRoute ? () => onPrefetchRoute('settings') : undefined}
          icon={<SettingsIcon className="h-4 w-4 shrink-0" />}
          testId="rail-settings"
        />
      </div>
    </aside>
  );
}

export const NavRail = memo(NavRailImpl);
NavRail.displayName = 'NavRail';
