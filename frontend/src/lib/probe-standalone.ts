import {
  CFSM_BUILTIN_THEME_CATALOG,
  DEFAULT_CFSM_WORKER_NAME,
  DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  DEFAULT_PROBE_FALLBACK_PORT,
  DEFAULT_PROBE_WORKER_NAME,
  defaultProbeHubSettings,
  normalizeCFPanelServerDTO,
  normalizeCFSMThemeState,
  normalizeHostTelemetryFrame,
  normalizeLocalPanelInfo,
  normalizeMonitorSnapshot,
  normalizeProbeHubStatus,
  resolveCanonicalCFSMThemeId,
  type AdoptPanelServerRequest,
  type AdoptPanelServerResult,
  type ApplyCFSMThemeRequest,
  type ApplyCFSMThemeResult,
  type CFPanelServerDTO,
  type CFSMThemeEntry,
  type CFSMThemeState,
  type ClearDeployCFTokenResult,
  type CloudflareTokenPermission,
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
  type ProbeActiveBackend,
  type ProbeHubSettings,
  type ProbeHubStatus,
  type RotateHubTokensResult,
  type SetLocalCFSMThemeRequest,
  type SetLocalCFSMThemeResult,
  type TelemetrySparklinePoint,
  type TestHubConnectionResult,
  type VerifyCloudflareTokenResult,
} from './probe-types';

const GIB = 1024 * 1024 * 1024;

interface StandaloneProbeState {
  config: ProbeHubSettings;
  status: ProbeHubStatus;
  frames: Map<string, HostTelemetryFrame>;
  tokenRev: number;
  activeThemeUrl: string;
  configuredTheme: string;
  localThemeId: string;
  localThemeUrl: string;
  localRevision: number;
  cachedThemes: Set<string>;
  siteTitle: string;
  themeOptions: Record<string, unknown>;
  serverBindings: Map<string, { hostId: string; hostName: string }>;
  externalServers: CFPanelServerDTO[];
}

function deepClone<T>(v: T): T {
  return JSON.parse(JSON.stringify(v)) as T;
}

function buildSparkline(baseCt: number, baseCu: number, baseCm: number, baseCpu: number): TelemetrySparklinePoint[] {
  const baseTime = Date.parse('2026-12-01T06:00:00Z');
  const points: TelemetrySparklinePoint[] = [];
  const deltas = [-3, -1, 2, 0, 4, -2, 1, 3, -1, 0, 2, -2];
  for (let i = 0; i < deltas.length; i++) {
    const d = deltas[i];
    points.push({
      ts: new Date(baseTime + i * 5 * 60_000).toISOString(),
      CT: Math.max(1, Math.round(baseCt + d * 1.4)),
      CU: Math.max(1, Math.round(baseCu + d * 1.1)),
      CM: Math.max(1, Math.round(baseCm + d * 1.8)),
      cpuPct: Math.max(1, Math.min(99, Math.round(baseCpu + d))),
      rxBps: Math.max(12_000, (180 + i * 14 + d * 10) * 1024),
      txBps: Math.max(8_000, (120 + i * 9 + d * 8) * 1024),
    });
  }
  return points;
}

function normalizeEndpointUrl(raw?: string): string {
  const trimmed = (raw || '').trim().replace(/\/+$/, '');
  if (!trimmed) return '';
  if (trimmed.startsWith('http://') || trimmed.startsWith('https://')) return trimmed;
  return `https://${trimmed}`;
}

function resolveBackend(cfg: ProbeHubSettings): { backend: ProbeActiveBackend; endpoint: string } {
  if (cfg.mode === 'disabled') return { backend: 'none', endpoint: '' };
  const cfsmEndpoint = normalizeEndpointUrl(cfg.endpoint);
  const cfEndpoint = normalizeEndpointUrl(cfg.cfCustomDomain || cfg.cfWorkerUrl);
  const hostEndpoint = (cfg.fallbackPublicBaseUrl || '').trim();
  if (cfg.mode === 'cfsm') {
    const ep = cfsmEndpoint || cfEndpoint;
    return ep ? { backend: 'cfsm', endpoint: ep } : { backend: 'none', endpoint: '' };
  }
  if (cfg.mode === 'cloudflare') {
    const ep = cfEndpoint || cfsmEndpoint;
    return ep ? { backend: 'cloudflare', endpoint: ep } : { backend: 'none', endpoint: '' };
  }
  if (cfg.mode === 'host') {
    return hostEndpoint ? { backend: 'host', endpoint: hostEndpoint } : { backend: 'none', endpoint: '' };
  }
  // auto: CFSM / CF preferred -> fallback host
  if (cfsmEndpoint) return { backend: 'cfsm', endpoint: cfsmEndpoint };
  if (cfEndpoint) return { backend: 'cloudflare', endpoint: cfEndpoint };
  if (hostEndpoint) return { backend: 'host', endpoint: hostEndpoint };
  return { backend: 'none', endpoint: '' };
}

