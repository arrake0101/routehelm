import { normalizeLocalProxySettings, type LocalProxySettingsSchema } from '../settings-schema';
import { standaloneProxyApi } from '../proxy-standalone';
import type { ConnectionsSnapshotDTO, ConnectivityCheckResult, ConnectivityCheckTarget, CreateManagedProfileInput, ExternalProxyProfile, KernelDownloadProgress, LocalProxySettings, ProxyApiBridge, ProxyGroupDTO, ProxyImportExternalInput, ProxyLogEntry, ProxyLogLevel, ProxyMemorySample, ProxyMode, ProxyRuleDTO, ProxyRuntimeStatus, ProxySourceKind, ProxyStartInput, ProxySubscriptionProfileOption, ProxyTrafficSample, STUNCheckResult, UpdateManagedProfileInput } from '../proxy-types';
import type { SimulateRouteInput, SimulateRouteResult } from '../subscription-types';
import { detectRuntimeMode, callBackend, standalone, emitStandalone, subscribeEvent } from './shared';
import { SubscriptionsApi } from './subscription';

function normalizeProxyGroup(group: ProxyGroupDTO): ProxyGroupDTO {
  return {
    ...group,
    all: Array.isArray(group.all) ? group.all : [],
    nodes: Array.isArray(group.nodes) ? group.nodes : [],
  };
}

function normalizeConnectionsSnapshot(
  raw: ConnectionsSnapshotDTO | null | undefined,
): ConnectionsSnapshotDTO {
  const mapList = (list: ConnectionsSnapshotDTO['active'] | null | undefined) =>
    Array.isArray(list)
      ? list.map((c) => ({
          ...c,
          chains: Array.isArray(c.chains) ? c.chains : [],
        }))
      : [];
  return {
    uploadTotal: raw?.uploadTotal ?? 0,
    downloadTotal: raw?.downloadTotal ?? 0,
    active: mapList(raw?.active),
    closed: mapList(raw?.closed),
  };
}

