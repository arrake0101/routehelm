import {
  BotIcon,
  CheckIcon,
  ChevronDownIcon,
  FolderOpenIcon,
  GlobeIcon,
  Maximize2Icon,
  MinusIcon,
  MoonIcon,
  PanelLeftIcon,
  SunIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo } from 'react';
import {
  Button,
  Menu,
  MenuItem,
  MenuPopup,
  MenuSeparator,
  MenuTrigger,
} from '@/components/ui';
import { detectRuntimeMode } from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate, type LocaleInfo } from '@/lib/i18n';
import type { ProxyRuntimeStatus } from '@/lib/proxy-types';
import { TitlebarProxyChip } from '@/features/proxy/TitlebarProxyChip';

const FALLBACK_LOCALES: LocaleInfo[] = [
  { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
  { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
];

export interface TitlebarFlowDirBadge {
  label: string;
  title?: string;
  onClick: () => void;
}

export interface TitlebarProps {
  breadcrumb: string;
  flowDirBadge?: TitlebarFlowDirBadge | null;
  proxyStatus?: ProxyRuntimeStatus | null;
  setupInboxSlot?: React.ReactNode;
  effectiveMode: 'light' | 'dark';
  locale: string;
  locales?: LocaleInfo[];
  railExpanded: boolean;
  onToggleRail: () => void;
  onToggleTheme: () => void;
  onSelectLocale: (code: string) => void;
  onOpenProxy?: () => void;
  onRequestClose?: () => void;
  agentOpen?: boolean;
  isAgentWorkspace?: boolean;
  agentRunning?: boolean;
  agentUnreadCount?: number;
  onToggleAgentDrawer?: () => void;
  onPrefetchAgent?: () => void;
}

function TitlebarImpl({
  breadcrumb,
  flowDirBadge = null,
  proxyStatus = null,
  setupInboxSlot = null,
  effectiveMode,
  locale,
  locales = FALLBACK_LOCALES,
  railExpanded,
  onToggleRail,
  onToggleTheme,
  onSelectLocale,
  onOpenProxy,
  onRequestClose,
  agentOpen = false,
  isAgentWorkspace = false,
  agentRunning = false,
  agentUnreadCount = 0,
  onToggleAgentDrawer,
  onPrefetchAgent,
}: TitlebarProps): React.ReactElement {
  const validLocales = locales.filter((item) => item.valid);
  const selectableLocales = validLocales.length > 0 ? validLocales : FALLBACK_LOCALES;
  const hasInstalledJapanese = selectableLocales.some(
    (item) => item.code.toLowerCase() === 'ja-jp',
  );
  const t = (k: string) => translate(locale, k);
  const soonLabel = t('core.i18n.soon');
  const agentActive = Boolean(agentOpen && !isAgentWorkspace);
  const showAgentRunningDot = !isAgentWorkspace && agentRunning;
  const showAgentUnreadDot =
    !isAgentWorkspace && !agentRunning && agentUnreadCount > 0 && !agentOpen;
  const agentTooltip = isAgentWorkspace
    ? t('core.shell.titlebar.agentWorkspaceActiveTooltip')
    : agentActive
      ? t('core.shell.titlebar.agentCloseAria')
      : t('core.shell.titlebar.agentOpenAria');
  const agentToneCls = isAgentWorkspace
    ? 'cursor-default border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)] opacity-85'
    : agentActive
      ? 'cursor-pointer border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
      : 'cursor-pointer border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-muted)]';

  const handleWinAction = async (action: 'min' | 'max' | 'close') => {
    if (action === 'close' && onRequestClose) {
      onRequestClose();
      return;
    }
    if (detectRuntimeMode() !== 'wails') return;
    try {
      const rt = await import('@wailsio/runtime');
      if (action === 'min') await rt.Window.Minimise();
      if (action === 'max') await rt.Window.ToggleMaximise();
      if (action === 'close') await rt.Window.Close();
    } catch {
      // ignore outside Wails
    }
  };

  return (
    <header className="rh-titlebar" data-testid="titlebar">
      <div className="rh-titlebar-left">
        <Button
          variant="ghost"
          size="icon"
          className="rh-titlebar-toggle"
          aria-label={
            railExpanded
              ? t('core.shell.titlebar.collapseRail')
              : t('core.shell.titlebar.expandRail')
          }
          aria-expanded={railExpanded}
          data-testid="titlebar-rail-toggle"
          onClick={onToggleRail}
        >
          <PanelLeftIcon className="h-3.5 w-3.5" />
        </Button>
        <span className="rh-titlebar-crumb">{breadcrumb}</span>
        {flowDirBadge && (
          <button
            type="button"
            onClick={flowDirBadge.onClick}
            title={flowDirBadge.title || flowDirBadge.label}
            aria-label={flowDirBadge.title || flowDirBadge.label}
            data-testid="titlebar-flow-dir-pill"
            className="ml-1.5 inline-flex h-[20px] max-w-[340px] cursor-pointer items-center gap-1 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/80 px-1.5 text-[11px] text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-primary)]/45 hover:text-[var(--rh-text-primary)]"
          >
            <FolderOpenIcon className="h-3 w-3 shrink-0 text-[var(--rh-primary)]" />
            <span className={hasCjk(flowDirBadge.label) ? 'truncate' : 'mono truncate'}>
              {hasCjk(flowDirBadge.label) ? flowDirBadge.label : stripCjkInMono(flowDirBadge.label)}
            </span>
          </button>
        )}
      </div>

      {/* Wails drag region strictly restricted to empty center spacer */}
      <div className="rh-titlebar-drag" data-wails-drag="" />

      <div className="rh-titlebar-actions">
        {setupInboxSlot}
        {proxyStatus && (
          <TitlebarProxyChip status={proxyStatus} locale={locale} onClick={onOpenProxy} />
        )}
        <button
          type="button"
          disabled={isAgentWorkspace}
          aria-pressed={agentActive}
          aria-label={agentTooltip}
          title={agentTooltip}
          data-testid="titlebar-agent-toggle"
          data-agent-state={isAgentWorkspace ? 'workspace' : agentActive ? 'open' : 'closed'}
          onClick={isAgentWorkspace ? undefined : onToggleAgentDrawer}
          onMouseEnter={isAgentWorkspace ? undefined : onPrefetchAgent}
          onFocus={isAgentWorkspace ? undefined : onPrefetchAgent}
          className={`relative inline-flex h-[22px] w-[22px] shrink-0 items-center justify-center rounded-full border transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] ${agentToneCls}`}
        >
          <BotIcon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          {showAgentRunningDot ? (
            <span
              aria-hidden="true"
              data-testid="titlebar-agent-running-dot"
              className="pointer-events-none absolute -top-[1px] -right-[1px] inline-flex h-[6px] w-[6px] rounded-full bg-[var(--rh-brand-text)] ring-[1.5px] ring-[var(--rh-bg-subtle)]"
            >
              <span className="absolute -inset-[2px] animate-ping rounded-full bg-[var(--rh-brand-text)] opacity-45 motion-reduce:animate-none" />
            </span>
          ) : showAgentUnreadDot ? (
            <span
              aria-hidden="true"
              data-testid="titlebar-agent-unread-dot"
              className="pointer-events-none absolute -top-[1px] -right-[1px] inline-flex h-[6px] w-[6px] rounded-full bg-[var(--rh-warning)] ring-[1.5px] ring-[var(--rh-bg-subtle)]"
            />
          ) : null}
        </button>
        <Menu>
          <MenuTrigger
            render={
              <Button
                variant="ghost"
                size="xs"
                aria-label={t('core.shell.titlebar.switchLocaleAria')}
                data-testid="titlebar-locale-trigger"
                className="h-[22px] gap-1 px-1.5 text-[11px]"
              >
                <GlobeIcon className="h-3 w-3 shrink-0" />
                <span className="rh-btn-text-hide mono">{stripCjkInMono(locale)}</span>
                <ChevronDownIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
              </Button>
            }
          />
          <MenuPopup
            align="end"
            sideOffset={6}
            aria-label={t('core.i18n.uiLocale')}
            data-testid="titlebar-locale-menu"
            className="min-w-[208px] max-w-[calc(100vw-16px)]"
          >
            <div className="px-2.5 py-1 text-[10.5px] font-medium text-[var(--rh-text-muted)] select-none">
              {t('core.i18n.uiLocale')}
            </div>
            {selectableLocales.map((item) => {
              const isActive = item.code.toLowerCase() === locale.toLowerCase();
              const label = item.name?.trim() || item.code;
              return (
                <MenuItem
                  key={item.code}
                  data-testid={`titlebar-locale-option-${item.code}`}
                  data-active={isActive ? 'true' : undefined}
                  onClick={() => onSelectLocale(item.code)}
                  className={
                    isActive
                      ? 'justify-between bg-[var(--rh-primary-soft)] font-medium text-[var(--rh-brand-text)]'
                      : 'justify-between text-[var(--rh-text-primary)]'
                  }
                >
                  <span className="flex min-w-0 items-center gap-2">
                    <CheckIcon
                      className={
                        isActive
                          ? 'h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]'
                          : 'h-3.5 w-3.5 shrink-0 opacity-0'
                      }
                      aria-hidden="true"
                    />
                    <span className="truncate">{label}</span>
                  </span>
                  <span className="mono shrink-0 text-[11px] font-normal text-[var(--rh-text-muted)]">
                    {stripCjkInMono(item.code)}
                  </span>
                </MenuItem>
              );
            })}
            {!hasInstalledJapanese && (
              <>
                <MenuSeparator />
                <MenuItem
                  disabled
                  data-testid="titlebar-locale-option-ja-JP-preview"
                  className="justify-between text-[var(--rh-text-muted)]"
                >
                  <span className="flex min-w-0 items-center gap-2">
                    <span className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                    <span className="truncate">日本語</span>
                  </span>
                  <span className="flex shrink-0 items-center gap-1.5">
                    <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">ja-JP</span>
                    <span className="rounded-[4px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-1.5 py-0.5 text-[10px] leading-none text-[var(--rh-text-muted)]">
                      {soonLabel}
                    </span>
                  </span>
                </MenuItem>
              </>
            )}
          </MenuPopup>
        </Menu>
        <Button
          variant="ghost"
          size="icon"
          aria-label={
            effectiveMode === 'dark'
              ? t('core.shell.titlebar.switchLightAria')
              : t('core.shell.titlebar.switchDarkAria')
          }
          data-testid="titlebar-theme"
          onClick={onToggleTheme}
          className="h-[22px] w-[24px]"
        >
          {effectiveMode === 'dark' ? (
            <SunIcon className="h-3.5 w-3.5" />
          ) : (
            <MoonIcon className="h-3.5 w-3.5" />
          )}
        </Button>
        <div className="rh-win-controls">
          <button
            type="button"
            className="rh-win-btn"
            aria-label={t('core.shell.titlebar.minimizeAria')}
            onClick={() => void handleWinAction('min')}
          >
            <MinusIcon className="h-3 w-3" />
          </button>
          <button
            type="button"
            className="rh-win-btn"
            aria-label={t('core.shell.titlebar.maximizeAria')}
            onClick={() => void handleWinAction('max')}
          >
            <Maximize2Icon className="h-3 w-3" />
          </button>
          <button
            type="button"
            className="rh-win-btn"
            aria-label={t('core.shell.titlebar.closeAria')}
            onClick={() => void handleWinAction('close')}
          >
            <XIcon className="h-3 w-3" />
          </button>
        </div>
      </div>
    </header>
  );
}

export const Titlebar = memo(TitlebarImpl);
Titlebar.displayName = 'Titlebar';
