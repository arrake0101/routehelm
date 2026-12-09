import {
  normalizeCFPanelServerDTO,
  normalizeCFSMThemeState,
  normalizeCloudflareTokenTemplate,
  normalizeHostTelemetryFrame,
  normalizeLocalPanelInfo,
  normalizeMonitorSnapshot,
  normalizeProbeHubStatus,
  normalizeSetLocalCFSMThemeResult,
  normalizeVerifyCloudflareTokenResult,
  type AdoptPanelServerRequest,
  type AdoptPanelServerResult,
  type ApplyCFSMThemeRequest,
  type ApplyCFSMThemeResult,
  type CFPanelServerDTO,
  type CFSMThemeState,
  type ClearDeployCFTokenResult,
  type CloudflareTokenTemplate,
  type ConnectCFServerMonitorRequest,
  type ConnectCFServerMonitorResult,
  type DeployCFServerMonitorRequest,
  type DeployCFServerMonitorResult,
  type DeployHostHubRequest,
  type DeployHostHubResult,
  type DeployProbeToHostsRequest,
  type DeployProbeToHostsResult,
  type HostTelemetryFrame,
  type LocalPanelInfoDTO,
  type MonitorSnapshotDTO,
  type PreviewCFSMThemeResult,
  type ProbeHubSettings,
  type ProbeHubStatus,
  type RotateHubTokensResult,
  type SetLocalCFSMThemeRequest,
  type SetLocalCFSMThemeResult,
  type TestHubConnectionResult,
  type VerifyCloudflareTokenResult,
} from '../probe-types';
import { setHostsSnapshot } from '../runtime-stores';
import type {
  ActiveSessionInfo,
  AddHostInput,
  AddHostResult,
  HostLogRecord,
  HostRecord,
  PhysicalDirectResult,
  PhysicalNICInfo,
  ProbeSnapshot,
  SshSessionSnapshot,
  UpdateHostInput,
} from './types';
import {
  callBackend,
  detectRuntimeMode,
  emitStandalone,
  getHttpApiBase,
  getHttpBridgeToken,
  loadStandaloneRuntime,
} from './shared';

const loadHostStandalone = () => import('../standalone/host-standalone');

export const HostsApi = {
  async list(): Promise<HostRecord[]> {
    const list =
      detectRuntimeMode() !== 'standalone'
        ? ((await callBackend<HostRecord[] | null>('HostService.ListHosts', {}, [])) ?? [])
        : await (await loadHostStandalone()).standaloneHostsApi.list();
    setHostsSnapshot(list);
    return list;
  },

  async get(id: string): Promise<HostRecord> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<HostRecord>('HostService.GetHost', { id }, [id]);
    }
    return (await loadHostStandalone()).standaloneHostsApi.get(id);
  },

  async create(input: AddHostInput): Promise<AddHostResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AddHostResult>('HostService.AddHost', input, [input]);
    }
    return (await loadHostStandalone()).standaloneHostsApi.create(input);
  },

  async update(input: UpdateHostInput): Promise<HostRecord> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<HostRecord>('HostService.UpdateHost', input, [input]);
    }
    return (await loadHostStandalone()).standaloneHostsApi.update(input);
  },

  async resetHostKey(id: string): Promise<HostRecord> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<HostRecord>('HostService.ResetHostKey', { id }, [id]);
    }
    return (await loadHostStandalone()).standaloneHostsApi.resetHostKey(id);
  },

  async delete(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('HostService.DeleteHost', { id }, [id]);
      return;
    }
    return (await loadHostStandalone()).standaloneHostsApi.delete(id);
  },

  async setHostMutedAutoTags(hostId: string, mutedDims: string[]): Promise<HostRecord> {
    const cleanMuted = Array.from(
      new Set(
        (mutedDims ?? [])
          .map((d) => String(d).trim())
          .filter(Boolean),
      ),
    );
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<HostRecord>(
        'HostService.SetHostMutedAutoTags',
        { hostId, mutedDims: cleanMuted },
        [hostId, cleanMuted],
      );
    }
    return (await loadHostStandalone()).standaloneHostsApi.setHostMutedAutoTags(hostId, cleanMuted);
  },

  async probe(id: string): Promise<ProbeSnapshot> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ProbeSnapshot>('HostService.ProbeHost', { id }, [id]);
    }
    return (await loadHostStandalone()).standaloneHostsApi.probe(id);
  },

  async listPhysicalNICs(): Promise<PhysicalNICInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<PhysicalNICInfo[] | null>('HostService.ListPhysicalNICs', {}, [])) ?? []
      );
    }
    return (await loadHostStandalone()).standaloneHostsApi.listPhysicalNICs();
  },

  async probePhysicalDirect(hostId: string, preferredNic = ''): Promise<PhysicalDirectResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<PhysicalDirectResult>(
        'HostService.ProbePhysicalDirect',
        { hostId, preferredNic },
        [hostId, preferredNic],
      );
    }
    return (await loadHostStandalone()).standaloneHostsApi.probePhysicalDirect(hostId, preferredNic);
  },

  async runReadOnlyAudit(hostId: string, preferredNic = ''): Promise<ProbeSnapshot> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ProbeSnapshot>(
        'HostService.RunReadOnlyAudit',
        { hostId, preferredNic },
        [hostId, preferredNic],
      );
    }
    return (await loadHostStandalone()).standaloneHostsApi.runReadOnlyAudit(hostId, preferredNic);
  },

  async listLogs(hostId: string, limit = 100): Promise<HostLogRecord[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<HostLogRecord[] | null>(
          'HostService.ListHostLogs',
          { hostId, limit },
          [hostId, limit],
        )) ?? []
      );
    }
    return (await loadHostStandalone()).standaloneHostsApi.listLogs(hostId, limit);
  },
};