function createInitialState(): StandaloneProbeState {
  const now = '2026-12-01T06:55:00Z';
  const config: ProbeHubSettings = {
    ...defaultProbeHubSettings(),
    mode: 'auto',
    endpoint: 'https://cf-server-monitor.demo.workers.dev',
    apiSecretRef: 'vault://probe/cfsm_api_secret',
    d1DatabaseId: 'demo-d1-db-0001',
    cfAccountId: 'demo-cf-acct-01',
    cfTokenSecretRef: 'vault://probe/cf_api_token',
    cfWorkerName: DEFAULT_CFSM_WORKER_NAME,
    cfWorkerUrl: 'https://cf-server-monitor.demo.workers.dev',
    fallbackHostId: 'jp-tokyo-01',
    fallbackPublicBaseUrl: 'https://probe.example.com/probe',
    fallbackPort: DEFAULT_PROBE_FALLBACK_PORT,
    writeSecretRef: 'vault://probe/hub_write_master',
    readSecretRef: 'vault://probe/hub_read_token',
    autoLinkSubscriptions: true,
    monthlyQuotaWarnPct: DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  };

  const seededFrames: HostTelemetryFrame[] = [
    {
      hostId: 'jp-tokyo-01',
      reportedAt: now,
      online: true,
      uptimeSec: 18 * 86400 + 6 * 3600,
      cpuPct: 16.4,
      memUsedMb: 448,
      memTotalMb: 2048,
      swapUsedMb: 0,
      diskUsedPct: 19.2,
      netRxBps: 4.8 * 1024 * 1024,
      netTxBps: 6.2 * 1024 * 1024,
      monthRxBytes: 142 * GIB,
      monthTxBytes: 170 * GIB,
      carrierRttMs: { CT: 41, CU: 37, CM: 48 },
      lossPct: 0.0,
      agentVersion: 'cfsm-1.4.2',
      sparkline: buildSparkline(41, 37, 48, 16),
    },
    {
      hostId: 'sg-bgp-02',
      reportedAt: now,
      online: true,
      uptimeSec: 9 * 86400 + 11 * 3600,
      cpuPct: 24.8,
      memUsedMb: 1024,
      memTotalMb: 4096,
      swapUsedMb: 64,
      diskUsedPct: 31.5,
      netRxBps: 9.4 * 1024 * 1024,
      netTxBps: 11.1 * 1024 * 1024,
      monthRxBytes: 220 * GIB,
      monthTxBytes: 260 * GIB,
      carrierRttMs: { CT: 58, CU: 52, CM: 64 },
      lossPct: 0.2,
      agentVersion: 'cfsm-1.4.2',
      sparkline: buildSparkline(58, 52, 64, 25),
    },
    {
      hostId: 'us-lax-03',
      reportedAt: now,
      online: true,
      uptimeSec: 32 * 86400 + 2 * 3600,
      cpuPct: 9.2,
      memUsedMb: 340,
      memTotalMb: 2048,
      swapUsedMb: 0,
      diskUsedPct: 14.0,
      netRxBps: 1.9 * 1024 * 1024,
      netTxBps: 2.3 * 1024 * 1024,
      monthRxBytes: 85 * GIB,
      monthTxBytes: 105 * GIB,
      carrierRttMs: { CT: 138, CU: 144, CM: 156 },
      lossPct: 0.4,
      agentVersion: 'cfsm-1.4.2',
      sparkline: buildSparkline(138, 144, 156, 9),
    },
    {
      hostId: 'bad-vps-04',
      reportedAt: now,
      online: true,
      uptimeSec: 2 * 86400 + 4 * 3600,
      cpuPct: 79.5,
      memUsedMb: 912,
      memTotalMb: 1024,
      swapUsedMb: 256,
      diskUsedPct: 84.3,
      netRxBps: 18.6 * 1024 * 1024,
      netTxBps: 21.4 * 1024 * 1024,
      monthRxBytes: 470 * GIB,
      monthTxBytes: 495 * GIB,
      carrierRttMs: { CT: 295, CU: 268, CM: 332 },
      lossPct: 9.8,
      agentVersion: 'cfsm-1.4.2',
      sparkline: buildSparkline(295, 268, 332, 80),
    },
  ];

  const frames = new Map<string, HostTelemetryFrame>();
  for (const f of seededFrames) {
    frames.set(f.hostId, f);
  }

  const resolved = resolveBackend(config);
  const panelUrl = normalizeEndpointUrl(config.endpoint || config.cfCustomDomain || config.cfWorkerUrl);
  const status: ProbeHubStatus = {
    configuredMode: config.mode,
    activeBackend: resolved.backend,
    activeEndpoint: resolved.endpoint,
    connectionState: resolved.backend === 'none' ? 'disabled' : 'connected',
    lastPushAt: now,
    onlineHosts: seededFrames.filter((f) => f.online).length,
    totalHosts: seededFrames.length,
    lastError: '',
    wsReconnectCount: 0,
    ...(panelUrl ? { panelUrl } : {}),
    hasApiSecret: Boolean(config.apiSecretRef),
    hasDeployToken: Boolean(config.cfTokenSecretRef),
    protocol: resolved.backend === 'cfsm' || Boolean(config.endpoint || config.apiSecretRef) ? 'cfsm' : 'legacy',
  };

  return {
    config,
    status,
    frames,
    tokenRev: 1,
    activeThemeUrl: '',
    configuredTheme: 'sao',
    localThemeId: 'sao',
    localThemeUrl: 'https://github.com/WAOR/CFSM-SAO/tree/dist',
    localRevision: 1,
    cachedThemes: new Set(),
    siteTitle: 'RouteHelm Status',
    themeOptions: {},
    serverBindings: new Map(),
    externalServers: [
      {
        serverId: 'ext-fra-05',
        name: 'Frankfurt Edge 05',
        ip: '198.51.100.88',
        os: 'Debian 12',
        arch: 'amd64',
        agentVersion: 'v1.1.4',
        online: true,
        cpuPct: 14.2,
        memPct: 31.8,
        memUsedMb: 651,
        memTotalMb: 2048,
        diskUsedPct: 22.4,
        netInSpeed: 3.1 * 1024 * 1024,
        netOutSpeed: 4.2 * 1024 * 1024,
        lastUpdated: now,
        uptimeSec: 11 * 86400 + 3 * 3600,
        monthRxBytes: 94 * GIB,
        monthTxBytes: 118 * GIB,
        lossPct: 0.1,
        carrierRttMs: { CT: 162, CU: 148, CM: 171 },
        region: 'DE',
        provider: 'External',
        tags: ['探针在线'],
        nodeCount: 0,
        cpuCores: 2,
        diskTotalGb: 40,
        diskUsedGb: 9,
      },
    ],
  };
}

let state: StandaloneProbeState | null = null;

