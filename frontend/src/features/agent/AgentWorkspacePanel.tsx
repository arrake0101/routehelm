import { ServerIcon, XIcon } from 'lucide-react';
import type * as React from 'react';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { AgentContextRef, AgentContextSeed } from '@/lib/agent-types';
import { HostsApi, LogsApi, type CredentialMeta, type HostRecord } from '@/lib/bridge';
import { translate, translateWithFallback } from '@/lib/i18n';
import { sanitizeCommercialFlowText, toStrictAsciiMono } from '@/lib/runbook-utils';
import type { HITLApprovalCard, Settings } from '@/lib/settings-schema';
import { AgentDrawer, type AgentUiNavDirective } from './AgentDrawer';

export interface AgentWorkspacePanelProps {
  settings: Settings;
  locale: string;
  credentials?: CredentialMeta[];
  hostsRefreshTick?: number;
  contextSeed?: AgentContextSeed | null;
  sharedSessionId?: string;
  sharedSessionSyncNonce?: number;
  initialDraft?: string;
  sharedContextRefs?: AgentContextRef[];
  composerFocusTick?: number;
  onOpenAgentSettings: () => void;
  onJumpToHost?: (hostId: string) => boolean | void;
  onOpenSubscriptions?: () => void;
  onOpenProxy?: () => void;
  onJumpToFlow?: (slug: string, stepId?: string) => boolean | void | Promise<boolean | void>;
  onOpenFlowRun?: (slug: string, runId: string) => void;
  onUiNav?: (directive: AgentUiNavDirective) => void;
  onUnreadCronChange?: (count: number) => void;
  onSettingsHitlRequired?: (card: HITLApprovalCard) => void;
  onActiveSessionChange?: (sessionId: string) => void;
  onDraftChange?: (draft: string) => void;
  onContextRefsChange?: (refs: AgentContextRef[]) => void;
  onConsumeSeed?: (nonce: number) => void;
  onHostsLoaded?: (hosts: HostRecord[]) => void;
}

const NOOP_CLOSE = () => {};

function extractHostMetricAscii(host: HostRecord): string {
  if (host.probeJson) {
    try {
      const parsed = JSON.parse(host.probeJson) as {
        speedtest?: {
          bestMbps?: number;
          protocols?: Array<{ multiMbps?: number; singleMbps?: number }>;
          results?: Array<{ multiMbps?: number; singleMbps?: number }>;
        };
      };
      const st = parsed?.speedtest;
      if (st) {
        if (typeof st.bestMbps === 'number' && st.bestMbps > 0) {
          return toStrictAsciiMono(`${Math.round(st.bestMbps)} Mbps`);
        }
        const list = Array.isArray(st.protocols)
          ? st.protocols
          : Array.isArray(st.results)
            ? st.results
            : [];
        let peak = 0;
        for (const item of list) {
          const val = Math.max(item?.multiMbps ?? 0, item?.singleMbps ?? 0);
          if (val > peak) peak = val;
        }
        if (peak > 0) {
          return toStrictAsciiMono(`${Math.round(peak)} Mbps`);
        }
      }
    } catch {
    }
  }
  if (typeof host.lastRttMs === 'number' && host.lastRttMs > 0) {
    return toStrictAsciiMono(`${Math.round(host.lastRttMs)} ms`);
  }
  return toStrictAsciiMono(host.host || host.id);
}

function statusDotClass(status: string): string {
  const s = (status || '').toLowerCase();
  if (s === 'online' || s === 'ok' || s === 'ready' || s === 'passed' || s === 'succeeded') {
    return 'bg-[var(--rh-success)]';
  }
  if (s === 'probing' || s === 'running' || s === 'pending' || s === 'warning') {
    return 'bg-[var(--rh-warning)]';
  }
  if (s === 'offline' || s === 'error' || s === 'failed') {
    return 'bg-[var(--rh-danger)]';
  }
  return 'bg-[var(--rh-text-muted)]';
}

