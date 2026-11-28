import { XIcon } from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Button, TooltipProvider } from '@/components/ui';
import {
  AgentApi,
  detectRuntimeMode,
  I18nApi,
  LogsApi,
  SettingsApi,
  ShellApi,
  SshApi,
  UpdaterApi,
  VaultApi,
  WorkflowApi,
  type ActiveSessionInfo,
  type BackupSnapshotInfo,
  type CredentialMeta,
  type GuardChoice,
  type LogEntry,
  type QuitGuardStatus,
  type SshStreamChunk,
  type UpdaterStatus,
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
import { AntiKillGuardModal } from '@/features/shell/AntiKillGuardModal';
import { LiveLogBar } from '@/features/shell/LiveLogBar';
import { NavRail, type ActiveRoute } from '@/features/shell/NavRail';
import { Titlebar } from '@/features/shell/Titlebar';
import { WorkflowWorkspace } from '@/features/workflow/WorkflowWorkspace';
import type { AgentContextSeed } from '@/lib/agent-types';
import type { WorkflowSeed } from '@/lib/workflow-types';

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
  const [workflowSeed, setWorkflowSeed] = useState<WorkflowSeed | null>(null);
  const [draftPreviewEvent, setDraftPreviewEvent] = useState<{
    nonce: number;
    payload: Record<string, unknown>;
  } | null>(null);
  const [cronSessions, setCronSessions] = useState<
    Array<{ workflowId: string; name: string; cronExpr: string; kind: string }>
  >([]);
  const [locales, setLocales] = useState<LocaleInfo[]>([
    { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
    { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
  ]);
  const [credentials, setCredentials] = useState<CredentialMeta[]>([]);
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [updaterStatus, setUpdaterStatus] = useState<UpdaterStatus>(() => ({
    currentVersion: '1.0.0',
    channel: 'stable',
    checkInterval: 'daily',
    downloadPolicy: 'notify-only',
    proxyMode: 'system',
    state: 'idle',
    updateAvailable: false,
    skipped: false,
    assetSize: 0,
    downloadedBytes: 0,
    totalBytes: 0,
    progressPercent: 0,
    verified: false,
    installOnQuit: false,
    restartPending: false,
  }));
  const [snapshots, setSnapshots] = useState<BackupSnapshotInfo[]>([]);
  const [updaterBusy, setUpdaterBusy] = useState(false);
  const [guardModalOpen, setGuardModalOpen] = useState(false);
  const [guardStatus, setGuardStatus] = useState<QuitGuardStatus | null>(null);
  const [guardError, setGuardError] = useState('');
  const [quitWaiting, setQuitWaiting] = useState(false);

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

  const refreshCronSessions = useCallback(async () => {
    try {
      const list = await WorkflowApi.listActiveCronSessions();
      setCronSessions(list);
    } catch {
      // ignore initial transient errors
    }
  }, []);

  const handleClearWorkflowSeed = useCallback(() => {
    setWorkflowSeed(null);
  }, []);

  const handleClearDraftPreview = useCallback(() => {
    setDraftPreviewEvent(null);
  }, []);

  const handleCronSessionsChanged = useCallback(() => {
    void refreshCronSessions();
  }, [refreshCronSessions]);

  useEffect(() => {
    let active = true;
    void (async () => {
      try {
        const [s, locs, creds, recentLogs, unread, crons, updSt, snapList] = await Promise.all([
          SettingsApi.get(),
          I18nApi.listLocales(),
          VaultApi.list(),
          LogsApi.list('all', '', 100),
          AgentApi.unreadCronCount().catch(() => 0),
          WorkflowApi.listActiveCronSessions().catch(() => []),
          UpdaterApi.getStatus().catch(() => null),
          UpdaterApi.listSnapshots().catch(() => []),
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
        setCronSessions(crons);
        if (updSt) setUpdaterStatus(updSt);
        setSnapshots(snapList);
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
      } else if (ev === 'workflow:draft_preview' && data && typeof data === 'object') {
        setDraftPreviewEvent((prev) => ({
          nonce: Math.max(Date.now(), (prev?.nonce ?? 0) + 1),
          payload: data as Record<string, unknown>,
        }));
        setActiveRoute('workflows');
      } else if (ev === 'workflow:event') {
        void refreshCronSessions();
        setHostsRefreshTick((v) => v + 1);
      } else if (ev === 'workflow:run_updated') {
        setHostsRefreshTick((v) => v + 1);
      } else if (ev === 'updater:event' && data && typeof data === 'object') {
        const nextUpd = data as UpdaterStatus;
        setUpdaterStatus(nextUpd);
        if (nextUpd.guardStatus && nextUpd.state === 'waiting_guard') {
          setGuardStatus(nextUpd.guardStatus);
        }
        if (nextUpd.state === 'applied') {
          setGuardModalOpen(false);
          setGuardError('');
          void UpdaterApi.listSnapshots().then(setSnapshots).catch(() => {});
        }
      } else if (ev === 'shell:quit_blocked' && data && typeof data === 'object') {
        setGuardStatus(data as QuitGuardStatus);
        setGuardError('');
        setGuardModalOpen(true);
      }
    });

    return () => {
      active = false;
      unsub();
    };
  }, [refreshVault, refreshCronSessions]);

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

  useEffect(() => {
    if (!quitWaiting) return;
    let active = true;
    const poll = async () => {
      try {
        const guard = await ShellApi.canQuit();
        if (!active) return;
        setGuardStatus(guard);
        if (guard.allowed) {
          setQuitWaiting(false);
          setGuardModalOpen(false);
          setGuardError('');
          if (detectRuntimeMode() === 'wails') {
            try {
              const rt = await import('@wailsio/runtime');
              await rt.Window.Close();
            } catch {
              // ignore outside Wails
            }
          }
        }
      } catch (e) {
        if (!active) return;
        setGuardError(e instanceof Error ? e.message : String(e));
        setQuitWaiting(false);
      }
    };
    const timer = window.setInterval(() => {
      void poll();
    }, 450);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [quitWaiting]);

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

  const handleCheckUpdates = useCallback(async () => {
    setUpdaterBusy(true);
    try {
      const next = await UpdaterApi.checkNow();
      setUpdaterStatus(next);
    } catch {
      const latest = await UpdaterApi.getStatus().catch(() => null);
      if (latest) setUpdaterStatus(latest);
    } finally {
      setUpdaterBusy(false);
    }
  }, []);

  const handleDownloadUpdate = useCallback(async () => {
    setUpdaterBusy(true);
    try {
      const next = await UpdaterApi.startDownload();
      setUpdaterStatus(next);
    } catch {
      const latest = await UpdaterApi.getStatus().catch(() => null);
      if (latest) setUpdaterStatus(latest);
    } finally {
      setUpdaterBusy(false);
    }
  }, []);

  const handleCancelDownload = useCallback(async () => {
    const next = await UpdaterApi.cancelDownload();
    setUpdaterStatus(next);
  }, []);

  const handleSkipVersion = useCallback(async (version?: string) => {
    setUpdaterBusy(true);
    try {
      const next = await UpdaterApi.skipVersion(version);
      setUpdaterStatus(next);
      const freshSettings = await SettingsApi.get();
      setSavedSettings(freshSettings);
      setSettings(freshSettings);
    } finally {
      setUpdaterBusy(false);
    }
  }, []);

  const handleToggleInstallOnQuit = useCallback(async (enabled: boolean) => {
    setUpdaterBusy(true);
    try {
      const next = await UpdaterApi.setInstallOnQuit(enabled);
      setUpdaterStatus(next);
      const freshSettings = await SettingsApi.get();
      setSavedSettings(freshSettings);
      setSettings(freshSettings);
    } finally {
      setUpdaterBusy(false);
    }
  }, []);

  const handleRestartAndUpdate = useCallback(async () => {
    setUpdaterBusy(true);
    setGuardError('');
    try {
      const guard = await UpdaterApi.checkRestartGuard();
      if (!guard.allowed) {
        setGuardStatus(guard);
        setGuardModalOpen(true);
        return;
      }
      const next = await UpdaterApi.prepareInstall('');
      setUpdaterStatus(next);
      const snaps = await UpdaterApi.listSnapshots().catch(() => []);
      setSnapshots(snaps);
    } catch (e) {
      const guard = await UpdaterApi.checkRestartGuard().catch(() => null);
      if (guard && !guard.allowed) {
        setGuardStatus(guard);
        setGuardModalOpen(true);
      } else {
        setGuardError(e instanceof Error ? e.message : String(e));
      }
    } finally {
      setUpdaterBusy(false);
    }
  }, []);

  const handleGuardChoice = useCallback(async (choice: Exclude<GuardChoice, ''>) => {
    setUpdaterBusy(true);
    setGuardError('');
    try {
      if (updaterStatus.verified && updaterStatus.stagedPath) {
        const next = await UpdaterApi.prepareInstall(choice);
        setUpdaterStatus(next);
        if (choice === 'install_on_quit') {
          setGuardModalOpen(false);
          const freshSettings = await SettingsApi.get();
          setSavedSettings(freshSettings);
          setSettings(freshSettings);
        } else if (choice === 'force_snapshot_restart') {
          setGuardModalOpen(false);
          const snaps = await UpdaterApi.listSnapshots().catch(() => []);
          setSnapshots(snaps);
        }
      } else {
        // Window quit blocked when no staged update exists
        if (choice === 'wait_completion') {
          setQuitWaiting(true);
        } else if (choice === 'install_on_quit') {
          setQuitWaiting(false);
          setGuardModalOpen(false);
        } else if (choice === 'force_snapshot_restart') {
          setQuitWaiting(false);
          await UpdaterApi.createSnapshot('force_quit');
          setGuardModalOpen(false);
          if (detectRuntimeMode() === 'wails') {
            const rt = await import('@wailsio/runtime');
            await rt.Window.Close();
          }
        }
      }
    } catch (e) {
      setGuardError(e instanceof Error ? e.message : String(e));
    } finally {
      setUpdaterBusy(false);
    }
  }, [updaterStatus.verified, updaterStatus.stagedPath]);

  const handleCancelWait = useCallback(async () => {
    setQuitWaiting(false);
    try {
      if (updaterStatus.state === 'waiting_guard' || updaterStatus.pendingChoice === 'wait_completion') {
        const next = await UpdaterApi.cancelWait();
        setUpdaterStatus(next);
      }
    } catch {
      // Ensure modal still closes cleanly even if cancelWait rejects in HTTP RPC mode
    } finally {
      setGuardModalOpen(false);
    }
  }, [updaterStatus.state, updaterStatus.pendingChoice]);

  const handleCreateSnapshot = useCallback(async () => {
    setUpdaterBusy(true);
    try {
      await UpdaterApi.createSnapshot('manual');
      const list = await UpdaterApi.listSnapshots();
      setSnapshots(list);
    } finally {
      setUpdaterBusy(false);
    }
  }, []);

  const handleRollbackSnapshot = useCallback(async (snapshotId: string) => {
    setUpdaterBusy(true);
    try {
      await UpdaterApi.rollbackSnapshot(snapshotId);
      const [freshSettings, creds] = await Promise.all([
        SettingsApi.get(),
        VaultApi.list().catch(() => []),
      ]);
      setSavedSettings(freshSettings);
      setSettings(freshSettings);
      setDirtyPreview(false);
      setCredentials(creds);
      setHostsRefreshTick((v) => v + 1);
    } finally {
      setUpdaterBusy(false);
    }
  }, []);

  const handleRequestClose = useCallback(async () => {
    const guard = await ShellApi.canQuit();
    if (!guard.allowed) {
      setGuardStatus(guard);
      setGuardError('');
      setGuardModalOpen(true);
      return;
    }
    if (detectRuntimeMode() === 'wails') {
      try {
        const rt = await import('@wailsio/runtime');
        await rt.Window.Close();
      } catch {
        // ignore outside Wails
      }
    }
  }, []);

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
    else if (action.startsWith('workflow:template:')) {
      const templateId = action.slice('workflow:template:'.length);
      setWorkflowSeed({ nonce: Date.now(), templateId, subView: 'canvas' });
      setActiveRoute('workflows');
    } else if (action.startsWith('workflow:open:')) {
      const workflowId = action.slice('workflow:open:'.length);
      setWorkflowSeed({ nonce: Date.now(), workflowId, subView: 'canvas' });
      setActiveRoute('workflows');
    } else if (action === 'workflow:generate') {
      setActiveRoute('workflows');
      setAgentSeed({
        nonce: Date.now(),
        hostIds: Array.from(checkedHostIds),
        contextRefs: [],
        prompt: effectiveLocale.startsWith('zh')
          ? '请帮我生成一条巡检与部署工作流草稿'
          : 'Draft a route audit and deploy workflow for my VPS hosts',
      });
      setAgentOpen(true);
    } else if (action.startsWith('settings:')) {
      setActiveRoute('settings');
      setSettingsTab(action.split(':')[1] as SettingsTabId);
    } else if (action === 'action:toggle-theme') {
      void handleToggleTheme();
    } else if (action === 'action:check-updates') {
      void handleCheckUpdates();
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
          onRequestClose={() => void handleRequestClose()}
        />

        <div className="rh-shell-body">
          <NavRail
            expanded={railExpanded}
            activeRoute={activeRoute}
            agentDrawerOpen={agentOpen}
            effectiveMode={effectiveMode}
            locale={effectiveLocale}
            hasAgentUnread={unreadCronCount > 0}
            hasUpdateNotice={Boolean(updaterStatus.updateAvailable && !updaterStatus.skipped)}
            activeSessions={[
              ...activeSessions.map((s) => ({
                sessionId: s.sessionId,
                hostId: s.hostId,
                hostName: s.hostName,
                kind: s.kind,
              })),
              ...cronSessions.map((c) => ({
                sessionId: `cron-${c.workflowId}`,
                hostId: c.workflowId,
                hostName: c.name,
                kind: 'CRON',
              })),
            ]}
            onSelectRoute={setActiveRoute}
            onSelectSession={(sess) => {
              if (sess.kind === 'CRON' || sess.kind === 'WORKFLOW') {
                setWorkflowSeed({ nonce: Date.now(), workflowId: sess.hostId, subView: 'canvas' });
                setActiveRoute('workflows');
                return;
              }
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
                    setWorkflowSeed({
                      nonce: Date.now(),
                      hostIds,
                      subView: 'hub',
                    });
                    setActiveRoute('workflows');
                  }}
                  onOpenWorkflowRun={(workflowId, runId, hostId) => {
                    setWorkflowSeed({
                      nonce: Date.now(),
                      workflowId,
                      runId,
                      hostIds: hostId ? [hostId] : undefined,
                      subView: 'replay',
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
                <WorkflowWorkspace
                  locale={effectiveLocale}
                  seed={workflowSeed}
                  draftPreviewEvent={draftPreviewEvent}
                  onClearSeed={handleClearWorkflowSeed}
                  onClearDraftPreview={handleClearDraftPreview}
                  onAskAgent={({ hostIds, prompt, workflowId }) => {
                    setAgentSeed({
                      nonce: Date.now(),
                      hostIds,
                      contextRefs: workflowId
                        ? [{ type: 'workflow', id: `workflow:${workflowId}`, label: workflowId }]
                        : [],
                      prompt,
                    });
                    setAgentOpen(true);
                  }}
                  onCronSessionsChanged={handleCronSessionsChanged}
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
                  updaterStatus={updaterStatus}
                  snapshots={snapshots}
                  updaterBusy={updaterBusy}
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
                  onCheckUpdates={() => void handleCheckUpdates()}
                  onDownloadUpdate={() => void handleDownloadUpdate()}
                  onCancelDownload={() => void handleCancelDownload()}
                  onSkipVersion={(ver) => void handleSkipVersion(ver)}
                  onToggleInstallOnQuit={(enabled) => void handleToggleInstallOnQuit(enabled)}
                  onRestartAndUpdate={() => void handleRestartAndUpdate()}
                  onCancelWait={() => void handleCancelWait()}
                  onCreateSnapshot={() => void handleCreateSnapshot()}
                  onRollbackSnapshot={(id) => void handleRollbackSnapshot(id)}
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
                onJumpToWorkflow={(workflowId, nodeId) => {
                  setWorkflowSeed({
                    nonce: Date.now(),
                    workflowId,
                    nodeId,
                    subView: 'canvas',
                  });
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

        <AntiKillGuardModal
          open={guardModalOpen}
          locale={effectiveLocale}
          guardStatus={guardStatus}
          waiting={
            quitWaiting ||
            (updaterStatus.state === 'waiting_guard' && updaterStatus.pendingChoice === 'wait_completion')
          }
          busy={updaterBusy}
          error={guardError}
          onClose={() => {
            setQuitWaiting(false);
            setGuardModalOpen(false);
          }}
          onChoose={(choice) => void handleGuardChoice(choice)}
          onCancelWait={() => void handleCancelWait()}
        />
      </div>
    </TooltipProvider>
  );
}

export default App;