function getState(): StandaloneProbeState {
  if (!state) {
    state = createInitialState();
  }
  return state;
}

export function resetStandaloneProbeState(): void {
  state = createInitialState();
}

export function standaloneGetProbeHubConfig(): ProbeHubSettings {
  return deepClone(getState().config);
}

export function standaloneGetHubStatus(): ProbeHubStatus {
  const st = getState();
  const resolved = resolveBackend(st.config);
  const list = Array.from(st.frames.values());
  const panelUrl = normalizeEndpointUrl(
    st.config.endpoint || st.config.cfCustomDomain || st.config.cfWorkerUrl,
  );
  st.status = {
    ...st.status,
    configuredMode: st.config.mode,
    activeBackend: resolved.backend,
    activeEndpoint: resolved.endpoint,
    connectionState:
      st.config.mode === 'disabled'
        ? 'disabled'
        : resolved.backend === 'none'
          ? 'disconnected'
          : st.status.connectionState === 'disabled'
            ? 'connected'
            : st.status.connectionState,
    onlineHosts: list.filter((f) => f.online).length,
    totalHosts: list.length,
    ...(panelUrl ? { panelUrl } : { panelUrl: undefined }),
    hasApiSecret: Boolean(st.config.apiSecretRef),
    hasDeployToken: Boolean(st.config.cfTokenSecretRef),
    protocol:
      resolved.backend === 'cfsm' || Boolean(st.config.endpoint || st.config.apiSecretRef)
        ? 'cfsm'
        : 'legacy',
  };
  return deepClone(normalizeProbeHubStatus(st.status));
}

export function standaloneGetAllTelemetry(): HostTelemetryFrame[] {
  return Array.from(getState().frames.values()).map((f) =>
    deepClone(normalizeHostTelemetryFrame(f)),
  );
}

export function standaloneGetHostTelemetry(hostId: string): HostTelemetryFrame | null {
  const found = getState().frames.get(hostId);
  return found ? deepClone(normalizeHostTelemetryFrame(found)) : null;
}

let standaloneSeq = 1;

export function standaloneGetMonitorSnapshot(): MonitorSnapshotDTO {
  const status = standaloneGetHubStatus();
  const frames = standaloneGetAllTelemetry();
  const panelServers = standaloneListPanelServers();
  const st = getState();
  const activeThemeUrl = (st.activeThemeUrl || '').trim();
  const activeThemeName = resolveThemeName(activeThemeUrl);
  return deepClone(
    normalizeMonitorSnapshot({
      status,
      frames,
      panelServers,
      panelServersUpdatedAt: status.lastPushAt || new Date().toISOString(),
      panelServersStale: false,
      syncing: false,
      activeThemeName,
      activeThemeUrl,
      siteTitle: st.siteTitle || '',
      seq: standaloneSeq,
    }),
  );
}

export function standaloneRefreshMonitor(): MonitorSnapshotDTO {
  standaloneSeq += 1;
  return standaloneGetMonitorSnapshot();
}

export function standaloneSaveHubConfig(cfg: ProbeHubSettings): ProbeHubSettings {
  const st = getState();
  const port = cfg.fallbackPort ?? DEFAULT_PROBE_FALLBACK_PORT;
  if (!Number.isInteger(port) || port < 1024 || port > 65535) {
    throw new Error('fallbackPort must be between 1024 and 65535');
  }
  const warnPct = cfg.monthlyQuotaWarnPct ?? DEFAULT_MONTHLY_QUOTA_WARN_PCT;
  if (!Number.isInteger(warnPct) || warnPct < 50 || warnPct > 100) {
    throw new Error('monthlyQuotaWarnPct must be between 50 and 100');
  }
  st.config = {
    ...st.config,
    ...cfg,
    cfWorkerName: (cfg.cfWorkerName || DEFAULT_PROBE_WORKER_NAME).trim(),
    fallbackPort: port,
    monthlyQuotaWarnPct: warnPct,
  };
  const resolved = resolveBackend(st.config);
  st.status = {
    ...st.status,
    configuredMode: st.config.mode,
    activeBackend: resolved.backend,
    activeEndpoint: resolved.endpoint,
    connectionState:
      st.config.mode === 'disabled'
        ? 'disabled'
        : resolved.backend === 'none'
          ? 'disconnected'
          : 'connected',
    lastError: '',
  };
  return deepClone(st.config);
}

export function standaloneDeployHostHub(req: DeployHostHubRequest): DeployHostHubResult {
  const st = getState();
  if (!req.hostId.trim()) throw new Error('fallback hostId is required');
  if (!req.confirmCaddyInit) {
    throw new Error('Explicit confirmation (confirmCaddyInit=true) is required to configure host Caddy /probe/* route');
  }
  const port = req.port ?? st.config.fallbackPort ?? DEFAULT_PROBE_FALLBACK_PORT;
  const endpoint = (req.publicBaseUrl || st.config.fallbackPublicBaseUrl || `https://${req.hostId}.example.com/probe`).trim();
  st.config = {
    ...st.config,
    fallbackHostId: req.hostId.trim(),
    fallbackPublicBaseUrl: endpoint,
    fallbackPort: port,
    writeSecretRef: st.config.writeSecretRef || 'vault://probe/hub_write_master',
    readSecretRef: st.config.readSecretRef || 'vault://probe/hub_read_token',
  };
  const now = new Date().toISOString();
  st.status = {
    ...standaloneGetHubStatus(),
    connectionState: 'connected',
    lastPushAt: now,
    lastError: '',
  };
  return {
    ok: true,
    endpoint,
    healthOk: true,
    caddyConfigured: true,
    writeSecretRef: st.config.writeSecretRef,
    readSecretRef: st.config.readSecretRef,
    message: `Host probe hub running on 127.0.0.1:${port} behind managed Caddy /probe/* block and /probe/healthz verified`,
    status: deepClone(st.status),
  };
}

