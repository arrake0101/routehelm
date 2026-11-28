import { XIcon } from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Button, TooltipProvider } from '@/components/ui';
import {
  AgentApi,
  I18nApi,
  LogsApi,
  SettingsApi,
  ShellApi,
  SshApi,
  VaultApi,
  type ActiveSessionInfo,
  type CredentialMeta,
  type LogEntry,
  type SshStreamChunk,
} from '@/lib/bridge';
import { resolveEffectiveLocale, translate, type LocaleInfo } from '@/lib/i18n';
import { defaultSettings, type HITLApprovalCard, type Settings } from '@/lib/settings-schema';
import { applyThemeState, resolveEffectiveMode } from '@/lib/theme';
import { AgentDrawer } from '@/features/agent/AgentDrawer';
import { HostWorkbench, type HostTabId } from '@/features/host/HostWorkbench';
import {
  handleSshDataFromWsOrEvent,
  updateAllTerminalsTheme,
} from '@/features/host/sshSessionPool';
import { HitlDiffModal } from '@/features/settings/HitlDiffModal';
import { SettingsWorkspace, type SettingsTabId } from '@/features/settings/SettingsWorkspace';
import { CommandPalette } from '@/features/shell/CommandPalette';
import { LiveLogBar } from '@/features/shell/LiveLogBar';
import { NavRail, type ActiveRoute } from '@/features/shell/NavRail';
import { WorkflowHubPlaceholder } from '@/features/shell/ShellPlaceholders';
import { Titlebar } from '@/features/shell/Titlebar';
import type { AgentContextSeed } from '@/lib/agent-types';

