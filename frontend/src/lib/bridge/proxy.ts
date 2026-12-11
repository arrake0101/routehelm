import { normalizeLocalProxySettings, type LocalProxySettingsSchema } from '../settings-schema';
import {
  getProxyErrorCode,
  type ConnectionsSnapshotDTO,
  type ConnectivityCheckResult,
  type ConnectivityCheckTarget,
  type CoreServiceStatus,
  type CreateManagedProfileInput,
  type ExternalProxyProfile,
  type KernelDownloadProgress,
  type LocalProxySettings,
  type ProxyApiBridge,
  type ProxyGroupDTO,
  type ProxyImportExternalInput,
  type ProxyLogEntry,
  type ProxyLogLevel,
  type ProxyMemorySample,
  type ProxyMode,
  type ProxyRuleDTO,
  type ProxyRuntimeStatus,
  type ProxySourceKind,
  type ProxyStartInput,
  type ProxySubscriptionProfileOption,
  type ProxyTrafficSample,
  type STUNCheckResult,
  type UpdateManagedProfileInput,
} from '../proxy-types';
import type { SimulateRouteInput, SimulateRouteResult } from '../subscription-types';
import { detectRuntimeMode, callBackend, loadStandaloneBridgeState, emitStandalone, subscribeEvent } from './shared';

type ProxyStandaloneModule = typeof import('../proxy-standalone');

let proxyStandaloneMod: ProxyStandaloneModule | null = null;
let proxyStandalonePromise: Promise<ProxyStandaloneModule> | null = null;

export function loadProxyStandalone(): Promise<ProxyStandaloneModule> {
  if (proxyStandaloneMod) return Promise.resolve(proxyStandaloneMod);
  if (!proxyStandalonePromise) {
    proxyStandalonePromise = import('../proxy-standalone').then((mod) => {
      proxyStandaloneMod = mod;
      return mod;
    });
  }
  return proxyStandalonePromise;
}

function subscribeStandaloneProxy<T>(
  pick: (api: ProxyApiBridge) => ((cb: (payload: T) => void) => () => void) | undefined,
  cb: (payload: T) => void,
): () => void {
  if (proxyStandaloneMod) {
    const sub = pick(proxyStandaloneMod.standaloneProxyApi);
    return sub ? sub(cb) : () => {};
  }
  let cancelled = false;
  let unsub = () => {};
  void loadProxyStandalone().then((mod) => {
    if (cancelled) return;
    const sub = pick(mod.standaloneProxyApi);
    if (sub) unsub = sub(cb);
  });
  return () => {
    cancelled = true;
    unsub();
  };
}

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

function annotateProxyError(rawErr: unknown): Error & { code?: string } {
  const err =
    rawErr instanceof Error
      ? (rawErr as Error & { code?: string })
      : (new Error(String(rawErr)) as Error & { code?: string });
  if (!err.code) {
    const inferred = getProxyErrorCode(err);
    if (inferred) {
      err.code = inferred;
    }
  }
  return err;
}

async function callProxyBackend<T>(
  serviceMethod: string,
  httpPayload?: unknown,
  wailsArgs: unknown[] = [],
): Promise<T> {
  try {
    return await callBackend<T>(serviceMethod, httpPayload, wailsArgs);
  } catch (err) {
    throw annotateProxyError(err);
  }
}