export function standaloneTestHubConnection(): TestHubConnectionResult {
  const status = standaloneGetHubStatus();
  if (status.activeBackend === 'none') {
    return {
      ok: false,
      activeBackend: 'none',
      endpoint: '',
      latencyMs: 0,
      onlineHosts: 0,
      message: 'No active probe hub configured',
      error: 'Configure Cloudflare Worker or a fallback public host first',
    };
  }
  return {
    ok: true,
    activeBackend: status.activeBackend,
    endpoint: status.activeEndpoint,
    latencyMs: status.activeBackend === 'cloudflare' ? 28 : 44,
    onlineHosts: status.onlineHosts,
    message: `WebSocket & /healthz PASS (${status.activeBackend})`,
  };
}

export function standaloneReconnectHub(): ProbeHubStatus {
  const st = getState();
  const status = standaloneGetHubStatus();
  if (status.activeBackend !== 'none') {
    st.status = {
      ...status,
      connectionState: 'connected',
      lastPushAt: new Date().toISOString(),
      lastError: '',
      wsReconnectCount: status.wsReconnectCount + 1,
    };
  }
  return deepClone(st.status);
}

export function standaloneRotateHubTokens(confirm: boolean): RotateHubTokensResult {
  if (!confirm) {
    throw new Error('Explicit confirmation is required to rotate probe hub secrets');
  }
  const st = getState();
  st.tokenRev += 1;
  st.config.writeSecretRef = `vault://probe/hub_write_master_v${st.tokenRev}`;
  st.config.readSecretRef = `vault://probe/hub_read_token_v${st.tokenRev}`;
  const status = standaloneReconnectHub();
  return {
    ok: true,
    writeSecretRef: st.config.writeSecretRef,
    readSecretRef: st.config.readSecretRef,
    redeployedHosts: st.frames.size,
    warnings: [],
    message: `Rotated HMAC write master & read token (rev ${st.tokenRev}) and reconnected WS receiver`,
    status,
  };
}

export function standaloneDeployProbeToHosts(
  req: DeployProbeToHostsRequest,
): DeployProbeToHostsResult {
  const st = getState();
  const ids = Array.isArray(req.hostIds) ? req.hostIds.filter(Boolean) : [];
  if (ids.length === 0) throw new Error('Select at least one host to deploy probe agent');
  const now = new Date().toISOString();
  const results = ids.map((hostId) => {
    if (!st.frames.has(hostId)) {
      st.frames.set(hostId, {
        hostId,
        reportedAt: now,
        online: true,
        uptimeSec: 3600,
        cpuPct: 12,
        memUsedMb: 256,
        memTotalMb: 2048,
        swapUsedMb: 0,
        diskUsedPct: 15,
        netRxBps: 512 * 1024,
        netTxBps: 640 * 1024,
        monthRxBytes: 12 * GIB,
        monthTxBytes: 18 * GIB,
        carrierRttMs: { CT: 45, CU: 42, CM: 51 },
        lossPct: 0,
        agentVersion: 'cfsm-1.4.2',
        sparkline: buildSparkline(45, 42, 51, 12),
      });
    }
    return {
      hostId,
      ok: true,
      message: 'Installed lightweight probe agent with derived per-host HMAC write token',
    };
  });
  return {
    total: results.length,
    succeeded: results.length,
    failed: 0,
    results,
    message: `Deployed probe agent to ${results.length}/${results.length} host(s)`,
  };
}

const CFSM_BASE_PERMISSIONS: CloudflareTokenPermission[] = [
  {
    key: 'workers_scripts',
    type: 'edit',
    labelZh: 'Workers 脚本编辑',
    labelEn: 'Workers Scripts (Edit)',
    reasonZh: '用于发布 CF-Server-Monitor Worker 服务与内置前端资源',
    reasonEn: 'Deploys the CF-Server-Monitor Worker script and bundled frontend assets',
  },
  {
    key: 'd1',
    type: 'edit',
    labelZh: 'D1 数据库编辑',
    labelEn: 'D1 Database (Edit)',
    reasonZh: '用于自动创建并绑定探针面板所需的 D1 SQLite 数据库',
    reasonEn: 'Creates and binds the D1 SQLite database used by the monitor panel',
  },
  {
    key: 'workers_routes',
    type: 'edit',
    labelZh: 'Workers 路由编辑',
    labelEn: 'Workers Routes (Edit)',
    reasonZh: '用于配置 Worker 访问路由与自定义域绑定',
    reasonEn: 'Configures Worker routes and custom domain bindings',
  },
  {
    key: 'account_settings',
    type: 'read',
    labelZh: '账户设置只读',
    labelEn: 'Account Settings (Read)',
    reasonZh: '用于读取目标 Cloudflare 账户 ID 与 workers.dev 子域名',
    reasonEn: 'Reads your Cloudflare Account ID and workers.dev subdomain',
  },
];

const CFSM_CUSTOM_DOMAIN_PERMISSIONS: CloudflareTokenPermission[] = [
  {
    key: 'zone',
    type: 'read',
    labelZh: '域名区域只读',
    labelEn: 'Zone (Read)',
    reasonZh: '用于列举账号下可绑定的自定义域名区域',
    reasonEn: 'Lists available domain zones in your Cloudflare account',
  },
  {
    key: 'dns',
    type: 'edit',
    labelZh: 'DNS 记录编辑',
    labelEn: 'DNS (Edit)',
    reasonZh: '用于自动为自定义域名创建 Worker 绑定记录',
    reasonEn: 'Automatically creates the Worker Custom Domain DNS record',
  },
];