export const SshApi = {
  async openOrAttach(hostId: string, cols = 100, rows = 30): Promise<SshSessionSnapshot> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SshSessionSnapshot>(
        'SSHService.OpenOrAttachPTY',
        { hostId, cols, rows },
        [hostId, cols, rows],
      );
    }
    return (await loadHostStandalone()).standaloneSshApi.openOrAttach(hostId, cols, rows);
  },

  async sendInput(sessionId: string, data: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SSHService.SendInput', { sessionId, data }, [sessionId, data]);
      return;
    }
    return (await loadHostStandalone()).standaloneSshApi.sendInput(sessionId, data);
  },

  async resize(sessionId: string, cols: number, rows: number): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SSHService.ResizePTY', { sessionId, cols, rows }, [sessionId, cols, rows]);
      return;
    }
    return (await loadHostStandalone()).standaloneSshApi.resize(sessionId, cols, rows);
  },

  async closeSession(sessionId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SSHService.CloseSession', { sessionId }, [sessionId]);
      return;
    }
    return (await loadHostStandalone()).standaloneSshApi.closeSession(sessionId);
  },

  async listActiveSessions(): Promise<ActiveSessionInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<ActiveSessionInfo[] | null>('SSHService.ListActiveSessions', {}, [])) ?? [];
    }
    return (await loadHostStandalone()).standaloneSshApi.listActiveSessions();
  },

  async prepareAgentDiagnostic(hostId: string, excerpt: string): Promise<string> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('SSHService.PrepareAgentDiagnostic', { hostId, excerpt }, [hostId, excerpt]);
    }
    return (await loadHostStandalone()).standaloneSshApi.prepareAgentDiagnostic(excerpt);
  },

  openWebSocket(sessionId: string): WebSocket | null {
    if (detectRuntimeMode() !== 'http' || typeof WebSocket === 'undefined') return null;
    const base = getHttpApiBase() || window.location.origin;
    const token = getHttpBridgeToken();
    const qs = token ? `scrollback=1&token=${encodeURIComponent(token)}` : 'scrollback=1';
    const wsUrl = `${base.replace(/^http/i, 'ws')}/api/ws/ssh/${encodeURIComponent(sessionId)}?${qs}`;
    return new WebSocket(wsUrl);
  },
};

