import { ensureLocaleLoaded, persistLocaleHint } from '../i18n';
import { normalizeMonitorSnapshot } from '../probe-types';
import type { Settings, SetupInboxStatus } from '../settings-schema';
import type { ShellBootstrapState, PaletteItem, QuitGuardStatus, GuardChoice, UpdaterStatus, BackupSnapshotInfo } from './types';
import { detectRuntimeMode, callBackend, emitStandalone } from './shared';

const loadStandalone = () => import('../standalone/system-standalone');

function normalizeBootstrapSetupInbox(
  raw: SetupInboxStatus | null | undefined,
): SetupInboxStatus | null {
  if (!raw) return null;
  const safeItems = Array.isArray(raw.items)
    ? raw.items.map((it) => ({
        ...it,
        scopes: Array.isArray(it.scopes) ? it.scopes : [],
        missingScopes: Array.isArray(it.missingScopes) ? it.missingScopes : [],
        guideSteps: Array.isArray(it.guideSteps) ? it.guideSteps : [],
        guideStepsEn: Array.isArray(it.guideStepsEn) ? it.guideStepsEn : [],
        quickActions: Array.isArray(it.quickActions) ? it.quickActions : [],
      }))
    : [];
  const rawPanel = raw.probePanel;
  return {
    llmReady: Boolean(raw.llmReady),
    llmProvider: raw.llmProvider ?? '',
    pendingCount: typeof raw.pendingCount === 'number' ? raw.pendingCount : 0,
    expiredCount: typeof raw.expiredCount === 'number' ? raw.expiredCount : 0,
    items: safeItems,
    probePanel: {
      configured: Boolean(rawPanel?.configured),
      activeBackend: rawPanel?.activeBackend ?? '',
      targetLabel: rawPanel?.targetLabel ?? '',
      endpoint: rawPanel?.endpoint ?? '',
      eligibleHosts: Array.isArray(rawPanel?.eligibleHosts) ? rawPanel.eligibleHosts : [],
      excludedHosts: Array.isArray(rawPanel?.excludedHosts) ? rawPanel.excludedHosts : [],
    },
  };
}

export const ShellApi = {
  async getBootstrapState(): Promise<ShellBootstrapState> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<ShellBootstrapState>('ShellService.GetBootstrapState', {}, []);
      persistLocaleHint(raw?.settings?.ui?.locale);
      await ensureLocaleLoaded(raw?.settings?.ui?.locale);
      const needsConfirm = Boolean(raw.needsDataDirConfirm ?? raw.needsConfirm);
      return {
        ...raw,
        catalog: raw.catalog ?? {},
        locales: Array.isArray(raw.locales) ? raw.locales : [],
        recentLogs: Array.isArray(raw.recentLogs) ? raw.recentLogs : [],
        themePresets: Array.isArray(raw.themePresets) ? raw.themePresets : [],
        credentials: Array.isArray(raw.credentials) ? raw.credentials : undefined,
        unreadCronCount:
          typeof raw.unreadCronCount === 'number' ? raw.unreadCronCount : undefined,
        cronSessions: Array.isArray(raw.cronSessions) ? raw.cronSessions : undefined,
        updaterStatus: raw.updaterStatus ?? null,
        setupInbox: normalizeBootstrapSetupInbox(raw.setupInbox),
        proxyStatus: raw.proxyStatus ?? null,
        monitorSnapshot: raw.monitorSnapshot
          ? normalizeMonitorSnapshot(raw.monitorSnapshot)
          : null,
        needsDataDirConfirm: needsConfirm,
        needsConfirm,
        recommendedDataDir: raw.recommendedDataDir || raw.dataDir,
      };
    }
    return (await loadStandalone()).standaloneShellApi.getBootstrapState();
  },

  async toggleThemeMode(): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('ShellService.ToggleThemeMode', {}, []);
    }
    return (await loadStandalone()).standaloneShellApi.toggleThemeMode();
  },

  async setRailExpanded(expanded: boolean): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('ShellService.SetRailExpanded', { expanded }, [expanded]);
    }
    return (await loadStandalone()).standaloneShellApi.setRailExpanded(expanded);
  },

  async searchCommandPalette(query: string): Promise<PaletteItem[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<PaletteItem[] | null>('ShellService.SearchCommandPalette', { query }, [
          query,
        ])) ?? []
      );
    }
    return (await loadStandalone()).standaloneShellApi.searchCommandPalette(query);
  },

  async canQuit(): Promise<QuitGuardStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<QuitGuardStatus>('ShellService.CanQuit', {}, []);
    }
    return (await loadStandalone()).standaloneShellApi.canQuit();
  },

  async minimizeToTray(): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('ShellService.MinimizeToTray', {}, []);
      return;
    }
    emitStandalone('shell:minimized_to_tray', { ok: true });
  },

  async openMainWindow(route = ''): Promise<void> {
    const cleanRoute = route.trim();
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('ShellService.OpenMainWindow', { route: cleanRoute }, [cleanRoute]);
      return;
    }
    if (cleanRoute) {
      emitStandalone('agent:ui_nav', { route: cleanRoute });
    }
  },

  async hideTrayPopover(): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('ShellService.HideTrayPopover', {}, []);
      return;
    }
  },

  async quitApp(): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('ShellService.QuitApp', {}, []);
      return;
    }
    return (await loadStandalone()).standaloneShellApi.quitApp();
  },

  async promptTunPrivilege(errMsg = '', startProxy = false): Promise<void> {
    const cleanErr = errMsg.trim();
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>(
        'ShellService.PromptTunPrivilege',
        { errMsg: cleanErr, startProxy },
        [cleanErr, startProxy],
      );
      return;
    }
    emitStandalone('agent:ui_nav', { route: 'proxy', tab: 'overview' });
    emitStandalone('proxy:tun_privilege_required', {
      source: 'tray',
      startProxy,
      error: cleanErr,
    });
  },
};