export function standaloneGetCloudflareTokenTemplate(
  includeCustomDomain = false,
): CloudflareTokenTemplate {
  const name = 'RouteHelm-CF-Server-Monitor-Deploy';
  const permissions: CloudflareTokenPermission[] = includeCustomDomain
    ? [...CFSM_BASE_PERMISSIONS, ...CFSM_CUSTOM_DOMAIN_PERMISSIONS]
    : [...CFSM_BASE_PERMISSIONS];
  const groupKeys = JSON.stringify(permissions.map((p) => ({ key: p.key, type: p.type })));
  const url =
    `https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=${encodeURIComponent(groupKeys)}` +
    `&accountId=*&zoneId=all&name=${encodeURIComponent(name)}`;
  return {
    url,
    name,
    includeCustomDomain,
    permissions: deepClone(permissions),
  };
}

export function standaloneVerifyCloudflareToken(apiToken: string): VerifyCloudflareTokenResult {
  const token = (apiToken || '').trim();
  if (!token) {
    return {
      valid: false,
      status: 'missing',
      accounts: [],
      zones: [],
      hasCustomDomainPerm: false,
      error: 'Cloudflare API Token is required',
    };
  }
  if (token.toLowerCase() === 'invalid' || token.length < 6) {
    return {
      valid: false,
      status: 'invalid',
      accounts: [],
      zones: [],
      hasCustomDomainPerm: false,
      error: 'Token verification failed against Cloudflare /user/tokens/verify',
    };
  }
  return {
    valid: true,
    status: 'active',
    accounts: [
      {
        id: 'demo-cf-acct-01',
        name: 'RouteHelm Demo Account',
        workersSubdomain: 'demo',
      },
    ],
    zones: [
      {
        id: 'demo-zone-01',
        name: 'example.com',
        status: 'active',
      },
    ],
    hasCustomDomainPerm: true,
  };
}

export function standaloneDeployCFServerMonitor(
  req: DeployCFServerMonitorRequest,
): DeployCFServerMonitorResult {
  const st = getState();
  const hasToken = Boolean(
    req.apiToken?.trim() || req.tokenSecretRef?.trim() || st.config.cfTokenSecretRef,
  );
  if (!hasToken) {
    throw new Error('Cloudflare API Token is required');
  }
  const accountId = (req.accountId || st.config.cfAccountId || 'demo-cf-acct-01').trim();
  const workerName = (req.workerName || DEFAULT_CFSM_WORKER_NAME).trim() || DEFAULT_CFSM_WORKER_NAME;
  const workersDevUrl = `https://${workerName}.demo.workers.dev`;
  const customDomainRaw = (req.customDomain || '').trim();
  const panelUrl = customDomainRaw ? normalizeEndpointUrl(customDomainRaw) : workersDevUrl;
  const d1DatabaseId = st.config.d1DatabaseId || 'demo-d1-db-0001';
  const apiSecretRef = 'vault://probe/cfsm_api_secret';
  const keepDeployToken = Boolean(req.keepDeployToken);
  const deployTokenRef = keepDeployToken
    ? req.tokenSecretRef?.trim() || st.config.cfTokenSecretRef || 'vault://probe/cf_deploy_token'
    : '';
  const requestedThemeUrl =
    typeof req.themeUrl === 'string' && req.themeUrl.trim() !== ''
      ? req.themeUrl.trim()
      : (st.config.defaultThemeUrl || '').trim();
  if (requestedThemeUrl) {
    st.activeThemeUrl = requestedThemeUrl;
  }

  st.config = {
    ...st.config,
    mode: 'cfsm',
    endpoint: panelUrl,
    apiSecretRef,
    d1DatabaseId,
    cfAccountId: accountId,
    cfWorkerName: workerName,
    cfWorkerUrl: workersDevUrl,
    cfCustomDomain: customDomainRaw,
    cfTokenSecretRef: deployTokenRef,
  };

  const now = new Date().toISOString();
  st.status = {
    ...standaloneGetHubStatus(),
    configuredMode: 'cfsm',
    activeBackend: 'cfsm',
    activeEndpoint: panelUrl,
    panelUrl,
    connectionState: 'connected',
    lastPushAt: now,
    lastError: '',
    hasApiSecret: true,
    hasDeployToken: Boolean(deployTokenRef),
    protocol: 'cfsm',
  };

  return {
    ok: true,
    panelUrl,
    workersDevUrl,
    workerName,
    accountId,
    d1DatabaseId,
    apiSecretRef,
    ...(deployTokenRef ? { deployTokenRef } : {}),
    customDomainBound: Boolean(customDomainRaw),
    autoDiscoveryEnabled: true,
    healthOk: true,
    ...(requestedThemeUrl ? { appliedThemeUrl: requestedThemeUrl } : {}),
    message: `Deployed CF-Server-Monitor (${workerName}) and connected to ${panelUrl}`,
    status: deepClone(st.status),
  };
}

export function standaloneConnectCFServerMonitor(
  req: ConnectCFServerMonitorRequest,
): ConnectCFServerMonitorResult {
  const st = getState();
  const rawUrl = (req.panelUrl || '').trim();
  if (!rawUrl || (!rawUrl.startsWith('http://') && !rawUrl.startsWith('https://'))) {
    throw new Error('panelUrl must start with http:// or https://');
  }
  const panelUrl = normalizeEndpointUrl(rawUrl);
  const apiSecretRef = req.apiSecret?.trim()
    ? 'vault://probe/cfsm_api_secret'
    : st.config.apiSecretRef || '';
  const appPasswordRef = req.appPassword?.trim()
    ? 'vault://probe/cfsm_app_password'
    : st.config.appPasswordRef || '';

  st.config = {
    ...st.config,
    mode: 'cfsm',
    endpoint: panelUrl,
    ...(apiSecretRef ? { apiSecretRef } : {}),
    ...(appPasswordRef ? { appPasswordRef } : {}),
  };

  const now = new Date().toISOString();
  const list = Array.from(st.frames.values());
  const onlineCount = list.filter((f) => f.online).length;
  st.status = {
    ...standaloneGetHubStatus(),
    configuredMode: 'cfsm',
    activeBackend: 'cfsm',
    activeEndpoint: panelUrl,
    panelUrl,
    connectionState: 'connected',
    lastPushAt: now,
    lastError: '',
    hasApiSecret: Boolean(apiSecretRef),
    hasDeployToken: Boolean(st.config.cfTokenSecretRef),
    protocol: 'cfsm',
  };

  return {
    ok: true,
    panelUrl,
    ...(apiSecretRef ? { apiSecretRef } : {}),
    latencyMs: 32,
    serverCount: list.length,
    onlineCount,
    authMode: appPasswordRef ? 'app_password' : apiSecretRef ? 'api_secret' : 'public',
    message: `Connected to CF-Server-Monitor at ${panelUrl}`,
    status: deepClone(st.status),
  };
}