export const ProxyApi: ProxyApiBridge = {
  async getStatus(): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.getStatus();
    }
    return callBackend<ProxyRuntimeStatus>('ProxyService.GetStatus', {}, []);
  },

  async start(input?: ProxyStartInput): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.start(input);
    }
    const payload = input ?? {};
    return callBackend<ProxyRuntimeStatus>('ProxyService.Start', payload, [payload]);
  },

  async stop(): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.stop();
    }
    return callBackend<ProxyRuntimeStatus>('ProxyService.Stop', {}, []);
  },

  async reload(): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.reload();
    }
    return callBackend<ProxyRuntimeStatus>('ProxyService.Reload', {}, []);
  },

  async setMode(mode: ProxyMode): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.setMode(mode);
    }
    return callBackend<ProxyRuntimeStatus>('ProxyService.SetMode', { mode }, [mode]);
  },

  async setSystemProxy(enabled: boolean): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.setSystemProxy(enabled);
    }
    return callBackend<ProxyRuntimeStatus>('ProxyService.SetSystemProxy', { enabled }, [enabled]);
  },

  async selectProfile(
    sourceKind: ProxySourceKind,
    profileId: string,
  ): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.selectProfile(sourceKind, profileId);
    }
    return callBackend<ProxyRuntimeStatus>(
      'ProxyService.SelectProfile',
      { sourceKind, profileId },
      [sourceKind, profileId],
    );
  },

  async refreshBuiltinProfile(profileId: string): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      if (standaloneProxyApi.refreshBuiltinProfile) {
        return standaloneProxyApi.refreshBuiltinProfile(profileId);
      }
      return standaloneProxyApi.reload();
    }
    return callBackend<ProxyRuntimeStatus>(
      'ProxyService.RefreshBuiltinProfile',
      { profileId },
      [profileId],
    );
  },

  async updateBuiltinProfileSettings(
    profileId: string,
    autoUpdate: boolean,
    intervalMinutes: number,
  ): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      if (standaloneProxyApi.updateBuiltinProfileSettings) {
        return standaloneProxyApi.updateBuiltinProfileSettings(
          profileId,
          autoUpdate,
          intervalMinutes,
        );
      }
      return standaloneProxyApi.getStatus();
    }
    return callBackend<ProxyRuntimeStatus>(
      'ProxyService.UpdateBuiltinProfileSettings',
      { profileId, autoUpdate, intervalMinutes },
      [profileId, autoUpdate, intervalMinutes],
    );
  },

  async getGroups(): Promise<ProxyGroupDTO[]> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.getGroups();
    }
    const list =
      (await callBackend<ProxyGroupDTO[] | null>('ProxyService.GetGroups', {}, [])) ?? [];
    return list.map(normalizeProxyGroup);
  },

  async selectGroupNode(group: string, node: string): Promise<ProxyGroupDTO[]> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.selectGroupNode(group, node);
    }
    const list =
      (await callBackend<ProxyGroupDTO[] | null>(
        'ProxyService.SelectGroupNode',
        { group, node },
        [group, node],
      )) ?? [];
    return list.map(normalizeProxyGroup);
  },

  async testNodeDelay(node: string, testUrl?: string, timeoutMs?: number): Promise<number> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.testNodeDelay(node, testUrl, timeoutMs);
    }
    const url = testUrl ?? '';
    const timeout = timeoutMs ?? 5000;
    return callBackend<number>(
      'ProxyService.TestNodeDelay',
      { node, testUrl: url, timeoutMs: timeout },
      [node, url, timeout],
    );
  },

  async testGroupDelay(
    group: string,
    testUrl?: string,
    timeoutMs?: number,
  ): Promise<Record<string, number>> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.testGroupDelay(group, testUrl, timeoutMs);
    }
    const url = testUrl ?? '';
    const timeout = timeoutMs ?? 5000;
    return (
      (await callBackend<Record<string, number> | null>(
        'ProxyService.TestGroupDelay',
        { group, testUrl: url, timeoutMs: timeout },
        [group, url, timeout],
      )) ?? {}
    );
  },

  async getConnections(): Promise<ConnectionsSnapshotDTO> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.getConnections();
    }
    const snap = await callBackend<ConnectionsSnapshotDTO | null>(
      'ProxyService.GetConnections',
      {},
      [],
    );
    return normalizeConnectionsSnapshot(snap);
  },

  async closeConnection(id: string): Promise<void> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.closeConnection(id);
    }
    await callBackend('ProxyService.CloseConnection', { id }, [id]);
  },

  async closeAllConnections(): Promise<void> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.closeAllConnections();
    }
    await callBackend('ProxyService.CloseAllConnections', {}, []);
  },

  async getRules(): Promise<ProxyRuleDTO[]> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.getRules();
    }
    return (await callBackend<ProxyRuleDTO[] | null>('ProxyService.GetRules', {}, [])) ?? [];
  },

  async getLogs(level?: ProxyLogLevel): Promise<ProxyLogEntry[]> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.getLogs(level);
    }
    const lv = level ?? '';
    return (
      (await callBackend<ProxyLogEntry[] | null>('ProxyService.GetLogs', { level: lv }, [lv])) ??
      []
    );
  },

  async clearLogs(): Promise<void> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.clearLogs();
    }
    await callBackend('ProxyService.ClearLogs', {}, []);
  },

  async runConnectivityChecks(
    targets?: ConnectivityCheckTarget[],
  ): Promise<ConnectivityCheckResult[]> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.runConnectivityChecks(targets);
    }
    const list = targets ?? [];
    return (
      (await callBackend<ConnectivityCheckResult[] | null>(
        'ProxyService.RunConnectivityChecks',
        { targets: list },
        [list],
      )) ?? []
    );
  },

  async runStunTest(server?: string): Promise<STUNCheckResult> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.runStunTest(server);
    }
    const target = server ?? '';
    return callBackend<STUNCheckResult>('ProxyService.RunSTUNTest', { server: target }, [target]);
  },

  async listExternalProfiles(): Promise<ExternalProxyProfile[]> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.listExternalProfiles();
    }
    return (
      (await callBackend<ExternalProxyProfile[] | null>(
        'ProxyService.ListExternalProfiles',
        {},
        [],
      )) ?? []
    );
  },

  async importExternalProfile(input: ProxyImportExternalInput): Promise<ExternalProxyProfile> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.importExternalProfile(input);
    }
    return callBackend<ExternalProxyProfile>('ProxyService.ImportExternalProfile', input, [input]);
  },

  async createManagedProfile(input: CreateManagedProfileInput): Promise<ExternalProxyProfile> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.createManagedProfile(input);
    }
    return callBackend<ExternalProxyProfile>('ProxyService.CreateManagedProfile', input, [input]);
  },

  async updateManagedProfile(input: UpdateManagedProfileInput): Promise<ExternalProxyProfile> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.updateManagedProfile(input);
    }
    return callBackend<ExternalProxyProfile>('ProxyService.UpdateManagedProfile', input, [input]);
  },

  async refreshRemoteProfile(id: string): Promise<ExternalProxyProfile> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.refreshRemoteProfile(id);
    }
    return callBackend<ExternalProxyProfile>('ProxyService.RefreshRemoteProfile', { id }, [id]);
  },

  async getProfileContent(id: string): Promise<string> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.getProfileContent(id);
    }
    return (await callBackend<string | null>('ProxyService.GetProfileContent', { id }, [id])) ?? '';
  },

  async deleteExternalProfile(id: string): Promise<void> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.deleteExternalProfile(id);
    }
    await callBackend('ProxyService.DeleteExternalProfile', { id }, [id]);
  },

  async listSubscriptionProfiles(): Promise<ProxySubscriptionProfileOption[]> {
    if (detectRuntimeMode() === 'standalone') {
      if (standaloneProxyApi.listSubscriptionProfiles) {
        return standaloneProxyApi.listSubscriptionProfiles();
      }
    }
    const profiles = await SubscriptionsApi.listSubscriptionProfiles();
    return profiles.map((p) => ({
      id: p.id,
      name: p.name,
      targetFormat: p.targetFormat,
      routingProfileId: p.routingProfileId,
    }));
  },

  async getSettings(): Promise<LocalProxySettings> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.getSettings();
    }
    const raw = await callBackend<Partial<LocalProxySettingsSchema> | null>(
      'ProxyService.GetSettings',
      {},
      [],
    );
    return normalizeLocalProxySettings(raw);
  },

  async saveSettings(settings: LocalProxySettings): Promise<LocalProxySettings> {
    if (detectRuntimeMode() === 'standalone') {
      const saved = await standaloneProxyApi.saveSettings(settings);
      standalone.settings = {
        ...standalone.settings,
        localProxy: normalizeLocalProxySettings({
          ...standalone.settings.localProxy,
          ...saved,
        }),
      };
      emitStandalone('settings:updated', standalone.settings);
      return saved;
    }
    const saved = await callBackend<Partial<LocalProxySettingsSchema> | null>(
      'ProxyService.SaveSettings',
      settings,
      [settings],
    );
    return normalizeLocalProxySettings(saved);
  },

  async downloadKernel(opts?: {
    version?: string;
    mirrorUrl?: string;
    onProgress?: (progress: KernelDownloadProgress) => void;
  }): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.downloadKernel(opts);
    }
    const version = opts?.version ?? '';
    const mirrorUrl = opts?.mirrorUrl ?? '';
    const unsub = opts?.onProgress
      ? subscribeEvent<KernelDownloadProgress>('proxy:kernel_progress', (progress) => {
          if (progress && typeof progress === 'object') {
            opts.onProgress?.(progress);
          }
        })
      : null;
    try {
      return await callBackend<ProxyRuntimeStatus>(
        'ProxyService.DownloadKernel',
        { version, mirrorUrl },
        [version, mirrorUrl],
      );
    } finally {
      unsub?.();
    }
  },

  async cancelKernelDownload(): Promise<void> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.cancelKernelDownload();
    }
    await callBackend('ProxyService.CancelKernelDownload', {}, []);
  },

  async importLocalKernel(srcPath: string): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.importLocalKernel(srcPath);
    }
    return callBackend<ProxyRuntimeStatus>('ProxyService.ImportLocalKernel', { srcPath }, [
      srcPath,
    ]);
  },

  async clearKernelCache(): Promise<void> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.clearKernelCache();
    }
    await callBackend('ProxyService.ClearKernelCache', {}, []);
  },

  async pickLocalFile(opts?: { title?: string; filters?: string[] }): Promise<string | null> {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.pickLocalFile ? standaloneProxyApi.pickLocalFile(opts) : null;
    }
    const title = opts?.title ?? '';
    const picked = await callBackend<string | null>('ProxyService.PickLocalFile', { title }, [
      title,
    ]);
    return typeof picked === 'string' && picked.trim() ? picked.trim() : null;
  },

  async simulateRoute(input: SimulateRouteInput): Promise<SimulateRouteResult> {
    return SubscriptionsApi.simulateRoute(input);
  },

  subscribeStatus(cb: (status: ProxyRuntimeStatus) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.subscribeStatus ? standaloneProxyApi.subscribeStatus(cb) : () => {};
    }
    return subscribeEvent<ProxyRuntimeStatus>('proxy:status', (payload) => {
      if (payload && typeof payload === 'object') {
        cb(payload);
      }
    });
  },

  subscribeTraffic(cb: (sample: ProxyTrafficSample) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.subscribeTraffic
        ? standaloneProxyApi.subscribeTraffic(cb)
        : () => {};
    }
    return subscribeEvent<ProxyTrafficSample>('proxy:traffic', (payload) => {
      if (payload && typeof payload === 'object') {
        cb(payload);
      }
    });
  },

  subscribeMemory(cb: (sample: ProxyMemorySample) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.subscribeMemory
        ? standaloneProxyApi.subscribeMemory(cb)
        : () => {};
    }
    return subscribeEvent<ProxyMemorySample>('proxy:memory', (payload) => {
      if (payload && typeof payload === 'object') {
        cb({
          memoryBytes: typeof payload.memoryBytes === 'number' ? payload.memoryBytes : 0,
        });
      }
    });
  },

  subscribeConnections(cb: (snapshot: ConnectionsSnapshotDTO) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.subscribeConnections
        ? standaloneProxyApi.subscribeConnections(cb)
        : () => {};
    }
    return subscribeEvent<ConnectionsSnapshotDTO>('proxy:connections', (payload) => {
      if (payload && typeof payload === 'object') {
        cb(normalizeConnectionsSnapshot(payload));
      }
    });
  },

  subscribeLogs(cb: (entry: ProxyLogEntry) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.subscribeLogs ? standaloneProxyApi.subscribeLogs(cb) : () => {};
    }
    return subscribeEvent<ProxyLogEntry>('proxy:log', (payload) => {
      if (payload && typeof payload === 'object') {
        cb(payload);
      }
    });
  },

  subscribeKernelProgress(cb: (progress: KernelDownloadProgress) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return standaloneProxyApi.subscribeKernelProgress
        ? standaloneProxyApi.subscribeKernelProgress(cb)
        : () => {};
    }
    return subscribeEvent<KernelDownloadProgress>('proxy:kernel_progress', (payload) => {
      if (payload && typeof payload === 'object') {
        cb(payload);
      }
    });
  },
};