export const ProbeApi = {
  async getMonitorSnapshot(): Promise<MonitorSnapshotDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeMonitorSnapshot(
        await callBackend<MonitorSnapshotDTO>('ProbeService.GetMonitorSnapshot', {}, []),
      );
    }
    const rt = await import('../probe-standalone');
    return rt.standaloneGetMonitorSnapshot();
  },

  async refreshMonitor(): Promise<MonitorSnapshotDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeMonitorSnapshot(
        await callBackend<MonitorSnapshotDTO>('ProbeService.RefreshMonitor', {}, []),
      );
    }
    const rt = await import('../probe-standalone');
    return rt.standaloneRefreshMonitor();
  },

  async getHubStatus(): Promise<ProbeHubStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeProbeHubStatus(
        await callBackend<ProbeHubStatus>('ProbeService.GetHubStatus', {}, []),
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneGetHubStatus();
  },

  async getAllTelemetry(): Promise<HostTelemetryFrame[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<HostTelemetryFrame[] | null>('ProbeService.GetAllTelemetry', {}, [])) ??
        [];
      return list.map(normalizeHostTelemetryFrame);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneGetAllTelemetry();
  },

  async getHostTelemetry(hostId: string): Promise<HostTelemetryFrame | null> {
    if (detectRuntimeMode() !== 'standalone') {
      const frame = await callBackend<HostTelemetryFrame | null>(
        'ProbeService.GetHostTelemetry',
        { hostId },
        [hostId],
      );
      return frame ? normalizeHostTelemetryFrame(frame) : null;
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneGetHostTelemetry(hostId);
  },

  async saveHubConfig(cfg: ProbeHubSettings): Promise<ProbeHubSettings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ProbeHubSettings>('ProbeService.SaveHubConfig', cfg, [cfg]);
    }
    return (await loadHostStandalone()).standaloneProbeSettingsSync.saveHubConfig(cfg);
  },

  async deployHostHub(req: DeployHostHubRequest): Promise<DeployHostHubResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<DeployHostHubResult>('ProbeService.DeployHostHub', req, [req]);
      return {
        ...res,
        ...(res.status ? { status: normalizeProbeHubStatus(res.status) } : {}),
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneDeployHostHub(req);
    emitStandalone('probe:telemetry', {
      status: rt.standaloneGetHubStatus(),
      frames: rt.standaloneGetAllTelemetry(),
      eventType: 'status_change',
    });
    return res;
  },

  async testHubConnection(): Promise<TestHubConnectionResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<TestHubConnectionResult>('ProbeService.TestHubConnection', {}, []);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneTestHubConnection();
  },

  async reconnectHub(): Promise<ProbeHubStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeProbeHubStatus(
        await callBackend<ProbeHubStatus>('ProbeService.ReconnectHub', {}, []),
      );
    }
    const rt = await loadStandaloneRuntime();
    const status = rt.standaloneReconnectHub();
    emitStandalone('probe:telemetry', {
      status,
      frames: rt.standaloneGetAllTelemetry(),
      eventType: 'status_change',
    });
    return status;
  },

  async rotateHubTokens(confirm: boolean): Promise<RotateHubTokensResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<RotateHubTokensResult>(
        'ProbeService.RotateHubTokens',
        { confirm },
        [confirm],
      );
      return {
        ...res,
        ...(res.status ? { status: normalizeProbeHubStatus(res.status) } : {}),
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneRotateHubTokens(confirm);
    emitStandalone('probe:telemetry', {
      status: rt.standaloneGetHubStatus(),
      frames: rt.standaloneGetAllTelemetry(),
      eventType: 'status_change',
    });
    return res;
  },

  async deployProbeToHosts(req: DeployProbeToHostsRequest): Promise<DeployProbeToHostsResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<DeployProbeToHostsResult>(
        'ProbeService.DeployProbeToHosts',
        req,
        [req],
      );
      return {
        ...res,
        results: Array.isArray(res.results) ? res.results : [],
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneDeployProbeToHosts(req);
    emitStandalone('probe:telemetry', {
      status: rt.standaloneGetHubStatus(),
      frames: rt.standaloneGetAllTelemetry(),
      eventType: 'telemetry_delta',
    });
    return res;
  },

  async getCloudflareTokenTemplate(
    includeCustomDomain = false,
  ): Promise<CloudflareTokenTemplate> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeCloudflareTokenTemplate(
        await callBackend<CloudflareTokenTemplate>(
          'ProbeService.GetCloudflareTokenTemplate',
          { includeCustomDomain },
          [includeCustomDomain],
        ),
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneGetCloudflareTokenTemplate(includeCustomDomain);
  },

  async verifyCloudflareToken(apiToken: string): Promise<VerifyCloudflareTokenResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeVerifyCloudflareTokenResult(
        await callBackend<VerifyCloudflareTokenResult>(
          'ProbeService.VerifyCloudflareToken',
          { apiToken },
          [apiToken],
        ),
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneVerifyCloudflareToken(apiToken);
  },

  async deployCFServerMonitor(
    req: DeployCFServerMonitorRequest,
  ): Promise<DeployCFServerMonitorResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<DeployCFServerMonitorResult>(
        'ProbeService.DeployCFServerMonitor',
        req,
        [req],
      );
      return {
        ...res,
        ...(res.status ? { status: normalizeProbeHubStatus(res.status) } : {}),
      };
    }
    return (await loadHostStandalone()).standaloneProbeSettingsSync.deployCFServerMonitor(req);
  },

  async connectCFServerMonitor(
    req: ConnectCFServerMonitorRequest,
  ): Promise<ConnectCFServerMonitorResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<ConnectCFServerMonitorResult>(
        'ProbeService.ConnectCFServerMonitor',
        req,
        [req],
      );
      return {
        ...res,
        ...(res.status ? { status: normalizeProbeHubStatus(res.status) } : {}),
      };
    }
    return (await loadHostStandalone()).standaloneProbeSettingsSync.connectCFServerMonitor(req);
  },

  async clearDeployCFToken(): Promise<ClearDeployCFTokenResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ClearDeployCFTokenResult>('ProbeService.ClearDeployCFToken', {}, []);
    }
    return (await loadHostStandalone()).standaloneProbeSettingsSync.clearDeployCFToken();
  },

  async listPanelServers(): Promise<CFPanelServerDTO[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<CFPanelServerDTO[] | null>('ProbeService.ListPanelServers', {}, [])) ??
        [];
      return list.map(normalizeCFPanelServerDTO);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListPanelServers();
  },

  async listCFSMThemes(): Promise<CFSMThemeState> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeCFSMThemeState(
        await callBackend<CFSMThemeState>('ProbeService.ListCFSMThemes', {}, []),
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListCFSMThemes();
  },

  async applyCFSMTheme(req: ApplyCFSMThemeRequest): Promise<ApplyCFSMThemeResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ApplyCFSMThemeResult>('ProbeService.ApplyCFSMTheme', req, [req]);
    }
    return (await loadHostStandalone()).standaloneProbeSettingsSync.applyCFSMTheme(req);
  },

  async previewCFSMTheme(themeUrl: string): Promise<PreviewCFSMThemeResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<PreviewCFSMThemeResult>(
        'ProbeService.PreviewCFSMTheme',
        { themeUrl },
        [themeUrl],
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standalonePreviewCFSMTheme(themeUrl);
  },

  async getLocalPanelInfo(): Promise<LocalPanelInfoDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeLocalPanelInfo(
        await callBackend<LocalPanelInfoDTO>('ProbeService.GetLocalPanelInfo', {}, []),
      );
    }
    const rt = await import('../probe-standalone');
    return rt.standaloneGetLocalPanelInfo();
  },

  async setLocalCFSMTheme(req: SetLocalCFSMThemeRequest): Promise<SetLocalCFSMThemeResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeSetLocalCFSMThemeResult(
        await callBackend<SetLocalCFSMThemeResult>('ProbeService.SetLocalCFSMTheme', req, [req]),
      );
    }
    return (await loadHostStandalone()).standaloneProbeSettingsSync.setLocalCFSMTheme(req);
  },

  async adoptPanelServer(req: AdoptPanelServerRequest): Promise<AdoptPanelServerResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AdoptPanelServerResult>('ProbeService.AdoptPanelServer', req, [req]);
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneAdoptPanelServer(req);
    emitStandalone('probe:telemetry', {
      status: rt.standaloneGetHubStatus(),
      frames: rt.standaloneGetAllTelemetry(),
      eventType: 'status_change',
    });
    return res;
  },
};