export const ProxyApi: ProxyApiBridge = {
  async getStatus(): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.getStatus();
    }
    return callBackend<ProxyRuntimeStatus>('ProxyService.GetStatus', {}, []);
  },

  async start(input?: ProxyStartInput): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.start(input);
    }
    const payload = input ?? {};
    return callProxyBackend<ProxyRuntimeStatus>('ProxyService.Start', payload, [payload]);
  },

  async stop(): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.stop();
    }
    return callBackend<ProxyRuntimeStatus>('ProxyService.Stop', {}, []);
  },

  async reload(): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.reload();
    }
    return callBackend<ProxyRuntimeStatus>('ProxyService.Reload', {}, []);
  },

  async setMode(mode: ProxyMode): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.setMode(mode);
    }
    return callBackend<ProxyRuntimeStatus>('ProxyService.SetMode', { mode }, [mode]);
  },

  async setSystemProxy(enabled: boolean): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.setSystemProxy(enabled);
    }
    return callProxyBackend<ProxyRuntimeStatus>('ProxyService.SetSystemProxy', { enabled }, [
      enabled,
    ]);
  },

  async setTunMode(enabled: boolean): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.setTunMode(enabled);
    }
    return callProxyBackend<ProxyRuntimeStatus>('ProxyService.SetTunMode', { enabled }, [enabled]);
  },

  async getCoreServiceStatus(): Promise<CoreServiceStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.getCoreServiceStatus();
    }
    return callProxyBackend<CoreServiceStatus>('ProxyService.GetCoreServiceStatus', {}, []);
  },

  async installCoreService(): Promise<CoreServiceStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.installCoreService();
    }
    return callProxyBackend<CoreServiceStatus>('ProxyService.InstallCoreService', {}, []);
  },

  async uninstallCoreService(): Promise<CoreServiceStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.uninstallCoreService();
    }
    return callProxyBackend<CoreServiceStatus>('ProxyService.UninstallCoreService', {}, []);
  },

  async restartCoreService(): Promise<CoreServiceStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.restartCoreService();
    }
    return callProxyBackend<CoreServiceStatus>('ProxyService.RestartCoreService', {}, []);
  },

  async warmupRuleSetCache(): Promise<number> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.warmupRuleSetCache();
    }
    const count = await callProxyBackend<number | null>('ProxyService.WarmupRuleSetCache', {}, []);
    return typeof count === 'number' && Number.isFinite(count) ? count : 0;
  },

  async selectProfile(
    sourceKind: ProxySourceKind,
    profileId: string,
  ): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.getGroups();
    }
    const list =
      (await callBackend<ProxyGroupDTO[] | null>('ProxyService.GetGroups', {}, [])) ?? [];
    return list.map(normalizeProxyGroup);
  },

  async selectGroupNode(group: string, node: string): Promise<ProxyGroupDTO[]> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.closeConnection(id);
    }
    await callBackend('ProxyService.CloseConnection', { id }, [id]);
  },

  async closeAllConnections(): Promise<void> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.closeAllConnections();
    }
    await callBackend('ProxyService.CloseAllConnections', {}, []);
  },

  async getRules(): Promise<ProxyRuleDTO[]> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.getRules();
    }
    return (await callBackend<ProxyRuleDTO[] | null>('ProxyService.GetRules', {}, [])) ?? [];
  },

  async getLogs(level?: ProxyLogLevel): Promise<ProxyLogEntry[]> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.clearLogs();
    }
    await callBackend('ProxyService.ClearLogs', {}, []);
  },

  async runConnectivityChecks(
    targets?: ConnectivityCheckTarget[],
  ): Promise<ConnectivityCheckResult[]> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.runStunTest(server);
    }
    const target = server ?? '';
    return callBackend<STUNCheckResult>('ProxyService.RunSTUNTest', { server: target }, [target]);
  },

  async listExternalProfiles(): Promise<ExternalProxyProfile[]> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.importExternalProfile(input);
    }
    return callBackend<ExternalProxyProfile>('ProxyService.ImportExternalProfile', input, [input]);
  },

  async createManagedProfile(input: CreateManagedProfileInput): Promise<ExternalProxyProfile> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.createManagedProfile(input);
    }
    return callBackend<ExternalProxyProfile>('ProxyService.CreateManagedProfile', input, [input]);
  },

  async updateManagedProfile(input: UpdateManagedProfileInput): Promise<ExternalProxyProfile> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.updateManagedProfile(input);
    }
    return callBackend<ExternalProxyProfile>('ProxyService.UpdateManagedProfile', input, [input]);
  },

  async refreshRemoteProfile(id: string): Promise<ExternalProxyProfile> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.refreshRemoteProfile(id);
    }
    return callBackend<ExternalProxyProfile>('ProxyService.RefreshRemoteProfile', { id }, [id]);
  },

  async getProfileContent(id: string): Promise<string> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.getProfileContent(id);
    }
    return (await callBackend<string | null>('ProxyService.GetProfileContent', { id }, [id])) ?? '';
  },

  async deleteExternalProfile(id: string): Promise<void> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.deleteExternalProfile(id);
    }
    await callBackend('ProxyService.DeleteExternalProfile', { id }, [id]);
  },

  async listSubscriptionProfiles(): Promise<ProxySubscriptionProfileOption[]> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      if (standaloneProxyApi.listSubscriptionProfiles) {
        return standaloneProxyApi.listSubscriptionProfiles();
      }
    }
    const { SubscriptionsApi } = await import('./subscription');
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
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const [{ standaloneProxyApi }, { standalone }] = await Promise.all([
        loadProxyStandalone(),
        loadStandaloneBridgeState(),
      ]);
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
      const { standaloneProxyApi } = await loadProxyStandalone();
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
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.cancelKernelDownload();
    }
    await callBackend('ProxyService.CancelKernelDownload', {}, []);
  },

  async importLocalKernel(srcPath: string): Promise<ProxyRuntimeStatus> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.importLocalKernel(srcPath);
    }
    return callBackend<ProxyRuntimeStatus>('ProxyService.ImportLocalKernel', { srcPath }, [
      srcPath,
    ]);
  },

  async clearKernelCache(): Promise<void> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.clearKernelCache();
    }
    await callBackend('ProxyService.ClearKernelCache', {}, []);
  },

  async pickLocalFile(opts?: { title?: string; filters?: string[] }): Promise<string | null> {
    if (detectRuntimeMode() === 'standalone') {
      const { standaloneProxyApi } = await loadProxyStandalone();
      return standaloneProxyApi.pickLocalFile ? standaloneProxyApi.pickLocalFile(opts) : null;
    }
    const title = opts?.title ?? '';
    const picked = await callBackend<string | null>('ProxyService.PickLocalFile', { title }, [
      title,
    ]);
    return typeof picked === 'string' && picked.trim() ? picked.trim() : null;
  },

  async simulateRoute(input: SimulateRouteInput): Promise<SimulateRouteResult> {
    const { SubscriptionsApi } = await import('./subscription');
    return SubscriptionsApi.simulateRoute(input);
  },

  subscribeStatus(cb: (status: ProxyRuntimeStatus) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return subscribeStandaloneProxy((api) => api.subscribeStatus, cb);
    }
    return subscribeEvent<ProxyRuntimeStatus>('proxy:status', (payload) => {
      if (payload && typeof payload === 'object') {
        cb(payload);
      }
    });
  },

  subscribeTraffic(cb: (sample: ProxyTrafficSample) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return subscribeStandaloneProxy((api) => api.subscribeTraffic, cb);
    }
    return subscribeEvent<ProxyTrafficSample>('proxy:traffic', (payload) => {
      if (payload && typeof payload === 'object') {
        cb(payload);
      }
    });
  },

  subscribeMemory(cb: (sample: ProxyMemorySample) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return subscribeStandaloneProxy((api) => api.subscribeMemory, cb);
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
      return subscribeStandaloneProxy((api) => api.subscribeConnections, cb);
    }
    return subscribeEvent<ConnectionsSnapshotDTO>('proxy:connections', (payload) => {
      if (payload && typeof payload === 'object') {
        cb(normalizeConnectionsSnapshot(payload));
      }
    });
  },

  subscribeLogs(cb: (entry: ProxyLogEntry) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return subscribeStandaloneProxy((api) => api.subscribeLogs, cb);
    }
    return subscribeEvent<ProxyLogEntry>('proxy:log', (payload) => {
      if (payload && typeof payload === 'object') {
        cb(payload);
      }
    });
  },

  subscribeKernelProgress(cb: (progress: KernelDownloadProgress) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return subscribeStandaloneProxy((api) => api.subscribeKernelProgress, cb);
    }
    return subscribeEvent<KernelDownloadProgress>('proxy:kernel_progress', (payload) => {
      if (payload && typeof payload === 'object') {
        cb(payload);
      }
    });
  },
};
