import {
  BotIcon,
  CommandIcon,
  MoonIcon,
  SearchIcon,
  ServerIcon,
  SettingsIcon,
  SunIcon,
  WorkflowIcon,
} from 'lucide-react';
import type * as React from 'react';
import { Tooltip, TooltipPopup, TooltipTrigger } from '@/components/ui';
import { translate } from '@/lib/i18n';

export type ActiveRoute = 'hosts' | 'workflows' | 'settings';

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
  effectiveMode: 'light' | 'dark';
  locale: string;
  hasUpdateNotice?: boolean;
  hasAgentUnread?: boolean;
  activeSessions?: ActiveSessionItem[];
  onSelectRoute: (route: ActiveRoute) => void;
  onSelectSession?: (session: ActiveSessionItem) => void;
  onOpenPalette: () => void;
  onToggleAgentDrawer: () => void;
  onToggleTheme: () => void;
}

interface RailIconButtonProps {
  expanded: boolean;
  label: string;
  active?: boolean;
  agentActive?: boolean;
  badgeDot?: boolean;
  onClick: () => void;
  icon: React.ReactNode;
  testId?: string;
}

function RailItem({
  expanded,
  label,
  active,
  agentActive,
  badgeDot,
  onClick,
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

  const btn = (
    <button
      type="button"
      className={cls}
      aria-label={label}
      data-testid={testId}
      onClick={onClick}
    >
      {icon}
      {expanded && <span className="truncate">{label}</span>}
      {badgeDot && <span className="rh-rail-badge-dot" aria-hidden="true" />}
    </button>
  );

  if (expanded) return btn;

  return (
    <Tooltip>
      <TooltipTrigger render={btn} />
      <TooltipPopup side="right">{label}</TooltipPopup>
    </Tooltip>
  );
}

export function NavRail({
  expanded,
  activeRoute,
  agentDrawerOpen,
  effectiveMode,
  locale,
  hasUpdateNotice = false,
  hasAgentUnread = false,
  activeSessions = [],
  onSelectRoute,
  onSelectSession,
  onOpenPalette,
  onToggleAgentDrawer,
  onToggleTheme,
}: NavRailProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  return (
    <aside
      aria-label="Primary navigation"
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
            <span className="inline-flex items-center gap-1.5">
              <SearchIcon className="h-3 w-3" />
              <span>{t('core.shell.rail.search')}</span>
            </span>
            <span className="mono text-[10.5px]">Ctrl+K</span>
          </button>
        )}

        <RailItem
          expanded={expanded}
          label={t('core.shell.nav.hosts')}
          active={activeRoute === 'hosts'}
          onClick={() => onSelectRoute('hosts')}
          icon={<ServerIcon className="h-4 w-4 shrink-0" />}
          testId="rail-hosts"
        />
        <RailItem
          expanded={expanded}
          label={t('core.shell.nav.workflows')}
          active={activeRoute === 'workflows'}
          onClick={() => onSelectRoute('workflows')}
          icon={<WorkflowIcon className="h-4 w-4 shrink-0" />}
          testId="rail-workflows"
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
                  aria-label={`Session ${sess.hostName} ${sess.kind}`}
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
                    className={`mono text-[10.5px] ${
                      sess.kind === 'CRON'
                        ? 'text-[var(--rh-brand-text)]'
                        : 'text-[var(--rh-success)]'
                    }`}
                  >
                    {sess.kind}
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
          label={`${t('core.shell.nav.palette')} (Ctrl+K)`}
          onClick={onOpenPalette}
          icon={<CommandIcon className="h-4 w-4 shrink-0" />}
          testId="rail-palette"
        />
        <RailItem
          expanded={expanded}
          label={`${t('core.shell.nav.agent')} (Ctrl+J)`}
          agentActive={agentDrawerOpen}
          badgeDot={hasAgentUnread}
          onClick={onToggleAgentDrawer}
          icon={<BotIcon className="h-4 w-4 shrink-0" />}
          testId="rail-agent"
        />
        <RailItem
          expanded={expanded}
          label={t('core.shell.nav.theme')}
          onClick={onToggleTheme}
          icon={
            effectiveMode === 'dark' ? (
              <SunIcon className="h-4 w-4 shrink-0" />
            ) : (
              <MoonIcon className="h-4 w-4 shrink-0" />
            )
          }
          testId="rail-theme"
        />
        <RailItem
          expanded={expanded}
          label={t('core.shell.nav.settings')}
          active={activeRoute === 'settings'}
          badgeDot={hasUpdateNotice}
          onClick={() => onSelectRoute('settings')}
          icon={<SettingsIcon className="h-4 w-4 shrink-0" />}
          testId="rail-settings"
        />
      </div>
    </aside>
  );
}