export function standaloneClearDeployCFToken(): ClearDeployCFTokenResult {
  const st = getState();
  const clearedCount = st.config.cfTokenSecretRef ? 1 : 0;
  st.config = {
    ...st.config,
    cfTokenSecretRef: '',
  };
  st.status = {
    ...standaloneGetHubStatus(),
    hasDeployToken: false,
  };
  return {
    ok: true,
    clearedCount,
    message:
      clearedCount > 0
        ? 'Cleared local temporary Cloudflare deploy token'
        : 'No temporary Cloudflare deploy token stored locally',
  };
}

const STANDALONE_HOST_LABELS: Record<
  string,
  {
    name: string;
    ip: string;
    os: string;
    arch: string;
    region: string;
    provider: string;
    tags: string[];
    nodeCount: number;
    cpuCores: number;
    diskTotalGb: number;
    diskUsedGb: number;
  }
> = {
  'jp-tokyo-01': {
    name: 'Tokyo Edge 01',
    ip: '203.0.113.42',
    os: 'Debian 12',
    arch: 'amd64',
    region: 'JP',
    provider: 'DemoCloud',
    tags: ['直连', '探针在线', '解锁流媒体'],
    nodeCount: 2,
    cpuCores: 2,
    diskTotalGb: 40,
    diskUsedGb: 8,
  },
  'sg-bgp-02': {
    name: 'Singapore BGP 02',
    ip: '198.51.100.18',
    os: 'Ubuntu 24.04',
    arch: 'amd64',
    region: 'SG',
    provider: 'DemoCloud',
    tags: ['中转', '探针在线'],
    nodeCount: 3,
    cpuCores: 4,
    diskTotalGb: 80,
    diskUsedGb: 25,
  },
  'us-lax-03': {
    name: 'LA Backup 03',
    ip: '198.51.100.31',
    os: 'Debian 12',
    arch: 'arm64',
    region: 'US',
    provider: 'DemoCloud',
    tags: ['备用', '探针在线'],
    nodeCount: 1,
    cpuCores: 2,
    diskTotalGb: 50,
    diskUsedGb: 7,
  },
  'bad-vps-04': {
    name: 'Quota Warn 04',
    ip: '198.51.100.44',
    os: 'Ubuntu 22.04',
    arch: 'amd64',
    region: 'HK',
    provider: 'DemoCloud',
    tags: ['告警', '探针在线'],
    nodeCount: 1,
    cpuCores: 1,
    diskTotalGb: 20,
    diskUsedGb: 17,
  },
};

export function standaloneListPanelServers(): CFPanelServerDTO[] {
  const st = getState();
  const boundList = Array.from(st.frames.values()).map((frame) => {
    const meta = STANDALONE_HOST_LABELS[frame.hostId];
    const memPct =
      frame.memTotalMb > 0 ? Math.round((frame.memUsedMb / frame.memTotalMb) * 1000) / 10 : 0;
    const binding = st.serverBindings.get(frame.hostId);
    return normalizeCFPanelServerDTO({
      serverId: frame.hostId,
      name: meta?.name ?? frame.hostId,
      ip: meta?.ip,
      os: meta?.os ?? 'Linux',
      arch: meta?.arch ?? 'amd64',
      agentVersion: frame.agentVersion || 'v1.1.4',
      online: frame.online,
      cpuPct: frame.cpuPct,
      memPct,
      memUsedMb: frame.memUsedMb,
      memTotalMb: frame.memTotalMb,
      diskUsedPct: frame.diskUsedPct,
      netInSpeed: frame.netRxBps,
      netOutSpeed: frame.netTxBps,
      lastUpdated: frame.reportedAt,
      boundHostId: binding?.hostId ?? frame.hostId,
      boundHostName: binding?.hostName ?? meta?.name ?? frame.hostId,
      uptimeSec: frame.uptimeSec,
      monthRxBytes: frame.monthRxBytes,
      monthTxBytes: frame.monthTxBytes,
      lossPct: frame.lossPct,
      carrierRttMs: frame.carrierRttMs,
      region: meta?.region,
      provider: meta?.provider,
      tags: meta?.tags,
      nodeCount: meta?.nodeCount,
      cpuCores: meta?.cpuCores,
      diskTotalGb: meta?.diskTotalGb,
      diskUsedGb: meta?.diskUsedGb,
    });
  });

  const externalList = st.externalServers.map((srv) => {
    const binding = st.serverBindings.get(srv.serverId);
    return normalizeCFPanelServerDTO({
      ...srv,
      ...(binding
        ? {
            boundHostId: binding.hostId,
            boundHostName: binding.hostName,
          }
        : {}),
    });
  });

  return [...boundList, ...externalList];
}

export const STANDALONE_CFSM_THEMES: CFSMThemeEntry[] = CFSM_BUILTIN_THEME_CATALOG;

const BUNDLED_THEME_IDS: string[] = STANDALONE_CFSM_THEMES.filter((t) => t.bundled).map((t) => t.id);
const BUNDLED_THEME_SET = new Set<string>(BUNDLED_THEME_IDS);

