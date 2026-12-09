import {
  DEFAULT_CONNECTIVITY_TARGETS,
  DEFAULT_LOCAL_PROXY_SETTINGS,
  type ConnectionsSnapshotDTO,
  type ConnectivityCheckResult,
  type ConnectivityCheckTarget,
  type CoreServiceStatus,
  type CreateManagedProfileInput,
  type ExternalProxyProfile,
  type KernelDownloadProgress,
  type LocalProxySettings,
  type ProxyApiBridge,
  type ProxyConnectionDTO,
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
} from './proxy-types';
import type { SimulateRouteInput, SimulateRouteResult } from './subscription-types';

const LOG_LEVEL_RANK: Record<string, number> = {
  trace: 0,
  debug: 1,
  info: 2,
  warn: 3,
  error: 4,
};

export interface StandaloneProxySeed {
  status?: Partial<ProxyRuntimeStatus>;
  settings?: Partial<LocalProxySettings>;
  coreService?: Partial<CoreServiceStatus>;
  groups?: ProxyGroupDTO[];
  connections?: ConnectionsSnapshotDTO;
  rules?: ProxyRuleDTO[];
  logs?: ProxyLogEntry[];
  externalProfiles?: ExternalProxyProfile[];
  subscriptionProfiles?: ProxySubscriptionProfileOption[];
}

function deepClone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