export const UpdaterApi = {
  async getStatus(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.GetStatus', {}, []);
    }
    return (await loadStandalone()).standaloneUpdaterApi.getStatus();
  },

  async checkNow(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.CheckNow', {}, []);
    }
    return (await loadStandalone()).standaloneUpdaterApi.checkNow();
  },

  async startDownload(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.StartDownload', {}, []);
    }
    return (await loadStandalone()).standaloneUpdaterApi.startDownload();
  },

  async cancelDownload(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.CancelDownload', {}, []);
    }
    return (await loadStandalone()).standaloneUpdaterApi.cancelDownload();
  },

  async skipVersion(version?: string): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.SkipVersion', { version: version ?? '' }, [version ?? '']);
    }
    return (await loadStandalone()).standaloneUpdaterApi.skipVersion(version);
  },

  async setInstallOnQuit(enabled: boolean): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.SetInstallOnQuit', { enabled }, [enabled]);
    }
    return (await loadStandalone()).standaloneUpdaterApi.setInstallOnQuit(enabled);
  },

  async checkRestartGuard(): Promise<QuitGuardStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<QuitGuardStatus>('UpdaterService.CheckRestartGuard', {}, []);
    }
    return (await loadStandalone()).standaloneUpdaterApi.checkRestartGuard();
  },

  async prepareInstall(choice: GuardChoice = ''): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.PrepareInstall', { choice }, [choice]);
    }
    return (await loadStandalone()).standaloneUpdaterApi.prepareInstall(choice);
  },

  async cancelWait(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.CancelWait', {}, []);
    }
    return (await loadStandalone()).standaloneUpdaterApi.cancelWait();
  },

  async createSnapshot(reason = 'manual'): Promise<BackupSnapshotInfo> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<BackupSnapshotInfo>('UpdaterService.CreateSnapshot', { reason }, [reason]);
    }
    return (await loadStandalone()).standaloneUpdaterApi.createSnapshot(reason);
  },

  async listSnapshots(): Promise<BackupSnapshotInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<BackupSnapshotInfo[] | null>('UpdaterService.ListSnapshots', {}, [])) ?? [];
    }
    return (await loadStandalone()).standaloneUpdaterApi.listSnapshots();
  },

  async rollbackSnapshot(snapshotId: string): Promise<BackupSnapshotInfo> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<BackupSnapshotInfo>('UpdaterService.RollbackSnapshot', { snapshotId }, [snapshotId]);
    }
    return (await loadStandalone()).standaloneUpdaterApi.rollbackSnapshot(snapshotId);
  },
};