function findStandaloneThemeByUrl(themeUrl: string): CFSMThemeEntry | undefined {
  const clean = themeUrl.trim();
  if (!clean) {
    return STANDALONE_CFSM_THEMES.find((t) => t.id === 'official-default');
  }
  return STANDALONE_CFSM_THEMES.find((t) => t.themeUrl === clean);
}

function findStandaloneThemeById(themeId: string): CFSMThemeEntry | undefined {
  const canonical = resolveCanonicalCFSMThemeId(themeId);
  return STANDALONE_CFSM_THEMES.find((t) => t.id === canonical);
}

const DEFAULT_STANDALONE_THEME =
  STANDALONE_CFSM_THEMES.find((t) => t.id === 'sao') ?? STANDALONE_CFSM_THEMES[0];

function resolveStandaloneActiveLocalTheme(st: StandaloneProbeState): {
  activeThemeId: string;
  activeThemeUrl: string;
  themeSource: 'bundled' | 'cached' | 'remote' | 'official';
} {
  if (st.configuredTheme === 'sync' || !st.configuredTheme) {
    const cloudEntry = findStandaloneThemeByUrl(st.activeThemeUrl);
    if (cloudEntry && cloudEntry.bundled) {
      return {
        activeThemeId: cloudEntry.id,
        activeThemeUrl: cloudEntry.themeUrl,
        themeSource: 'bundled',
      };
    }
    return {
      activeThemeId: 'sao',
      activeThemeUrl: st.activeThemeUrl || DEFAULT_STANDALONE_THEME?.themeUrl || '',
      themeSource: 'bundled',
    };
  }
  const canonical = resolveCanonicalCFSMThemeId(st.localThemeId || st.configuredTheme);
  if (BUNDLED_THEME_SET.has(canonical)) {
    const entry = findStandaloneThemeById(canonical);
    return {
      activeThemeId: canonical,
      activeThemeUrl: st.localThemeUrl || entry?.themeUrl || '',
      themeSource: 'bundled',
    };
  }
  return {
    activeThemeId: 'sao',
    activeThemeUrl: st.localThemeUrl || DEFAULT_STANDALONE_THEME?.themeUrl || '',
    themeSource: 'bundled',
  };
}

export function standaloneGetLocalPanelInfo(): LocalPanelInfoDTO {
  const st = getState();
  const resolved = resolveStandaloneActiveLocalTheme(st);
  return deepClone(
    normalizeLocalPanelInfo({
      baseUrl: '',
      token: '',
      iframeUrl: `/__cfsm_preview/${resolved.activeThemeId}/?v=${st.localRevision}`,
      activeThemeId: resolved.activeThemeId,
      activeThemeUrl: resolved.activeThemeUrl,
      configuredTheme: st.configuredTheme || 'sync',
      siteTitle: st.siteTitle || '',
      themeSource: resolved.themeSource,
      bundledThemes: [...BUNDLED_THEME_IDS],
      cachedThemes: Array.from(st.cachedThemes),
      revision: st.localRevision,
    }),
  );
}

function mirrorStandaloneThemeOptions(
  themeId: string,
  options: Record<string, unknown>,
): void {
  if (typeof window === 'undefined' || typeof window.localStorage === 'undefined') return;
  try {
    const storageKey = 'rh-cfsm-standalone-theme-options';
    const existingRaw = window.localStorage.getItem(storageKey);
    const parsed: unknown = existingRaw ? JSON.parse(existingRaw) : {};
    const map =
      parsed && typeof parsed === 'object' && !Array.isArray(parsed)
        ? (parsed as Record<string, unknown>)
        : {};
    map[themeId] = deepClone(options);
    window.localStorage.setItem(storageKey, JSON.stringify(map));
  } catch {
    void 0;
  }
}

export function standaloneSetLocalCFSMTheme(
  req: SetLocalCFSMThemeRequest,
): SetLocalCFSMThemeResult {
  const st = getState();
  const rawThemeId = (req.themeId ?? '').trim().toLowerCase();
  const rawThemeUrl = (req.themeUrl ?? '').trim();
  let notice = '';

  if (rawThemeUrl && !/^https?:\/\//i.test(rawThemeUrl)) {
    throw new Error('themeUrl must be empty or a valid http(s):// URL');
  }

  if (rawThemeId === 'sync') {
    st.configuredTheme = 'sync';
    st.localThemeUrl = '';
    const synced = findStandaloneThemeByUrl(st.activeThemeUrl);
    st.localThemeId = synced && synced.bundled ? synced.id : 'sao';
    notice = 'Local probe panel set to follow cloud theme';
  } else if (rawThemeId && rawThemeId !== 'custom') {
    const canonical = resolveCanonicalCFSMThemeId(rawThemeId);
    const matched = findStandaloneThemeById(canonical);
    st.configuredTheme = canonical;
    st.localThemeUrl = rawThemeUrl || matched?.themeUrl || '';
    if (matched && matched.bundled) {
      st.localThemeId = matched.id;
      notice = `Switched local probe panel to ${matched.name}`;
    } else if (BUNDLED_THEME_SET.has(canonical)) {
      st.localThemeId = canonical;
      notice = `Switched local probe panel to ${canonical}`;
    } else {
      st.localThemeId = 'sao';
      notice = matched
        ? `${matched.name} requires Go runtime disk-cache download; showing SAO in standalone preview`
        : 'Theme is not bundled in standalone preview; showing SAO';
    }
  } else if (req.themeUrl !== undefined) {
    if (!rawThemeUrl) {
      st.configuredTheme = 'sao';
      st.localThemeId = 'sao';
      st.localThemeUrl = DEFAULT_STANDALONE_THEME?.themeUrl || '';
      notice = 'Switched local probe panel to SAO';
    } else {
      const matched = findStandaloneThemeByUrl(rawThemeUrl);
      if (matched && matched.bundled) {
        st.configuredTheme = matched.id;
        st.localThemeId = matched.id;
        st.localThemeUrl = matched.themeUrl;
        notice = `Switched local probe panel to ${matched.name}`;
      } else {
        st.configuredTheme = matched ? matched.id : 'custom';
        st.localThemeId = 'sao';
        st.localThemeUrl = rawThemeUrl;
        notice = matched
          ? `${matched.name} requires Go runtime disk-cache download; showing SAO in standalone preview`
          : 'Custom remote theme URL requires Go runtime; showing SAO in standalone preview';
      }
    }
  }

  if (typeof req.siteTitle === 'string') {
    st.siteTitle = req.siteTitle.trim();
  }
  if (req.themeOptions && typeof req.themeOptions === 'object' && !Array.isArray(req.themeOptions)) {
    st.themeOptions = deepClone(req.themeOptions);
    mirrorStandaloneThemeOptions(
      resolveStandaloneActiveLocalTheme(st).activeThemeId,
      req.themeOptions,
    );
  }
  if (req.persist !== false) {
    st.config = {
      ...st.config,
      dashboardTheme: st.configuredTheme,
      localThemeUrl: st.localThemeUrl,
    };
  }

  st.localRevision += 1;
  return {
    applied: true,
    info: standaloneGetLocalPanelInfo(),
    downloadedFiles: 0,
    message: notice || 'Updated local CFSM theme',
  };
}