function deterministicHash(seed: string): number {
  let h = 2166136261;
  for (let i = 0; i < seed.length; i += 1) {
    h ^= seed.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  return h;
}

function defaultSubscriptionProfiles(): ProxySubscriptionProfileOption[] {
  return [
    {
      id: 'sp_desktop_claude',
      name: 'claude (Desktop Primary · 14 Nodes)',
      targetFormat: 'singbox_desktop',
      routingProfileId: 'rp_official_tiered',
      nodeCount: 14,
    },
    {
      id: 'sp_strict_selfhosted',
      name: 'strict-selfhosted (Clean IP Pool · 6 Nodes)',
      targetFormat: 'singbox_desktop',
      routingProfileId: 'rp_official_tiered',
      nodeCount: 6,
    },
  ];
}

function defaultExternalProfiles(): ExternalProxyProfile[] {
  return [
    {
      id: 'ext_office_lab',
      name: 'office-singbox.jsonc',
      type: 'local',
      path: 'C:/Users/RouteHelm/profiles/office-singbox.jsonc',
      updatedAt: '2026-12-03T18:20:00Z',
    },
  ];
}

function defaultGroups(): ProxyGroupDTO[] {
  return [
    {
      name: 'Strict',
      type: 'Selector',
      now: 'JP-Tokyo-01',
      all: ['JP-Tokyo-01', 'US-West-Chain'],
      nodes: [
        {
          name: 'JP-Tokyo-01',
          type: 'VLESS / Reality',
          delayMs: 36,
          selfHosted: true,
          hostId: 'host-jp-tokyo-01',
          probeOnline: true,
          quotaPct: 24.5,
        },
        {
          name: 'US-West-Chain',
          type: 'AnyTLS / Detour',
          delayMs: 138,
          selfHosted: true,
          hostId: 'host-us-west-02',
          probeOnline: true,
          quotaPct: 41.2,
        },
      ],
    },
    {
      name: 'Quality',
      type: 'Selector',
      now: 'SG-BGP-02',
      all: ['SG-BGP-02', 'TW-Hinet-01'],
      nodes: [
        {
          name: 'SG-BGP-02',
          type: 'AnyTLS',
          delayMs: 52,
          selfHosted: true,
          hostId: 'host-sg-bgp-02',
          probeOnline: true,
          quotaPct: 18.0,
        },
        {
          name: 'TW-Hinet-01',
          type: 'Trojan',
          delayMs: 44,
          selfHosted: false,
        },
      ],
    },
    {
      name: 'Proxy',
      type: 'Selector',
      now: 'HK-Edge-01',
      all: ['HK-Edge-01', 'US-Bandwidth-01'],
      nodes: [
        {
          name: 'HK-Edge-01',
          type: 'Hysteria2',
          delayMs: 21,
          selfHosted: false,
        },
        {
          name: 'US-Bandwidth-01',
          type: 'VLESS',
          delayMs: 142,
          selfHosted: false,
        },
      ],
    },
  ];
}

function defaultConnections(): ConnectionsSnapshotDTO {
  return {
    uploadTotal: 28.8 * 1024 * 1024 * 1024,
    downloadTotal: 6.0 * 1024 * 1024 * 1024,
    active: [
      {
        id: 'conn-1',
        host: 'api.anthropic.com',
        destinationIp: '160.79.104.10',
        destinationPort: '443',
        network: 'tcp',
        type: 'HTTPS',
        inbound: 'mixed-in',
        inboundType: 'mixed',
        outbound: 'JP-Tokyo-01',
        source: '127.0.0.1:52104',
        process: 'Code.exe',
        processPath: 'C:/Program Files/Microsoft VS Code/Code.exe',
        rule: 'RuleSet',
        rulePayload: 'geosite-anthropic',
        chains: ['Strict', 'JP-Tokyo-01'],
        uploadBytes: 420 * 1024,
        downloadBytes: 2.4 * 1024 * 1024,
        upRateBps: 18 * 1024,
        downRateBps: 420 * 1024,
        start: '2026-12-04T06:10:11Z',
        closed: false,
      },
      {
        id: 'conn-2',
        host: '198.51.100.24',
        destinationIp: '198.51.100.24',
        destinationPort: '22',
        network: 'tcp',
        type: 'SSH',
        inbound: 'mixed-in',
        inboundType: 'mixed',
        outbound: 'Direct',
        source: '127.0.0.1:52088',
        process: 'routehelm.exe',
        processPath: 'C:/Program Files/RouteHelm/routehelm.exe',
        rule: 'IPCIDR',
        rulePayload: '198.51.100.24/32 (SSH Guard)',
        chains: ['Direct'],
        uploadBytes: 180 * 1024,
        downloadBytes: 630 * 1024,
        upRateBps: 4 * 1024,
        downRateBps: 12 * 1024,
        start: '2026-12-04T06:10:06Z',
        closed: false,
      },
      {
        id: 'conn-3',
        host: 'github.com',
        destinationIp: '140.82.114.4',
        destinationPort: '443',
        network: 'tcp',
        type: 'HTTPS',
        inbound: 'mixed-in',
        inboundType: 'mixed',
        outbound: 'US-Bandwidth-01',
        source: '127.0.0.1:52190',
        process: 'git.exe',
        processPath: 'C:/Program Files/Git/cmd/git.exe',
        rule: 'RuleSet',
        rulePayload: 'geosite-github',
        chains: ['Proxy', 'US-Bandwidth-01'],
        uploadBytes: 1.1 * 1024 * 1024,
        downloadBytes: 48.2 * 1024 * 1024,
        upRateBps: 62 * 1024,
        downRateBps: 3.2 * 1024 * 1024,
        start: '2026-12-04T06:11:20Z',
        closed: false,
      },
    ],
    closed: [
      {
        id: 'conn-closed-1',
        host: 'api.openai.com',
        destinationIp: '104.18.7.192',
        destinationPort: '443',
        network: 'tcp',
        type: 'HTTPS',
        inbound: 'mixed-in',
        inboundType: 'mixed',
        outbound: 'SG-BGP-02',
        source: '127.0.0.1:51812',
        process: 'node.exe',
        processPath: 'C:/Program Files/nodejs/node.exe',
        rule: 'RuleSet',
        rulePayload: 'geosite-openai',
        chains: ['Quality', 'SG-BGP-02'],
        uploadBytes: 64 * 1024,
        downloadBytes: 512 * 1024,
        start: '2026-12-04T05:55:02Z',
        closedAt: '2026-12-04T05:56:40Z',
        closed: true,
      },
    ],
  };
}

function defaultRules(): ProxyRuleDTO[] {
  return [
    {
      index: 0,
      type: 'IPCIDR',
      payload: '198.51.100.24/32, 203.0.113.10/32 (+4 managed VPS)',
      proxy: 'Direct',
      antiLoop: true,
    },
    {
      index: 1,
      type: 'Domain',
      payload: 'probe.routehelm.internal',
      proxy: 'Direct',
      antiLoop: true,
    },
    {
      index: 2,
      type: 'IPPrivate',
      payload: '127.0.0.0/8, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16',
      proxy: 'Direct',
      antiLoop: true,
    },
    {
      index: 3,
      type: 'DomainSuffix',
      payload: 'anthropic.com, claude.ai',
      proxy: 'Strict',
      antiLoop: false,
    },
    {
      index: 4,
      type: 'RuleSet',
      payload: 'geosite-openai, geosite-google-gemini',
      proxy: 'Quality',
      antiLoop: false,
    },
    {
      index: 5,
      type: 'RuleSet',
      payload: 'geosite-github, geosite-docker',
      proxy: 'Proxy',
      antiLoop: false,
    },
    {
      index: 6,
      type: 'RuleSet',
      payload: 'geosite-cn, geoip-cn',
      proxy: 'Direct',
      antiLoop: false,
    },
    {
      index: 7,
      type: 'Final',
      payload: 'MATCH',
      proxy: 'Proxy',
      antiLoop: false,
    },
  ];
}

function defaultLogs(): ProxyLogEntry[] {
  return [
    {
      timestamp: '+0800 2026-12-04 06:10:02',
      level: 'info',
      payload: 'sing-box started (1.14.3) [pid=18420 job=active]',
    },
    {
      timestamp: '+0800 2026-12-04 06:10:02',
      level: 'info',
      payload: 'inbound/mixed[mixed-in]: tcp server started at 127.0.0.1:7897',
    },
    {
      timestamp: '+0800 2026-12-04 06:10:06',
      level: 'info',
      payload: 'router: matched anti_loop_host 198.51.100.24 => Direct',
    },
    {
      timestamp: '+0800 2026-12-04 06:10:11',
      level: 'info',
      payload: 'outbound/vless[JP-Tokyo-01]: outbound connection to api.anthropic.com:443',
    },
    {
      timestamp: '+0800 2026-12-04 06:10:18',
      level: 'debug',
      payload: 'dns: exchange api.anthropic.com A via doh-strict (14ms)',
    },
    {
      timestamp: '+0800 2026-12-04 06:11:04',
      level: 'warn',
      payload: 'outbound/hysteria2[HK-Edge-01]: idle timeout reset after 60s',
    },
  ];
}

function defaultStatus(): ProxyRuntimeStatus {
  return {
    running: true,
    state: 'running',
    pid: 18420,
    startedAt: '2026-12-03T18:00:00Z',
    uptimeSec: 382259,
    kernelVersion: '1.14.3',
    kernelSource: 'managed',
    kernelPath: 'C:/Users/RouteHelm/AppData/Roaming/RouteHelm/workspace/bin/sing-box.exe',
    kernelInstalled: true,
    kernelSha256: 'a84c2f91e0b74d6c891f2a3e4d5c6b7a8e9f0a1b2c3d4e5f6a7b8c9d0e1f2a3b',
    mode: 'Rule',
    modeList: ['Rule', 'Global', 'Direct'],
    groupCount: 3,
    hasGroups: true,
    mixedListen: '127.0.0.1:7897',
    mixedPort: 7897,
    allowLan: false,
    systemProxyEnabled: true,
    sysProxyGuardActive: true,
    tunEnabled: false,
    tunMode: 'disabled',
    tunStack: 'mixed',
    tunInterface: 'RouteHelmTun',
    serviceInstalled: false,
    serviceRunning: false,
    serviceVersion: '',
    runningViaService: false,
    startupMs: 280,
    cachedRuleSets: 4,
    activeSourceKind: 'subscription_profile',
    activeProfileId: 'sp_desktop_claude',
    activeProfileName: 'claude (Desktop Primary · 14 Nodes)',
    activeProfileVersion: 1,
    latestPublishedVersion: 1,
    activeProfileLastUpdated: '2026-12-03T18:00:00Z',
    activeProfileAutoUpdate: false,
    activeProfileAutoUpdateInterval: 60,
    upRateBps: 84 * 1024,
    downRateBps: 18.4 * 1024 * 1024,
    upTotalBytes: 28.8 * 1024 * 1024 * 1024,
    downTotalBytes: 6.0 * 1024 * 1024 * 1024,
    memoryBytes: 96.7 * 1024 * 1024,
    activeConnections: 3,
    antiLoopHostCount: 6,
    antiLoopProbeDomain: 'probe.routehelm.internal',
  };
}

export function createStandaloneProxyApi(seed?: StandaloneProxySeed): ProxyApiBridge {
  let status: ProxyRuntimeStatus = {
    ...defaultStatus(),
    ...(seed?.status ?? {}),
  };
  let settings: LocalProxySettings = {
    ...DEFAULT_LOCAL_PROXY_SETTINGS,
    activeProfileId: 'sp_desktop_claude',
    ...(seed?.settings ?? {}),
  };
  let coreService: CoreServiceStatus = {
    supported: true,
    installed: Boolean(seed?.status?.serviceInstalled),
    running: Boolean(seed?.status?.serviceRunning),
    healthy: Boolean(seed?.status?.serviceRunning),
    version: seed?.status?.serviceVersion ?? '',
    binaryPath: 'C:/Program Files/RouteHelm/bin/routehelm-service.exe',
    serviceBinary: 'C:/Program Files/RouteHelm/bin/routehelm-service.exe',
    platform: 'windows',
    elevationMethod: 'uac',
    needsUpgrade: false,
    ...(seed?.coreService ?? {}),
  };
  status = {
    ...status,
    serviceInstalled: coreService.installed,
    serviceRunning: coreService.running,
    serviceVersion: coreService.version,
  };
  let groups: ProxyGroupDTO[] = deepClone(seed?.groups ?? defaultGroups());
  let connections: ConnectionsSnapshotDTO = deepClone(seed?.connections ?? defaultConnections());
  const rules: ProxyRuleDTO[] = deepClone(seed?.rules ?? defaultRules());
  let logs: ProxyLogEntry[] = deepClone(seed?.logs ?? defaultLogs());
  let externalProfiles: ExternalProxyProfile[] = deepClone(
    seed?.externalProfiles ?? defaultExternalProfiles(),
  );
  const profileContents = new Map<string, string>();
  for (const ext of externalProfiles) {
    profileContents.set(
      ext.id,
      JSON.stringify(
        {
          log: { level: 'info' },
          inbounds: [{ type: 'mixed', tag: 'mixed-in', listen: '127.0.0.1', listen_port: 7897 }],
          outbounds: [{ type: 'direct', tag: 'direct' }],
        },
        null,
        2,
      ),
    );
  }
  const subscriptionProfiles: ProxySubscriptionProfileOption[] = deepClone(
    seed?.subscriptionProfiles ?? defaultSubscriptionProfiles(),
  );
  if (seed?.groups !== undefined) {
    if (seed.status?.groupCount === undefined) {
      status.groupCount = status.running ? groups.length : 0;
    }
    if (seed.status?.hasGroups === undefined) {
      status.hasGroups = status.running ? groups.length > 0 : false;
    }
  }
  if (!status.running) {
    if (seed?.status?.modeList === undefined) {
      status.modeList = [];
    }
    if (seed?.status?.groupCount === undefined) {
      status.groupCount = 0;
    }
    if (seed?.status?.hasGroups === undefined) {
      status.hasGroups = false;
    }
  }

  const statusListeners = new Set<(next: ProxyRuntimeStatus) => void>();
  const trafficListeners = new Set<(sample: ProxyTrafficSample) => void>();
  const memoryListeners = new Set<(sample: ProxyMemorySample) => void>();
  const connectionsListeners = new Set<(snapshot: ConnectionsSnapshotDTO) => void>();
  const logListeners = new Set<(entry: ProxyLogEntry) => void>();
  const progressListeners = new Set<(progress: KernelDownloadProgress) => void>();
  let downloadCancelled = false;

  const emitStatus = () => {
    const snap = deepClone(status);
    for (const fn of statusListeners) fn(snap);
  };

  const emitConnections = () => {
    const snap = deepClone(connections);
    for (const fn of connectionsListeners) fn(snap);
  };

  const appendLog = (level: ProxyLogLevel, payload: string) => {
    const now = new Date();
    const ts = `+0800 ${now.toISOString().replace('T', ' ').slice(0, 19)}`;
    const entry: ProxyLogEntry = { timestamp: ts, level, payload };
    logs = [...logs.slice(-399), entry];
    for (const fn of logListeners) fn(entry);
  };

  const emitProgress = (progress: KernelDownloadProgress, localCb?: (p: KernelDownloadProgress) => void) => {
    localCb?.(progress);
    for (const fn of progressListeners) fn(progress);
  };

  const resolveProfileName = (sourceKind: ProxySourceKind, profileId: string): string => {
    if (sourceKind === 'external_file') {
      const ext = externalProfiles.find((p) => p.id === profileId);
      return ext ? ext.name : profileId;
    }
    const sub = subscriptionProfiles.find((p) => p.id === profileId);
    return sub ? sub.name : profileId;
  };

  return {
    async getStatus(): Promise<ProxyRuntimeStatus> {
      return deepClone(status);
    },

    async start(input?: ProxyStartInput): Promise<ProxyRuntimeStatus> {
      if (!status.kernelInstalled) {
        status = {
          ...status,
          running: false,
          state: 'error',
          lastError: 'sing-box kernel binary not installed',
        };
        emitStatus();
        throw new Error('sing-box kernel binary not installed');
      }
      const nextSourceKind = input?.sourceKind ?? status.activeSourceKind;
      const nextProfileId = input?.profileId ?? status.activeProfileId;
      const nextMode = input?.mode ?? (status.mode || 'Rule');
      const nextSysProxy = input?.systemProxy ?? status.systemProxyEnabled;
      const wantTun = input?.tunEnabled ?? settings.tunMode === 'enabled';
      if (wantTun && !coreService.running) {
        const err = new Error(
          'administrator privileges or RouteHelm Core Service required for TUN mode',
        ) as Error & { code?: string };
        err.code = 'tun_privilege_required';
        throw err;
      }
      const listenHost = settings.allowLan ? '0.0.0.0' : settings.mixedHost || '127.0.0.1';
      const nextModeList =
        status.modeList && status.modeList.length > 0
          ? status.modeList
          : ['Rule', 'Global', 'Direct'];
      status = {
        ...status,
        running: true,
        state: 'running',
        pid: status.pid || 18420,
        startedAt: new Date().toISOString(),
        uptimeSec: Math.max(1, status.uptimeSec || 1),
        mode: nextMode,
        modeList: nextModeList,
        groupCount: groups.length,
        hasGroups: groups.length > 0,
        mixedListen: `${listenHost}:${settings.mixedPort}`,
        mixedPort: settings.mixedPort,
        allowLan: settings.allowLan,
        systemProxyEnabled: nextSysProxy,
        sysProxyGuardActive: nextSysProxy,
        tunEnabled: wantTun,
        tunMode: wantTun ? 'enabled' : settings.tunMode,
        tunStack: settings.tunStack,
        tunInterface: settings.tunInterfaceName || 'RouteHelmTun',
        runningViaService: wantTun && coreService.running,
        startupMs: wantTun ? 320 : 210,
        activeSourceKind: nextSourceKind,
        activeProfileId: nextProfileId,
        activeProfileName: resolveProfileName(nextSourceKind, nextProfileId),
        activeConnections: connections.active.length,
        lastError: undefined,
      };
      appendLog('info', `sing-box started (${status.kernelVersion}) on ${status.mixedListen}`);
      emitStatus();
      return deepClone(status);
    },

    async stop(): Promise<ProxyRuntimeStatus> {
      status = {
        ...status,
        running: false,
        state: 'stopped',
        pid: 0,
        uptimeSec: 0,
        upRateBps: 0,
        downRateBps: 0,
        memoryBytes: 0,
        activeConnections: 0,
        modeList: [],
        groupCount: 0,
        hasGroups: false,
        systemProxyEnabled: false,
        sysProxyGuardActive: false,
        tunEnabled: false,
        runningViaService: false,
        lastError: undefined,
      };
      appendLog('info', 'sing-box stopped cleanly; system proxy restored');
      emitStatus();
      return deepClone(status);
    },

    async reload(): Promise<ProxyRuntimeStatus> {
      appendLog('info', `reloaded sidecar profile ${status.activeProfileId} (${status.activeSourceKind})`);
      if (status.running) {
        status = {
          ...status,
          lastError: undefined,
        };
      }
      emitStatus();
      return deepClone(status);
    },

    async setMode(mode: ProxyMode): Promise<ProxyRuntimeStatus> {
      status = { ...status, mode };
      appendLog('info', `clash_api: switched proxy mode => ${mode}`);
      emitStatus();
      return deepClone(status);
    },

    async setSystemProxy(enabled: boolean): Promise<ProxyRuntimeStatus> {
      status = {
        ...status,
        systemProxyEnabled: enabled,
        sysProxyGuardActive: enabled,
      };
      appendLog(
        'info',
        enabled
          ? `sysproxy: enabled HTTP/SOCKS proxy at ${status.mixedListen} (guard armed)`
          : 'sysproxy: restored original OS proxy settings',
      );
      emitStatus();
      return deepClone(status);
    },

    async setTunMode(enabled: boolean): Promise<ProxyRuntimeStatus> {
      if (enabled && status.running && !coreService.running) {
        const err = new Error(
          'administrator privileges or RouteHelm Core Service required for TUN mode',
        ) as Error & { code?: string };
        err.code = 'tun_privilege_required';
        throw err;
      }
      settings = {
        ...settings,
        tunMode: enabled ? 'enabled' : 'disabled',
      };
      status = {
        ...status,
        tunMode: settings.tunMode,
        tunEnabled: status.running && enabled,
        tunStack: settings.tunStack,
        tunInterface: settings.tunInterfaceName || 'RouteHelmTun',
        runningViaService: status.running && enabled && coreService.running,
        startupMs: status.running ? (enabled ? 310 : 190) : status.startupMs,
      };
      appendLog(
        'info',
        enabled
          ? `tun: enabled (${status.tunStack} / ${status.tunInterface})`
          : 'tun: disabled virtual interface',
      );
      emitStatus();
      return deepClone(status);
    },

    async getCoreServiceStatus(): Promise<CoreServiceStatus> {
      return deepClone(coreService);
    },

    async installCoreService(): Promise<CoreServiceStatus> {
      coreService = {
        ...coreService,
        installed: true,
        running: true,
        healthy: true,
        version: '1.0.0',
        needsUpgrade: false,
        error: undefined,
      };
      status = {
        ...status,
        serviceInstalled: true,
        serviceRunning: true,
        serviceVersion: coreService.version,
      };
      appendLog('info', 'service: installed and started routehelm-service v1.0.0');
      emitStatus();
      return deepClone(coreService);
    },

    async uninstallCoreService(): Promise<CoreServiceStatus> {
      coreService = {
        ...coreService,
        installed: false,
        running: false,
        healthy: false,
        version: '',
        needsUpgrade: false,
        error: undefined,
      };
      status = {
        ...status,
        serviceInstalled: false,
        serviceRunning: false,
        serviceVersion: '',
        runningViaService: false,
        tunEnabled: false,
      };
      appendLog('info', 'service: uninstalled routehelm-service');
      emitStatus();
      return deepClone(coreService);
    },

    async restartCoreService(): Promise<CoreServiceStatus> {
      coreService = {
        ...coreService,
        installed: true,
        running: true,
        healthy: true,
        version: coreService.version || '1.0.0',
        error: undefined,
      };
      status = {
        ...status,
        serviceInstalled: coreService.installed,
        serviceRunning: coreService.running,
        serviceVersion: coreService.version,
      };
      appendLog('info', 'service: restarted routehelm-service');
      emitStatus();
      return deepClone(coreService);
    },

    async warmupRuleSetCache(): Promise<number> {
      const nextCount = Math.max(6, (status.cachedRuleSets ?? 0) + 2);
      status = {
        ...status,
        cachedRuleSets: nextCount,
      };
      appendLog('info', `ruleset_cache: warmed up ${nextCount} local .srs bundles`);
      emitStatus();
      return 2;
    },

    async selectProfile(sourceKind: ProxySourceKind, profileId: string): Promise<ProxyRuntimeStatus> {
      const name = resolveProfileName(sourceKind, profileId);
      settings = {
        ...settings,
        activeSourceKind: sourceKind,
        activeProfileId: profileId,
      };
      status = {
        ...status,
        activeSourceKind: sourceKind,
        activeProfileId: profileId,
        activeProfileName: name,
      };
      appendLog('info', `profile switched => ${sourceKind}:${profileId}`);
      emitStatus();
      return deepClone(status);
    },

    async refreshBuiltinProfile(profileId: string): Promise<ProxyRuntimeStatus> {
      const targetId = profileId || status.activeProfileId;
      const nowIso = new Date().toISOString();
      const nextVer = Math.max(status.activeProfileVersion ?? 1, status.latestPublishedVersion ?? 1);
      status = {
        ...status,
        activeProfileVersion: nextVer,
        latestPublishedVersion: nextVer,
        activeProfileLastUpdated: nowIso,
        lastError: undefined,
      };
      appendLog('info', `builtin_profile: refreshed snapshot ${targetId} => v${nextVer}`);
      emitStatus();
      return deepClone(status);
    },

    async updateBuiltinProfileSettings(
      profileId: string,
      autoUpdate: boolean,
      intervalMinutes: number,
    ): Promise<ProxyRuntimeStatus> {
      const targetId = profileId || status.activeProfileId;
      const clamped = Math.max(15, Math.floor(Number.isFinite(intervalMinutes) ? intervalMinutes : 60));
      status = {
        ...status,
        activeProfileAutoUpdate: Boolean(autoUpdate),
        activeProfileAutoUpdateInterval: clamped,
      };
      appendLog(
        'info',
        `builtin_profile: updated settings ${targetId} (autoUpdate=${Boolean(autoUpdate)}, interval=${clamped}m)`,
      );
      emitStatus();
      return deepClone(status);
    },

    async getGroups(): Promise<ProxyGroupDTO[]> {
      return deepClone(groups);
    },

    async selectGroupNode(groupName: string, nodeName: string): Promise<ProxyGroupDTO[]> {
      groups = groups.map((g) => (g.name === groupName ? { ...g, now: nodeName } : g));
      appendLog('info', `selector[${groupName}]: switched outbound => ${nodeName}`);
      return deepClone(groups);
    },

    async testNodeDelay(nodeName: string): Promise<number> {
      const h = deterministicHash(nodeName);
      const delay = 18 + (h % 130);
      groups = groups.map((g) => ({
        ...g,
        nodes: g.nodes.map((n) => (n.name === nodeName ? { ...n, delayMs: delay } : n)),
      }));
      appendLog('debug', `urltest: node=${nodeName} rtt=${delay}ms`);
      return delay;
    },

    async testGroupDelay(groupName: string): Promise<Record<string, number>> {
      const result: Record<string, number> = {};
      groups = groups.map((g) => {
        if (g.name !== groupName) return g;
        return {
          ...g,
          nodes: g.nodes.map((n) => {
            const delay = 16 + (deterministicHash(`${groupName}:${n.name}`) % 125);
            result[n.name] = delay;
            return { ...n, delayMs: delay };
          }),
        };
      });
      appendLog('info', `urltest: group=${groupName} tested ${Object.keys(result).length} nodes`);
      return result;
    },

    async getConnections(): Promise<ConnectionsSnapshotDTO> {
      return deepClone(connections);
    },

    async closeConnection(id: string): Promise<void> {
      const target = connections.active.find((c) => c.id === id);
      if (target) {
        const closedItem: ProxyConnectionDTO = {
          ...target,
          closed: true,
          closedAt: new Date().toISOString(),
          upRateBps: 0,
          downRateBps: 0,
        };
        connections = {
          ...connections,
          active: connections.active.filter((c) => c.id !== id),
          closed: [closedItem, ...connections.closed].slice(0, 100),
        };
        status = { ...status, activeConnections: connections.active.length };
        appendLog('info', `connections: closed ${target.host}:${target.destinationPort} (${id})`);
        emitStatus();
        emitConnections();
      }
    },

    async closeAllConnections(): Promise<void> {
      const closedAt = new Date().toISOString();
      const moved = connections.active.map((c) => ({
        ...c,
        closed: true,
        closedAt,
        upRateBps: 0,
        downRateBps: 0,
      }));
      connections = {
        ...connections,
        active: [],
        closed: [...moved, ...connections.closed].slice(0, 100),
      };
      status = { ...status, activeConnections: 0 };
      appendLog('info', `connections: closed all (${moved.length}) active connections`);
      emitStatus();
      emitConnections();
    },

    async getRules(): Promise<ProxyRuleDTO[]> {
      return deepClone(rules);
    },

    async getLogs(level?: ProxyLogLevel): Promise<ProxyLogEntry[]> {
      const minRank = level ? (LOG_LEVEL_RANK[level] ?? 0) : 0;
      return deepClone(logs.filter((l) => (LOG_LEVEL_RANK[l.level.toLowerCase()] ?? 1) >= minRank));
    },

    async clearLogs(): Promise<void> {
      logs = [];
    },

    async runConnectivityChecks(
      targets: ConnectivityCheckTarget[] = DEFAULT_CONNECTIVITY_TARGETS,
    ): Promise<ConnectivityCheckResult[]> {
      return targets.map((item) => {
        const latencyMs = 20 + (deterministicHash(item.url) % 130);
        return {
          target: item.target,
          url: item.url,
          reachable: status.running,
          latencyMs: status.running ? latencyMs : 0,
          error: status.running ? undefined : 'sidecar not running',
        };
      });
    },

    async runStunTest(server?: string): Promise<STUNCheckResult> {
      const targetServer = server?.trim() || 'stun.l.google.com:19302';
      const latencyMs = 28 + (deterministicHash(targetServer) % 65);
      return {
        server: targetServer,
        reachable: true,
        mappedAddress: '203.0.113.42:54321',
        natBehavior: 'Endpoint-Independent Mapping (Full Cone)',
        latencyMs,
      };
    },

    async listExternalProfiles(): Promise<ExternalProxyProfile[]> {
      return deepClone(externalProfiles);
    },

    async importExternalProfile(input: ProxyImportExternalInput): Promise<ExternalProxyProfile> {
      const trimmedPath = input.path.trim();
      if (!trimmedPath) {
        throw new Error('External profile path is required');
      }
      const baseName = trimmedPath.split(/[\\/]/).pop() || 'custom-profile.json';
      const created: ExternalProxyProfile = {
        id: `ext_${deterministicHash(trimmedPath).toString(16)}`,
        name: input.name?.trim() || baseName,
        type: 'local',
        path: trimmedPath,
        updatedAt: new Date().toISOString(),
      };
      externalProfiles = [created, ...externalProfiles.filter((p) => p.id !== created.id)];
      profileContents.set(created.id, '{\n  "outbounds": [{ "type": "direct", "tag": "direct" }]\n}');
      appendLog('info', `external_profile: registered ${created.id}`);
      return deepClone(created);
    },

    async createManagedProfile(input: CreateManagedProfileInput): Promise<ExternalProxyProfile> {
      const nowIso = new Date().toISOString();
      if (input.type === 'remote') {
        const remoteUrl = (input.remoteUrl ?? '').trim();
        if (!remoteUrl) {
          throw new Error('Remote profile URL is required');
        }
        let derivedName = 'remote-profile.json';
        try {
          const parsed = new URL(remoteUrl);
          const lastSeg = parsed.pathname.split('/').filter(Boolean).pop();
          derivedName = lastSeg || parsed.hostname || derivedName;
        } catch {
          derivedName = 'remote-profile.json';
        }
        const id = `ext_remote_${deterministicHash(`${remoteUrl}:${Date.now()}`).toString(16)}`;
        const interval = Math.max(15, Math.floor(input.autoUpdateIntervalMinutes ?? 60));
        const created: ExternalProxyProfile = {
          id,
          name: input.name?.trim() || derivedName,
          type: 'remote',
          path: `C:/Users/RouteHelm/profiles/${id}.json`,
          remoteUrl,
          autoUpdate: input.autoUpdate ?? true,
          autoUpdateIntervalMinutes: interval,
          lastUpdated: nowIso,
          updatedAt: nowIso,
        };
        externalProfiles = [created, ...externalProfiles.filter((p) => p.id !== created.id)];
        profileContents.set(
          created.id,
          JSON.stringify(
            {
              _remoteUrl: remoteUrl,
              outbounds: [{ type: 'direct', tag: 'direct' }],
            },
            null,
            2,
          ),
        );
        appendLog('info', `profile: created remote profile ${created.name} (${created.id})`);
        return deepClone(created);
      }

      const sourcePath = (input.sourcePath ?? '').trim();
      const content = (input.content ?? '').trim();
      if (!sourcePath && !content) {
        throw new Error('Local file path or JSON content is required');
      }
      const baseName = sourcePath
        ? sourcePath.split(/[\\/]/).pop() || 'local-profile.json'
        : 'custom-local.json';
      const id = `ext_local_${deterministicHash(`${sourcePath || content}:${Date.now()}`).toString(16)}`;
      const created: ExternalProxyProfile = {
        id,
        name: input.name?.trim() || baseName,
        type: 'local',
        path: sourcePath || `C:/Users/RouteHelm/profiles/${id}.json`,
        updatedAt: nowIso,
      };
      externalProfiles = [created, ...externalProfiles.filter((p) => p.id !== created.id)];
      profileContents.set(
        created.id,
        content || '{\n  "outbounds": [{ "type": "direct", "tag": "direct" }]\n}',
      );
      appendLog('info', `profile: created local profile ${created.name} (${created.id})`);
      return deepClone(created);
    },

    async updateManagedProfile(input: UpdateManagedProfileInput): Promise<ExternalProxyProfile> {
      const idx = externalProfiles.findIndex((p) => p.id === input.id);
      if (idx < 0) {
        throw new Error(`Profile not found: ${input.id}`);
      }
      const existing = externalProfiles[idx];
      const nowIso = new Date().toISOString();
      const updated: ExternalProxyProfile = {
        ...existing,
        name: input.name.trim() || existing.name,
        remoteUrl: input.remoteUrl !== undefined ? input.remoteUrl.trim() : existing.remoteUrl,
        autoUpdate: input.autoUpdate !== undefined ? input.autoUpdate : existing.autoUpdate,
        autoUpdateIntervalMinutes:
          input.autoUpdateIntervalMinutes !== undefined
            ? Math.max(15, Math.floor(input.autoUpdateIntervalMinutes))
            : existing.autoUpdateIntervalMinutes,
        lastUpdated:
          existing.type === 'remote' &&
          input.remoteUrl !== undefined &&
          input.remoteUrl.trim() !== existing.remoteUrl
            ? nowIso
            : existing.lastUpdated,
        updatedAt: nowIso,
      };
      externalProfiles = externalProfiles.map((p) => (p.id === updated.id ? updated : p));
      if (input.content !== undefined && existing.type !== 'remote') {
        profileContents.set(updated.id, input.content);
      }
      if (status.activeSourceKind === 'external_file' && status.activeProfileId === updated.id) {
        status = { ...status, activeProfileName: updated.name };
        emitStatus();
      }
      appendLog('info', `profile: updated ${updated.name} (${updated.id})`);
      return deepClone(updated);
    },

    async refreshRemoteProfile(id: string): Promise<ExternalProxyProfile> {
      const existing = externalProfiles.find((p) => p.id === id);
      if (!existing) {
        throw new Error(`Profile not found: ${id}`);
      }
      const nowIso = new Date().toISOString();
      const updated: ExternalProxyProfile = {
        ...existing,
        lastUpdated: nowIso,
        updatedAt: nowIso,
      };
      externalProfiles = externalProfiles.map((p) => (p.id === id ? updated : p));
      appendLog('info', `profile: refreshed remote profile ${updated.name}`);
      return deepClone(updated);
    },

    async getProfileContent(id: string): Promise<string> {
      return (
        profileContents.get(id) ??
        '{\n  "outbounds": [{ "type": "direct", "tag": "direct" }]\n}'
      );
    },

    async deleteExternalProfile(id: string): Promise<void> {
      externalProfiles = externalProfiles.filter((p) => p.id !== id);
      profileContents.delete(id);
      if (status.activeSourceKind === 'external_file' && status.activeProfileId === id) {
        settings = {
          ...settings,
          activeSourceKind: 'subscription_profile',
          activeProfileId: '',
        };
        status = {
          ...status,
          activeSourceKind: 'subscription_profile',
          activeProfileId: '',
          activeProfileName: '',
        };
        emitStatus();
      }
    },

    async listSubscriptionProfiles(): Promise<ProxySubscriptionProfileOption[]> {
      return deepClone(subscriptionProfiles);
    },

    async getSettings(): Promise<LocalProxySettings> {
      return deepClone(settings);
    },

    async saveSettings(next: LocalProxySettings): Promise<LocalProxySettings> {
      settings = deepClone(next);
      const listenHost = settings.allowLan ? '0.0.0.0' : settings.mixedHost || '127.0.0.1';
      status = {
        ...status,
        mixedListen: `${listenHost}:${settings.mixedPort}`,
        mixedPort: settings.mixedPort,
        allowLan: settings.allowLan,
        tunMode: settings.tunMode,
        tunStack: settings.tunStack,
        tunInterface: settings.tunInterfaceName || 'RouteHelmTun',
        kernelSource: settings.customBinPath.trim() ? 'custom' : status.kernelSource,
        kernelPath: settings.customBinPath.trim() || status.kernelPath,
      };
      appendLog('info', `settings: saved mixed=${status.mixedListen} allowLan=${settings.allowLan}`);
      emitStatus();
      return deepClone(settings);
    },

    async downloadKernel(opts): Promise<ProxyRuntimeStatus> {
      downloadCancelled = false;
      const ver = opts?.version?.trim() || '1.14.3';
      const totalBytes = 24 * 1024 * 1024;
      const steps = [25, 60, 90, 100];
      for (const pct of steps) {
        if (downloadCancelled) {
          emitProgress(
            {
              active: false,
              downloadedBytes: Math.round((totalBytes * pct) / 100),
              totalBytes,
              percent: pct,
              stage: 'cancelled',
              version: ver,
            },
            opts?.onProgress,
          );
          throw new Error('Kernel download cancelled');
        }
        emitProgress(
          {
            active: pct < 100,
            downloadedBytes: Math.round((totalBytes * pct) / 100),
            totalBytes,
            percent: pct,
            stage: pct < 90 ? 'downloading' : pct < 100 ? 'verifying' : 'done',
            version: ver,
          },
          opts?.onProgress,
        );
      }
      status = {
        ...status,
        kernelInstalled: true,
        kernelVersion: ver,
        kernelSource: 'managed',
        kernelPath: 'C:/Users/RouteHelm/AppData/Roaming/RouteHelm/workspace/bin/sing-box.exe',
        kernelSha256: 'a84c2f91e0b74d6c891f2a3e4d5c6b7a8e9f0a1b2c3d4e5f6a7b8c9d0e1f2a3b',
        lastError: undefined,
      };
      appendLog('info', `kernel: installed managed sing-box ${ver} (sha256 verified)`);
      emitStatus();
      return deepClone(status);
    },

    async cancelKernelDownload(): Promise<void> {
      downloadCancelled = true;
      emitProgress({
        active: false,
        downloadedBytes: 0,
        totalBytes: 0,
        percent: 0,
        stage: 'cancelled',
      });
    },

    async importLocalKernel(srcPath: string): Promise<ProxyRuntimeStatus> {
      const clean = srcPath.trim();
      if (!clean) {
        throw new Error('Local sing-box binary path is required');
      }
      status = {
        ...status,
        kernelInstalled: true,
        kernelVersion: '1.14.3-local',
        kernelSource: 'managed',
        kernelPath: clean,
        kernelSha256: 'c0ffee1234567890abcdef1234567890abcdef1234567890abcdef1234567890',
        lastError: undefined,
      };
      appendLog('info', `kernel: imported verified local binary (${status.kernelVersion})`);
      emitStatus();
      return deepClone(status);
    },

    async clearKernelCache(): Promise<void> {
      appendLog('info', 'kernel: cleared sing-box cache.db and cached .srs rule-sets');
    },

    async simulateRoute(input: SimulateRouteInput): Promise<SimulateRouteResult> {
      const target = input.target.trim().toLowerCase();
      const queryType = input.queryType || 'A';
      if (target.includes('anthropic') || target.includes('claude')) {
        return {
          routingProfileId: input.routingProfileId,
          target: input.target,
          targetKind: 'domain',
          queryType,
          matchedLayer: 'L1',
          matchedRule: 'domain_suffix: anthropic.com, claude.ai',
          targetSlot: 'strict',
          dnsRouteNote: 'dns-strict (isolated self-hosted)',
          candidateNodeCount: 2,
          candidateSample: ['JP-Tokyo-01', 'US-West-Chain'],
        };
      }
      if (target.includes('openai') || target.includes('google') || target.includes('gemini')) {
        return {
          routingProfileId: input.routingProfileId,
          target: input.target,
          targetKind: 'domain',
          queryType,
          matchedLayer: 'L2',
          matchedRule: 'rule_set: geosite-openai / geosite-google',
          targetSlot: 'quality',
          dnsRouteNote: 'dns-quality',
          candidateNodeCount: 2,
          candidateSample: ['SG-BGP-02', 'TW-Hinet-01'],
        };
      }
      if (target.endsWith('.cn') || target.startsWith('192.168.') || target.startsWith('10.') || target === '198.51.100.24') {
        return {
          routingProfileId: input.routingProfileId,
          target: input.target,
          targetKind: /^\d+\.\d+\.\d+\.\d+$/.test(target) ? 'ipv4' : 'domain',
          queryType,
          matchedLayer: 'L0',
          matchedRule: target === '198.51.100.24' ? 'anti_loop_host: 198.51.100.24/32' : 'direct_cn / private',
          targetSlot: 'direct',
          dnsRouteNote: 'dns-direct',
          candidateNodeCount: 1,
          candidateSample: ['Direct'],
        };
      }
      return {
        routingProfileId: input.routingProfileId,
        target: input.target,
        targetKind: 'domain',
        queryType,
        matchedLayer: 'FINAL',
        matchedRule: 'FINAL -> Proxy',
        targetSlot: 'proxy',
        dnsRouteNote: 'dns-proxy',
        candidateNodeCount: 2,
        candidateSample: ['HK-Edge-01', 'US-Bandwidth-01'],
      };
    },

    subscribeStatus(cb) {
      statusListeners.add(cb);
      return () => {
        statusListeners.delete(cb);
      };
    },

    subscribeTraffic(cb) {
      trafficListeners.add(cb);
      return () => {
        trafficListeners.delete(cb);
      };
    },

    subscribeMemory(cb) {
      memoryListeners.add(cb);
      return () => {
        memoryListeners.delete(cb);
      };
    },

    subscribeConnections(cb) {
      connectionsListeners.add(cb);
      return () => {
        connectionsListeners.delete(cb);
      };
    },

    subscribeLogs(cb) {
      logListeners.add(cb);
      return () => {
        logListeners.delete(cb);
      };
    },

    subscribeKernelProgress(cb) {
      progressListeners.add(cb);
      return () => {
        progressListeners.delete(cb);
      };
    },
  };
}

export let standaloneProxyApi: ProxyApiBridge = createStandaloneProxyApi();

export function resetStandaloneProxyApi(seed?: StandaloneProxySeed): ProxyApiBridge {
  standaloneProxyApi = createStandaloneProxyApi(seed);
  return standaloneProxyApi;
}