export function App({ initialRoute = 'hosts' }: { initialRoute?: ActiveRoute } = {}): React.ReactElement {
  const [savedSettings, setSavedSettings] = useState<Settings>(() => defaultSettings());
  const [settings, setSettings] = useState<Settings>(() => defaultSettings());
  const [dirtyPreview, setDirtyPreview] = useState(false);
  const [catalogVersion, setCatalogVersion] = useState(0);
  const [pendingHitlCard, setPendingHitlCard] = useState<HITLApprovalCard | null>(null);
  const pendingHitlCardRef = useRef<HITLApprovalCard | null>(null);
  pendingHitlCardRef.current = pendingHitlCard;
  const [hitlError, setHitlError] = useState('');
  const [activeRoute, setActiveRoute] = useState<ActiveRoute>(initialRoute);
  const [settingsTab, setSettingsTab] = useState<SettingsTabId>('appearance');
  const [selectedHostId, setSelectedHostId] = useState('');
  const [checkedHostIds, setCheckedHostIds] = useState<Set<string>>(() => new Set());
  const [hostTab, setHostTab] = useState<HostTabId>('overview');
  const [addHostTick, setAddHostTick] = useState(0);
  const [hostsRefreshTick, setHostsRefreshTick] = useState(0);
  const [activeSessions, setActiveSessions] = useState<ActiveSessionInfo[]>([]);
  const [railExpanded, setRailExpanded] = useState(false);
  const [logExpanded, setLogExpanded] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [agentOpen, setAgentOpen] = useState(false);
  const [agentSeed, setAgentSeed] = useState<AgentContextSeed | null>(null);
  const [unreadCronCount, setUnreadCronCount] = useState(0);
  const [locales, setLocales] = useState<LocaleInfo[]>([
    { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
    { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
  ]);
  const [credentials, setCredentials] = useState<CredentialMeta[]>([]);
  const [logs, setLogs] = useState<LogEntry[]>([]);

  // catalogVersion is read via state re-render after external pack registration
  const effectiveLocale = catalogVersion >= 0 ? resolveEffectiveLocale(settings.ui.locale) : 'en-US';
  const effectiveMode = useMemo(
    () => resolveEffectiveMode(settings.appearance.mode),
    [settings.appearance.mode],
  );

  useEffect(() => {
    applyThemeState(settings.appearance);
    updateAllTerminalsTheme(effectiveMode, settings.terminal.fontSize);
  }, [settings.appearance, settings.terminal.fontSize, effectiveMode]);

  useEffect(() => {
    const wanted = settings.ui.locale;
    let target = '';
    if (wanted && wanted !== 'zh-CN' && wanted !== 'en-US') {
      if (wanted === 'auto') {
        const nav = typeof navigator !== 'undefined' ? navigator.language.toLowerCase() : '';
        const match = locales.find(
          (l) =>
            !l.builtIn &&
            l.valid &&
            (l.code.toLowerCase() === nav || nav.startsWith(`${l.code.toLowerCase().split('-')[0]}-`)),
        );
        if (match) target = match.code;
      } else {
        target = wanted;
      }
    }
    if (!target) return;
    let cancelled = false;
    void I18nApi.getPack(target)
      .then(() => {
        if (!cancelled) setCatalogVersion((v) => v + 1);
      })
      .catch(() => {
        // fallback to en-US silently if external pack cannot be fetched
      });
    return () => {
      cancelled = true;
    };
  }, [settings.ui.locale, locales]);

  const refreshVault = useCallback(async () => {
    try {
      const list = await VaultApi.list();
      setCredentials(list);
    } catch {
      // ignore initial transient errors
    }
  }, []);

  useEffect(() => {
    let active = true;
    void (async () => {
      try {
        const [s, locs, creds, recentLogs, unread] = await Promise.all([
          SettingsApi.get(),
          I18nApi.listLocales(),
          VaultApi.list(),
          LogsApi.list('all', '', 100),
          AgentApi.unreadCronCount().catch(() => 0),
        ]);
        if (!active) return;
        setSavedSettings(s);
        setSettings(s);
        setDirtyPreview(false);
        setRailExpanded(s.ui.railExpanded);
        setLogExpanded(s.ui.logBarExpanded);
        setLocales(locs);
        setCredentials(creds);
        setLogs(recentLogs);
        setUnreadCronCount(unread);
      } catch {
        // fallback defaults already hydrated
      }
    })();

    const unsub = LogsApi.subscribe((ev, data) => {
      if (ev === 'logs:entry' && data) {
        setLogs((prev) => [...prev.slice(-199), data as LogEntry]);
      } else if (ev === 'settings:updated' && data) {
        const next = data as Settings;
        setSavedSettings(next);
        setSettings(next);
        setDirtyPreview(false);
        setHitlError('');
        setPendingHitlCard(null);
      } else if (ev === 'settings:hitl_required' && data) {
        const incoming = data as HITLApprovalCard;
        const incomingTokenValid = Boolean(incoming.token && incoming.token !== '[REDACTED_SECRET]');
        const cur = pendingHitlCardRef.current;
        if (!incomingTokenValid && cur?.token && cur.token !== '[REDACTED_SECRET]') {
          return;
        }
        setHitlError('');
        setPendingHitlCard(incoming);
      } else if (ev === 'vault:updated') {
        void refreshVault();
      } else if (ev === 'i18n:updated' && Array.isArray(data)) {
        setLocales(data as LocaleInfo[]);
      } else if (ev === 'ssh:data' && data) {
        handleSshDataFromWsOrEvent(data as SshStreamChunk, false);
      } else if (ev === 'ssh:state' && data) {
        handleSshDataFromWsOrEvent(data as SshStreamChunk, false);
        void SshApi.listActiveSessions().then(setActiveSessions).catch(() => {});
        setHostsRefreshTick((v) => v + 1);
      } else if (ev === 'vps:updated' || ev === 'probe:updated') {
        setHostsRefreshTick((v) => v + 1);
      } else if (ev === 'agent:session') {
        void AgentApi.unreadCronCount().then(setUnreadCronCount).catch(() => {});
      }
    });

    return () => {
      active = false;
      unsub();
    };
  }, [refreshVault]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const mod = e.ctrlKey || e.metaKey;
      if (!mod) return;
      const key = e.key.toLowerCase();
      if (key === 'k') {
        e.preventDefault();
        setPaletteOpen((v) => !v);
      } else if (key === 'j') {
        e.preventDefault();
        setAgentOpen((v) => !v);
      } else if (key === ',') {
        e.preventDefault();
        setActiveRoute('settings');
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  const handleToggleTheme = async () => {
    const next = await ShellApi.toggleThemeMode();
    setSavedSettings(next);
    setSettings(next);
    setDirtyPreview(false);
  };

  const handleToggleLocale = async () => {
    const nextLoc = effectiveLocale === 'zh-CN' ? 'en-US' : 'zh-CN';
    const next = await I18nApi.setLocale(nextLoc);
    setSavedSettings(next);
    setSettings(next);
    setDirtyPreview(false);
  };

  const handleToggleRail = async () => {
    const nextExp = !railExpanded;
    setRailExpanded(nextExp);
    try {
      const next = await ShellApi.setRailExpanded(nextExp);
      setSavedSettings(next);
      setSettings(next);
      setDirtyPreview(false);
    } catch {
      // keep local UI state
    }
  };

  const handlePaletteAction = (action: string) => {
    if (action === 'route:hosts') setActiveRoute('hosts');
    else if (action === 'action:add-host') {
      setActiveRoute('hosts');
      setAddHostTick((v) => v + 1);
    } else if (action.startsWith('host:')) {
      const [, hid, tab] = action.split(':');
      if (hid) setSelectedHostId(hid);
      if (tab === 'overview' || tab === 'ssh' || tab === 'sftp' || tab === 'logs') {
        setHostTab(tab);
      }
      setActiveRoute('hosts');
    } else if (action === 'route:workflows') setActiveRoute('workflows');
    else if (action.startsWith('settings:')) {
      setActiveRoute('settings');
      setSettingsTab(action.split(':')[1] as SettingsTabId);
    } else if (action === 'action:toggle-theme') {
      void handleToggleTheme();
    } else if (action === 'action:toggle-agent') {
      setAgentOpen((v) => !v);
    } else if (action === 'action:toggle-logs') {
      setLogExpanded((v) => !v);
    }
  };

  const breadcrumb =
    activeRoute === 'hosts'
      ? `RouteHelm / ${translate(effectiveLocale, 'core.shell.nav.hosts')}`
      : activeRoute === 'workflows'
        ? `RouteHelm / ${translate(effectiveLocale, 'core.shell.nav.workflows')}`
        : `RouteHelm / ${translate(effectiveLocale, 'core.settings.title')} / ${translate(effectiveLocale, `core.settings.tab.${settingsTab}`)}`;

  return (
    <TooltipProvider>
      <div className="rh-app" data-testid="rh-app">
        <Titlebar
          breadcrumb={breadcrumb}
          effectiveMode={effectiveMode}
          locale={effectiveLocale}
          railExpanded={railExpanded}
          onToggleRail={() => void handleToggleRail()}
          onToggleTheme={() => void handleToggleTheme()}
          onToggleLocale={() => void handleToggleLocale()}
        />

        <div className="rh-shell-body">
          <NavRail
            expanded={railExpanded}
            activeRoute={activeRoute}
            agentDrawerOpen={agentOpen}
            effectiveMode={effectiveMode}
            locale={effectiveLocale}
            hasAgentUnread={unreadCronCount > 0}
            activeSessions={activeSessions.map((s) => ({
              sessionId: s.sessionId,
              hostId: s.hostId,
              hostName: s.hostName,
              kind: s.kind,
            }))}
            onSelectRoute={setActiveRoute}
            onSelectSession={(sess) => {
              setActiveRoute('hosts');
              setSelectedHostId(sess.hostId);
              setHostTab(sess.kind === 'SFTP' ? 'sftp' : 'ssh');
            }}
            onOpenPalette={() => setPaletteOpen(true)}
            onToggleAgentDrawer={() => setAgentOpen((v) => !v)}
            onToggleTheme={() => void handleToggleTheme()}
          />

          <div className="rh-main-col">
            {hitlError && !pendingHitlCard && (
              <div className="px-3 pt-2">
                <Alert variant="danger" data-testid="app-hitl-error">
                  <span>{hitlError}</span>
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={translate(effectiveLocale, 'core.agent.drawer.close')}
                    data-testid="app-hitl-error-dismiss"
                    onClick={() => setHitlError('')}
                  >
                    <XIcon className="h-3.5 w-3.5" />
                  </Button>
                </Alert>
              </div>
            )}
            <div className="rh-workspace">
              {activeRoute === 'hosts' && (
                <HostWorkbench
                  locale={effectiveLocale}
                  effectiveMode={effectiveMode}
                  settings={settings}
                  credentials={credentials}
                  selectedHostId={selectedHostId}
                  checkedHostIds={checkedHostIds}
                  activeTab={hostTab}
                  addModalRequestTick={addHostTick}
                  refreshTick={hostsRefreshTick}
                  onSelectHost={setSelectedHostId}
                  onCheckedHostIdsChange={setCheckedHostIds}
                  onChangeTab={setHostTab}
                  onActiveSessionsChange={setActiveSessions}
                  onRefreshVault={() => void refreshVault()}
                  onOpenVaultSettings={() => {
                    setActiveRoute('settings');
                    setSettingsTab('vault');
                  }}
                  onRunWorkflow={(hostIds) => {
                    setAgentSeed({
                      nonce: Date.now(),
                      hostIds,
                      contextRefs: [],
                      prompt: `Target hosts for audit workflow: ${hostIds.join(', ')}`,
                    });
                    setActiveRoute('workflows');
                  }}
                  onAskAgent={({ hostIds, prompt }) => {
                    setAgentSeed({
                      nonce: Date.now(),
                      hostIds,
                      contextRefs: [],
                      prompt,
                    });
                    setAgentOpen(true);
                  }}
                />
              )}
              {activeRoute === 'workflows' && (
                <WorkflowHubPlaceholder
                  locale={effectiveLocale}
                  onOpenSettings={() => setActiveRoute('settings')}
                />
              )}
              {activeRoute === 'settings' && (
                <SettingsWorkspace
                  settings={settings}
                  savedSettings={savedSettings}
                  dirtyPreview={dirtyPreview}
                  externalHitlCard={pendingHitlCard}
                  hitlManagedByParent={true}
                  activeTab={settingsTab}
                  effectiveLocale={effectiveLocale}
                  locales={locales}
                  credentials={credentials}
                  onChangeTab={setSettingsTab}
                  onSettingsUpdated={(next, previewOnly) => {
                    if (previewOnly) {
                      setSettings(next);
                      setDirtyPreview(true);
                    } else {
                      setSavedSettings(next);
                      setSettings(next);
                      setDirtyPreview(false);
                    }
                  }}
                  onRequestHitlCard={(card) => {
                    setHitlError('');
                    setPendingHitlCard(card);
                  }}
                  onClearExternalHitlCard={() => {
                    setHitlError('');
                    setPendingHitlCard(null);
                  }}
                  onRefreshVault={() => void refreshVault()}
                  onLocalesReloaded={setLocales}
                />
              )}

              <AgentDrawer
                open={agentOpen}
                settings={settings}
                locale={effectiveLocale}
                contextSeed={agentSeed}
                onClose={() => setAgentOpen(false)}
                onUnreadCronChange={setUnreadCronCount}
                onSettingsHitlRequired={(card) => {
                  setHitlError('');
                  setPendingHitlCard(card);
                }}
                onOpenAgentSettings={() => {
                  setActiveRoute('settings');
                  setSettingsTab('agent');
                }}
                onJumpToHost={(hostId) => {
                  setActiveRoute('hosts');
                  setSelectedHostId(hostId);
                  return true;
                }}
                onJumpToWorkflow={() => {
                  setActiveRoute('workflows');
                  return true;
                }}
              />
            </div>

            <LiveLogBar
              expanded={logExpanded}
              logs={logs}
              locale={effectiveLocale}
              onToggleExpanded={() => setLogExpanded((v) => !v)}
              onAskAgent={(summary) => {
                setAgentSeed({
                  nonce: Date.now(),
                  hostIds: [],
                  contextRefs: [
                    {
                      type: 'logs',
                      id: `logs-${Date.now()}`,
                      label: 'live-logs',
                      excerpt: summary,
                    },
                  ],
                  prompt: `Diagnose log entry:\n${summary}`,
                });
                setAgentOpen(true);
              }}
            />
          </div>
        </div>

        <CommandPalette
          open={paletteOpen}
          locale={effectiveLocale}
          onOpenChange={setPaletteOpen}
          onExecuteAction={handlePaletteAction}
        />

        <HitlDiffModal
          card={pendingHitlCard}
          locale={effectiveLocale}
          error={hitlError}
          onForceClose={() => {
            setPendingHitlCard(null);
            setHitlError('');
          }}
          onApprove={(token) => {
            setHitlError('');
            void SettingsApi.approvePatch(token)
              .then((next) => {
                setPendingHitlCard(null);
                setSavedSettings(next);
                setSettings(next);
                setDirtyPreview(false);
              })
              .catch((e: unknown) => {
                setHitlError(e instanceof Error ? e.message : String(e));
              });
          }}
          onReject={(token) => {
            setHitlError('');
            void SettingsApi.rejectPatch(token)
              .then(async () => {
                setPendingHitlCard(null);
                const saved = await SettingsApi.get();
                setSavedSettings(saved);
                setSettings(saved);
                setDirtyPreview(false);
              })
              .catch((e: unknown) => {
                setPendingHitlCard(null);
                setHitlError(e instanceof Error ? e.message : String(e));
              });
          }}
        />
      </div>
    </TooltipProvider>
  );
}

export default App;