function resolveThemeName(themeUrl: string): string {
  const clean = themeUrl.trim();
  if (!clean) return 'Official Default';
  const match = STANDALONE_CFSM_THEMES.find((t) => t.themeUrl === clean);
  if (match) return match.name;
  try {
    const u = new URL(clean);
    const parts = u.pathname.split('/').filter(Boolean);
    return parts[parts.length - 2] || parts[parts.length - 1] || u.hostname;
  } catch {
    return 'Custom Theme';
  }
}

export function standaloneListCFSMThemes(): CFSMThemeState {
  const st = getState();
  const panelUrl = normalizeEndpointUrl(
    st.config.endpoint || st.config.cfCustomDomain || st.config.cfWorkerUrl,
  );
  return deepClone(
    normalizeCFSMThemeState({
      panelUrl,
      activeThemeUrl: st.activeThemeUrl,
      activeThemeName: resolveThemeName(st.activeThemeUrl),
      siteTitle: st.siteTitle,
      themeOptions: deepClone(st.themeOptions),
      themes: deepClone(STANDALONE_CFSM_THEMES),
      catalogSource: 'builtin',
      defaultThemeUrl: st.config.defaultThemeUrl || '',
      canManage: Boolean(panelUrl && st.config.apiSecretRef),
    }),
  );
}

export function standaloneApplyCFSMTheme(req: ApplyCFSMThemeRequest): ApplyCFSMThemeResult {
  const st = getState();
  const themeUrl = (req.themeUrl || '').trim();
  if (themeUrl && !/^https?:\/\//i.test(themeUrl)) {
    throw new Error('themeUrl must be empty or a valid http(s):// URL');
  }
  st.activeThemeUrl = themeUrl;
  st.localRevision += 1;
  if (typeof req.siteTitle === 'string') {
    st.siteTitle = req.siteTitle.trim();
  }
  if (req.themeOptions && typeof req.themeOptions === 'object' && !Array.isArray(req.themeOptions)) {
    st.themeOptions = deepClone(req.themeOptions);
    mirrorStandaloneThemeOptions(
      resolveStandaloneActiveLocalTheme(st).activeThemeId,
      req.themeOptions,
    );
  }
  let defaultSaved = false;
  if (req.saveAsDefault) {
    st.config = {
      ...st.config,
      defaultThemeUrl: themeUrl,
    };
    defaultSaved = true;
  }
  const activeThemeName = resolveThemeName(themeUrl);
  return {
    ok: true,
    activeThemeUrl: themeUrl,
    activeThemeName,
    defaultSaved,
    message: `Applied cloud web theme: ${activeThemeName}`,
  };
}

export function standalonePreviewCFSMTheme(themeUrl: string): PreviewCFSMThemeResult {
  const st = getState();
  const cleanUrl = (themeUrl || '').trim();
  if (cleanUrl && !/^https?:\/\//i.test(cleanUrl)) {
    throw new Error('themeUrl must be empty or a valid http(s):// URL');
  }
  const panelUrl = normalizeEndpointUrl(
    st.config.endpoint || st.config.cfCustomDomain || st.config.cfWorkerUrl || 'https://cf-server-monitor.demo.workers.dev',
  );
  const previewUrl = cleanUrl
    ? `${panelUrl}/?theme_url=${encodeURIComponent(cleanUrl)}`
    : panelUrl;
  return {
    ok: true,
    previewUrl,
    themeUrl: cleanUrl,
    message: 'Generated cloud theme preview URL',
  };
}

export function standaloneAdoptPanelServer(req: AdoptPanelServerRequest): AdoptPanelServerResult {
  const st = getState();
  const serverId = (req.serverId || '').trim();
  if (!serverId) {
    throw new Error('serverId is required');
  }
  const existingHostId = (req.hostId || '').trim();
  if (existingHostId) {
    const label = STANDALONE_HOST_LABELS[existingHostId]?.name || req.name?.trim() || existingHostId;
    st.serverBindings.set(serverId, { hostId: existingHostId, hostName: label });
    return {
      ok: true,
      action: 'linked',
      hostId: existingHostId,
      hostName: label,
      serverId,
      message: `Linked panel server ${serverId} to host ${label}`,
    };
  }
  const slug =
    serverId
      .toLowerCase()
      .replace(/[^a-z0-9-]+/g, '-')
      .replace(/^-+|-+$/g, '') || `panel-${Date.now()}`;
  const hostName = req.name?.trim() || serverId;
  st.serverBindings.set(serverId, { hostId: slug, hostName });
  return {
    ok: true,
    action: 'adopted',
    hostId: slug,
    hostName,
    serverId,
    message: `Adopted panel server ${hostName} as monitored host (${slug})`,
  };
}