function AgentWorkspacePanelImpl({
  settings,
  locale,
  credentials,
  hostsRefreshTick = 0,
  contextSeed = null,
  sharedSessionId = '',
  sharedSessionSyncNonce = 0,
  initialDraft = '',
  sharedContextRefs,
  composerFocusTick = 0,
  onOpenAgentSettings,
  onJumpToHost,
  onOpenSubscriptions,
  onOpenProxy,
  onJumpToFlow,
  onOpenFlowRun,
  onUiNav,
  onUnreadCronChange,
  onSettingsHitlRequired,
  onActiveSessionChange,
  onDraftChange,
  onContextRefsChange,
  onConsumeSeed,
  onHostsLoaded,
}: AgentWorkspacePanelProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  const [hosts, setHosts] = useState<HostRecord[]>([]);
  const [selectedHostId, setSelectedHostId] = useState<string>('');
  const [mobileHostsOpen, setMobileHostsOpen] = useState(false);
  const localSeedNonceRef = useRef(1_000_000);
  const hasLoadedHostsRef = useRef(false);
  const onHostsLoadedRef = useRef(onHostsLoaded);
  onHostsLoadedRef.current = onHostsLoaded;
  const [localSeedOverride, setLocalSeedOverride] = useState<{
    externalNonce: number | null;
    seed: AgentContextSeed;
  } | null>(null);

  const fetchHosts = useCallback(async () => {
    try {
      const list = await HostsApi.list();
      hasLoadedHostsRef.current = true;
      setHosts(list);
      onHostsLoadedRef.current?.(list);
    } catch {
    }
  }, []);

  useEffect(() => {
    void fetchHosts();
  }, [fetchHosts, hostsRefreshTick]);

  useEffect(() => {
    const unsub = LogsApi.subscribe(
      (ev) => {
        if (ev === 'vps:updated') {
          void fetchHosts();
        }
      },
      { events: ['vps:updated'] },
    );
    return unsub;
  }, [fetchHosts]);

  useEffect(() => {
    if (!mobileHostsOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        setMobileHostsOpen(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [mobileHostsOpen]);

  const externalNonce = contextSeed?.nonce ?? null;
  const effectiveSeed =
    localSeedOverride && localSeedOverride.externalNonce === externalNonce
      ? localSeedOverride.seed
      : contextSeed;

  const selectedHost = useMemo(
    () => (selectedHostId ? hosts.find((h) => h.id === selectedHostId) ?? null : null),
    [hosts, selectedHostId],
  );

  useEffect(() => {
    if (!hasLoadedHostsRef.current || !selectedHostId) return;
    if (!hosts.some((h) => h.id === selectedHostId)) {
      setSelectedHostId('');
    }
  }, [hosts, selectedHostId]);

  const handleConsumeSeed = useCallback(
    (nonce: number) => {
      if (localSeedOverride?.seed.nonce === nonce) {
        setLocalSeedOverride(null);
        return;
      }
      if (contextSeed?.nonce === nonce) {
        onConsumeSeed?.(nonce);
      }
    },
    [localSeedOverride, contextSeed, onConsumeSeed],
  );

  const handleSidebarNewChat = () => {
    localSeedNonceRef.current += 1;
    setSelectedHostId('');
    setMobileHostsOpen(false);
    setLocalSeedOverride({
      externalNonce,
      seed: {
        nonce: localSeedNonceRef.current,
        hostIds: [],
        contextRefs: [],
        prompt: '',
        startNewChat: true,
        suppressSeedCard: true,
      },
    });
  };

  const handleSelectSidebarHost = (host: HostRecord) => {
    setSelectedHostId((prev) => (prev === host.id ? '' : host.id));
    setMobileHostsOpen(false);
  };

  const handleClearSidebarHost = useCallback(() => {
    setSelectedHostId('');
  }, []);

  const footerSealedLabel = translateWithFallback(
    locale,
    'core.agent.convSidebar.vaultSealedFooter',
    '凭据本地封存',
    'Local credentials sealed',
  );
  const hostUnitLabel =
    hosts.length === 1
      ? translateWithFallback(locale, 'core.agent.convSidebar.hostUnitSingular', '台', 'host')
      : translateWithFallback(locale, 'core.agent.convSidebar.hostUnitPlural', '台', 'hosts');
  const toggleHostsAria = translateWithFallback(
    locale,
    'core.agent.convSidebar.toggleHostsAria',
    '切换已纳管主机列表',
    'Toggle managed hosts',
  );

  const renderHostRows = (testIdPrefix: string) =>
    hosts.length === 0 ? (
      <div className="px-2 py-2.5 text-[12px] leading-relaxed text-[var(--rh-text-muted)]">
        {t('core.agent.convSidebar.emptyHosts')}
      </div>
    ) : (
      hosts.map((h) => {
        const isSelected = selectedHostId === h.id;
        const metricAscii = extractHostMetricAscii(h);
        const displayName = sanitizeCommercialFlowText(h.name, locale) || h.name;
        return (
          <button
            key={h.id}
            type="button"
            aria-pressed={isSelected}
            data-testid={`${testIdPrefix}${h.id}`}
            aria-label={`${t('core.agent.composer.attachHost')} ${displayName}`}
            onClick={() => handleSelectSidebarHost(h)}
            className={`flex w-full cursor-pointer items-center justify-between gap-2 rounded-lg px-2 py-2 text-left text-[13px] transition-colors ${
              isSelected
                ? 'bg-[var(--rh-bg-muted)] font-medium text-[var(--rh-text-primary)]'
                : 'font-normal text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-muted)]/70'
            }`}
          >
            <div className="flex min-w-0 items-center gap-2">
              <span
                className={`h-1.5 w-1.5 shrink-0 rounded-full ${statusDotClass(h.status)}`}
                aria-hidden="true"
              />
              <span className="truncate">{displayName}</span>
            </div>
            <span className="mono tnum shrink-0 text-[12px] font-normal text-[var(--rh-text-muted)]">
              {metricAscii}
            </span>
          </button>
        );
      })
    );

  const mobileHeaderLeft = (
    <button
      type="button"
      aria-label={toggleHostsAria}
      aria-expanded={mobileHostsOpen}
      data-testid="agent-workspace-mobile-hosts-btn"
      onClick={() => setMobileHostsOpen((v) => !v)}
      className="inline-flex h-7 w-7 shrink-0 cursor-pointer items-center justify-center rounded-md border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-secondary)] transition-colors hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)] md:hidden"
    >
      <ServerIcon className="h-3.5 w-3.5" aria-hidden="true" />
    </button>
  );

  return (
    <div
      className="rh-conv-workspace relative flex min-h-0 min-w-0 flex-1 overflow-hidden bg-[var(--rh-bg-canvas)]"
      data-testid="agent-workspace-panel"
    >
      <aside
        aria-label={t('core.agent.convSidebar.title')}
        data-testid="agent-workspace-sidebar"
        className="rh-conv-sidebar hidden w-[232px] shrink-0 flex-col justify-between border-r border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-3 md:flex"
      >
        <div className="flex min-h-0 flex-1 flex-col">
          <div className="flex shrink-0 items-center justify-between gap-2 px-2 pt-1 pb-3">
            <span className="truncate text-[14px] font-medium tracking-[-0.01em] text-[var(--rh-text-primary)]">
              {t('core.shell.nav.agentWorkspace')}
            </span>
            <button
              type="button"
              data-testid="agent-workspace-new-chat-btn"
              onClick={handleSidebarNewChat}
              className="h-7 shrink-0 cursor-pointer rounded-md border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2.5 text-[12px] font-normal text-[var(--rh-text-primary)] transition-colors hover:bg-[var(--rh-bg-muted)]"
            >
              {t('core.agent.drawer.newChat')}
            </button>
          </div>

          <div className="shrink-0 px-2 pt-3 pb-1.5 text-[12px] text-[var(--rh-text-muted)]">
            {t('core.agent.convSidebar.title')}
          </div>

          <div
            data-testid="agent-workspace-host-list"
            className="min-h-0 flex-1 space-y-0.5 overflow-y-auto"
          >
            {renderHostRows('agent-workspace-host-')}
          </div>
        </div>

        <div
          data-testid="agent-workspace-sidebar-footer"
          className="flex shrink-0 items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] px-2 pt-2.5 text-[12px] text-[var(--rh-text-muted)]"
        >
          <span className="truncate">{footerSealedLabel}</span>
          <span className="inline-flex shrink-0 items-center gap-1">
            <span className="mono tnum" data-testid="agent-workspace-host-count">
              {hosts.length}
            </span>
            <span>{hostUnitLabel}</span>
          </span>
        </div>
      </aside>

      {mobileHostsOpen && (
        <div
          className="fixed inset-0 z-40 flex md:hidden"
          role="dialog"
          aria-modal="true"
          aria-label={t('core.agent.convSidebar.title')}
          data-testid="agent-workspace-mobile-hosts-drawer"
        >
          <div
            className="flex h-full w-[264px] max-w-[82vw] flex-col justify-between border-r border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-3 shadow-[var(--rh-shadow-modal)]"
          >
            <div className="flex min-h-0 flex-1 flex-col">
              <div className="flex shrink-0 items-center justify-between gap-2 px-2 pt-1 pb-3">
                <span className="truncate text-[14px] font-medium text-[var(--rh-text-primary)]">
                  {t('core.agent.convSidebar.title')}
                </span>
                <button
                  type="button"
                  aria-label={t('core.agent.drawer.close')}
                  data-testid="agent-workspace-mobile-hosts-close"
                  onClick={() => setMobileHostsOpen(false)}
                  className="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-md text-[var(--rh-text-secondary)] transition-colors hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]"
                >
                  <XIcon className="h-3.5 w-3.5" aria-hidden="true" />
                </button>
              </div>
              <div className="min-h-0 flex-1 space-y-0.5 overflow-y-auto">
                {renderHostRows('agent-workspace-mobile-host-')}
              </div>
            </div>

            <div className="flex shrink-0 items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] px-2 pt-2.5 text-[12px] text-[var(--rh-text-muted)]">
              <span className="truncate">{footerSealedLabel}</span>
              <span className="inline-flex shrink-0 items-center gap-1">
                <span className="mono tnum">{hosts.length}</span>
                <span>{hostUnitLabel}</span>
              </span>
            </div>
          </div>
          <button
            type="button"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setMobileHostsOpen(false)}
            className="flex-1 cursor-default bg-black/25"
          />
        </div>
      )}

      <div className="rh-conv-stage flex min-h-0 min-w-0 flex-1 flex-col">
        <AgentDrawer
          open={true}
          mode="workspace"
          settings={settings}
          locale={locale}
          credentials={credentials}
          focusedHostId={selectedHostId}
          sidebarHost={selectedHost}
          hideDesktopNewChat={true}
          mobileHeaderLeft={mobileHeaderLeft}
          contextSeed={effectiveSeed}
          sharedSessionId={sharedSessionId}
          sharedSessionSyncNonce={sharedSessionSyncNonce}
          initialDraft={initialDraft}
          sharedContextRefs={sharedContextRefs}
          externalFocusTick={composerFocusTick}
          hostsRefreshTick={hostsRefreshTick}
          onClose={NOOP_CLOSE}
          onNewChat={handleClearSidebarHost}
          onClearSidebarHost={handleClearSidebarHost}
          onOpenAgentSettings={onOpenAgentSettings}
          onJumpToHost={onJumpToHost}
          onOpenSubscriptions={onOpenSubscriptions}
          onOpenProxy={onOpenProxy}
          onJumpToFlow={onJumpToFlow}
          onOpenFlowRun={onOpenFlowRun}
          onUiNav={onUiNav}
          onUnreadCronChange={onUnreadCronChange}
          onSettingsHitlRequired={onSettingsHitlRequired}
          onActiveSessionChange={onActiveSessionChange}
          onDraftChange={onDraftChange}
          onContextRefsChange={onContextRefsChange}
          onConsumeSeed={handleConsumeSeed}
          onHostsLoaded={onHostsLoaded}
        />
      </div>
    </div>
  );
}

export const AgentWorkspacePanel = memo(AgentWorkspacePanelImpl);
AgentWorkspacePanel.displayName = 'AgentWorkspacePanel';
