// Wave 21 Canonical Contract Lock: Dual-Mode Probe Hub & Real-Time Telemetry
// Aligned 1:1 with Go internal/probe/*, internal/config/settings.go, and ProbeService RPCs.

export type ProbeHubMode = 'auto' | 'cloudflare' | 'cfsm' | 'host' | 'disabled';

export type ProbeActiveBackend = 'cloudflare' | 'cfsm' | 'host' | 'none';

export type ProbeHubProtocol = 'cfsm' | 'legacy';

export type MonitorDashboardLayout = 'cards' | 'compact' | 'table' | 'atlas';

export const MONITOR_DASHBOARD_LAYOUTS: MonitorDashboardLayout[] = [
  'cards',
  'compact',
  'table',
  'atlas',
];

export type MonitorDashboardTheme = 'sync' | 'routehelm' | 'lumina' | 'horizon' | 'atlas' | 'crt';

export const MONITOR_DASHBOARD_THEMES: MonitorDashboardTheme[] = [
  'sync',
  'routehelm',
  'lumina',
  'horizon',
  'atlas',
  'crt',
];

export type ProbeConnectionState =
  | 'connected'
  | 'connecting'
  | 'fallback_http'
  | 'disconnected'
  | 'disabled';

export const PROBE_HUB_MODES: ProbeHubMode[] = ['auto', 'cloudflare', 'cfsm', 'host', 'disabled'];

export const DEFAULT_PROBE_WORKER_NAME = 'routehelm-probe-hub';
export const DEFAULT_CFSM_WORKER_NAME = 'cf-server-monitor';
export const DEFAULT_PROBE_FALLBACK_PORT = 19080;
export const DEFAULT_MONTHLY_QUOTA_WARN_PCT = 95;

export interface ProbeHubSettings {
  mode: ProbeHubMode;
  endpoint?: string;
  apiSecretRef?: string;
  appPasswordRef?: string;
  d1DatabaseId?: string;
  defaultThemeUrl?: string;
  dashboardLayout?: MonitorDashboardLayout;
  dashboardTheme?: MonitorDashboardTheme;
  cfAccountId?: string;
  cfTokenSecretRef?: string;
  cfWorkerName?: string;
  cfWorkerUrl?: string;
  cfCustomDomain?: string;
  fallbackHostId?: string;
  fallbackPublicBaseUrl?: string;
  fallbackPort?: number;
  writeSecretRef?: string;
  readSecretRef?: string;
  autoLinkSubscriptions?: boolean;
  monthlyQuotaWarnPct?: number;
}

export function defaultProbeHubSettings(): ProbeHubSettings {
  return {
    mode: 'auto',
    endpoint: '',
    apiSecretRef: '',
    appPasswordRef: '',
    d1DatabaseId: '',
    defaultThemeUrl: '',
    dashboardLayout: 'cards',
    dashboardTheme: 'sync',
    cfAccountId: '',
    cfTokenSecretRef: '',
    cfWorkerName: DEFAULT_PROBE_WORKER_NAME,
    cfWorkerUrl: '',
    cfCustomDomain: '',
    fallbackHostId: '',
    fallbackPublicBaseUrl: '',
    fallbackPort: DEFAULT_PROBE_FALLBACK_PORT,
    writeSecretRef: '',
    readSecretRef: '',
    autoLinkSubscriptions: true,
    monthlyQuotaWarnPct: DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  };
}

export interface CarrierRttMs {
  CT: number;
  CU: number;
  CM: number;
}

export interface TelemetrySparklinePoint {
  ts: string;
  CT: number;
  CU: number;
  CM: number;
  cpuPct?: number;
  rxBps?: number;
  txBps?: number;
}

export interface HostTelemetryFrame {
  hostId: string;
  reportedAt: string;
  online: boolean;
  uptimeSec: number;
  cpuPct: number;
  memUsedMb: number;
  memTotalMb: number;
  swapUsedMb: number;
  diskUsedPct: number;
  netRxBps: number;
  netTxBps: number;
  monthRxBytes: number;
  monthTxBytes: number;
  carrierRttMs: CarrierRttMs;
  lossPct: number;
  agentVersion: string;
  sparkline: TelemetrySparklinePoint[];
}

export interface ProbeHubStatus {
  configuredMode: ProbeHubMode;
  activeBackend: ProbeActiveBackend;
  activeEndpoint: string;
  connectionState: ProbeConnectionState;
  lastPushAt: string;
  onlineHosts: number;
  totalHosts: number;
  lastError: string;
  wsReconnectCount: number;
  panelUrl?: string;
  hasApiSecret?: boolean;
  hasDeployToken?: boolean;
  protocol?: ProbeHubProtocol;
}

export interface CloudflareTokenPermission {
  key: string;
  type: string;
  labelZh: string;
  labelEn: string;
  reasonZh: string;
  reasonEn: string;
}

export interface CloudflareTokenTemplate {
  url: string;
  name: string;
  includeCustomDomain: boolean;
  permissions: CloudflareTokenPermission[];
}

export interface CloudflareAccountInfo {
  id: string;
  name: string;
  workersSubdomain?: string;
}

export interface CloudflareZoneInfo {
  id: string;
  name: string;
  status: string;
}

export interface VerifyCloudflareTokenResult {
  valid: boolean;
  status: string;
  accounts: CloudflareAccountInfo[];
  zones: CloudflareZoneInfo[];
  hasCustomDomainPerm: boolean;
  error?: string;
}

export interface DeployCFServerMonitorRequest {
  apiToken?: string;
  tokenSecretRef?: string;
  accountId?: string;
  workerName?: string;
  customDomain?: string;
  apiSecret?: string;
  keepDeployToken?: boolean;
  themeUrl?: string;
}

export interface DeployCFServerMonitorResult {
  ok: boolean;
  panelUrl: string;
  workersDevUrl?: string;
  workerName: string;
  accountId: string;
  d1DatabaseId: string;
  apiSecretRef: string;
  deployTokenRef?: string;
  customDomainBound: boolean;
  customDomainWarning?: string;
  autoDiscoveryEnabled: boolean;
  healthOk: boolean;
  appliedThemeUrl?: string;
  message: string;
  status?: ProbeHubStatus;
}

export interface ConnectCFServerMonitorRequest {
  panelUrl: string;
  apiSecret?: string;
  appPassword?: string;
}

export interface ConnectCFServerMonitorResult {
  ok: boolean;
  panelUrl: string;
  apiSecretRef?: string;
  latencyMs: number;
  serverCount: number;
  onlineCount: number;
  authMode: string;
  message: string;
  status?: ProbeHubStatus;
}

export interface ClearDeployCFTokenResult {
  ok: boolean;
  clearedCount: number;
  message: string;
}

export interface CFPanelServerDTO {
  serverId: string;
  name: string;
  ip?: string;
  os?: string;
  arch?: string;
  agentVersion?: string;
  online: boolean;
  cpuPct: number;
  memPct: number;
  memUsedMb: number;
  memTotalMb: number;
  diskUsedPct: number;
  netInSpeed: number;
  netOutSpeed: number;
  lastUpdated: string;
  boundHostId?: string;
  boundHostName?: string;
  uptimeSec?: number;
  monthRxBytes?: number;
  monthTxBytes?: number;
  lossPct?: number;
  carrierRttMs?: CarrierRttMs;
  region?: string;
  provider?: string;
  tags?: string[];
  nodeCount?: number;
  cpuCores?: number;
  diskTotalGb?: number;
  diskUsedGb?: number;
}

export type CFSMThemeSource = 'panel' | 'github' | 'builtin';

export interface CFSMThemeEntry {
  id: string;
  name: string;
  author?: string;
  repoUrl?: string;
  branch?: string;
  themeUrl: string;
  description?: string;
  tags?: string[];
  official?: boolean;
  source: CFSMThemeSource | string;
}

export interface CFSMThemeState {
  panelUrl: string;
  activeThemeUrl: string;
  activeThemeName: string;
  siteTitle?: string;
  themeOptions?: Record<string, unknown>;
  themes: CFSMThemeEntry[];
  catalogSource: string;
  defaultThemeUrl?: string;
  canManage: boolean;
  warning?: string;
}

export interface ApplyCFSMThemeRequest {
  themeUrl: string;
  siteTitle?: string;
  themeOptions?: Record<string, unknown>;
  saveAsDefault?: boolean;
}

export interface ApplyCFSMThemeResult {
  ok: boolean;
  activeThemeUrl: string;
  activeThemeName: string;
  defaultSaved: boolean;
  message: string;
}

export interface PreviewCFSMThemeResult {
  ok: boolean;
  previewUrl: string;
  themeUrl: string;
  message: string;
}

export interface AdoptPanelServerRequest {
  serverId: string;
  hostId?: string;
  name?: string;
  ip?: string;
  os?: string;
}

export interface AdoptPanelServerResult {
  ok: boolean;
  action: 'adopted' | 'linked';
  hostId: string;
  hostName: string;
  serverId: string;
  message: string;
}

export interface ProbeTelemetryEvent {
  status: ProbeHubStatus;
  frames: HostTelemetryFrame[];
  deltaHostId?: string;
  eventType:
    | 'snapshot_init'
    | 'telemetry_delta'
    | 'history_backfill'
    | 'host_offline'
    | 'status_change'
    | string;
  seq?: number;
  panelServers?: CFPanelServerDTO[];
  panelServersUpdatedAt?: string;
  prunedHostIds?: string[];
}

export interface MonitorSnapshotDTO {
  status: ProbeHubStatus;
  frames: HostTelemetryFrame[];
  panelServers: CFPanelServerDTO[];
  panelServersUpdatedAt?: string;
  panelServersStale: boolean;
  syncing: boolean;
  activeThemeName?: string;
  activeThemeUrl?: string;
  siteTitle?: string;
  seq: number;
}

export interface DeployCloudflareHubRequest {
  accountId: string;
  /** Transient plaintext API token; encrypted into Vault as vault://probe/... and never logged or stored in SQLite/settings. */
  apiToken?: string;
  tokenSecretRef?: string;
  workerName?: string;
  customDomain?: string;
}

export interface DeployCloudflareHubResult {
  ok: boolean;
  workerUrl: string;
  healthOk: boolean;
  writeSecretRef?: string;
  readSecretRef?: string;
  tokenSecretRef?: string;
  message: string;
  status?: ProbeHubStatus;
}

export interface DeployHostHubRequest {
  hostId: string;
  publicBaseUrl?: string;
  port?: number;
  confirmCaddyInit: boolean;
}

export interface DeployHostHubResult {
  ok: boolean;
  endpoint: string;
  healthOk: boolean;
  caddyConfigured: boolean;
  writeSecretRef?: string;
  readSecretRef?: string;
  message: string;
  status?: ProbeHubStatus;
}

export interface TestHubConnectionResult {
  ok: boolean;
  activeBackend: ProbeActiveBackend;
  endpoint: string;
  latencyMs: number;
  onlineHosts: number;
  message: string;
  error?: string;
}

export interface RotateHubTokensResult {
  ok: boolean;
  writeSecretRef: string;
  readSecretRef: string;
  redeployedHosts?: number;
  warnings?: string[];
  message: string;
  status?: ProbeHubStatus;
}

export interface DeployProbeToHostsRequest {
  hostIds: string[];
}

export interface HostProbeDeployItem {
  hostId: string;
  hostName?: string;
  ok: boolean;
  message?: string;
  error?: string;
}

export interface DeployProbeToHostsResult {
  total: number;
  succeeded: number;
  failed: number;
  results: HostProbeDeployItem[];
  message: string;
}

/** Normalize Go-serialized HostTelemetryFrame so nil slices/structs never throw in UI code. */
export function normalizeHostTelemetryFrame(raw: HostTelemetryFrame): HostTelemetryFrame {
  return {
    ...raw,
    online: Boolean(raw.online),
    uptimeSec: typeof raw.uptimeSec === 'number' ? raw.uptimeSec : 0,
    cpuPct: typeof raw.cpuPct === 'number' ? raw.cpuPct : 0,
    memUsedMb: typeof raw.memUsedMb === 'number' ? raw.memUsedMb : 0,
    memTotalMb: typeof raw.memTotalMb === 'number' ? raw.memTotalMb : 0,
    swapUsedMb: typeof raw.swapUsedMb === 'number' ? raw.swapUsedMb : 0,
    diskUsedPct: typeof raw.diskUsedPct === 'number' ? raw.diskUsedPct : 0,
    netRxBps: typeof raw.netRxBps === 'number' ? raw.netRxBps : 0,
    netTxBps: typeof raw.netTxBps === 'number' ? raw.netTxBps : 0,
    monthRxBytes: typeof raw.monthRxBytes === 'number' ? raw.monthRxBytes : 0,
    monthTxBytes: typeof raw.monthTxBytes === 'number' ? raw.monthTxBytes : 0,
    lossPct: typeof raw.lossPct === 'number' ? raw.lossPct : 0,
    agentVersion: raw.agentVersion || '',
    carrierRttMs: {
      CT: typeof raw.carrierRttMs?.CT === 'number' ? raw.carrierRttMs.CT : 0,
      CU: typeof raw.carrierRttMs?.CU === 'number' ? raw.carrierRttMs.CU : 0,
      CM: typeof raw.carrierRttMs?.CM === 'number' ? raw.carrierRttMs.CM : 0,
    },
    sparkline: Array.isArray(raw.sparkline) ? raw.sparkline : [],
  };
}

export function normalizeProbeHubStatus(raw: ProbeHubStatus): ProbeHubStatus {
  const panelUrl = typeof raw.panelUrl === 'string' ? raw.panelUrl.trim() : '';
  return {
    configuredMode: raw.configuredMode || 'auto',
    activeBackend: raw.activeBackend || 'none',
    activeEndpoint: raw.activeEndpoint || '',
    connectionState: raw.connectionState || 'disconnected',
    lastPushAt: raw.lastPushAt || '',
    onlineHosts: typeof raw.onlineHosts === 'number' ? raw.onlineHosts : 0,
    totalHosts: typeof raw.totalHosts === 'number' ? raw.totalHosts : 0,
    lastError: raw.lastError || '',
    wsReconnectCount: typeof raw.wsReconnectCount === 'number' ? raw.wsReconnectCount : 0,
    ...(panelUrl ? { panelUrl } : {}),
    hasApiSecret: Boolean(raw.hasApiSecret),
    hasDeployToken: Boolean(raw.hasDeployToken),
    ...(raw.protocol === 'cfsm' || raw.protocol === 'legacy' ? { protocol: raw.protocol } : {}),
  };
}

export function normalizeCloudflareTokenTemplate(
  raw: CloudflareTokenTemplate,
): CloudflareTokenTemplate {
  return {
    url: raw.url || '',
    name: raw.name || '',
    includeCustomDomain: Boolean(raw.includeCustomDomain),
    permissions: Array.isArray(raw.permissions) ? raw.permissions : [],
  };
}

export function normalizeVerifyCloudflareTokenResult(
  raw: VerifyCloudflareTokenResult,
): VerifyCloudflareTokenResult {
  return {
    valid: Boolean(raw.valid),
    status: raw.status || '',
    accounts: Array.isArray(raw.accounts) ? raw.accounts : [],
    zones: Array.isArray(raw.zones) ? raw.zones : [],
    hasCustomDomainPerm: Boolean(raw.hasCustomDomainPerm),
    ...(raw.error ? { error: raw.error } : {}),
  };
}

export function normalizeCFPanelServerDTO(raw: CFPanelServerDTO): CFPanelServerDTO {
  return {
    serverId: raw.serverId || '',
    name: raw.name || '',
    ...(raw.ip ? { ip: raw.ip } : {}),
    ...(raw.os ? { os: raw.os } : {}),
    ...(raw.arch ? { arch: raw.arch } : {}),
    ...(raw.agentVersion ? { agentVersion: raw.agentVersion } : {}),
    online: Boolean(raw.online),
    cpuPct: typeof raw.cpuPct === 'number' ? raw.cpuPct : 0,
    memPct: typeof raw.memPct === 'number' ? raw.memPct : 0,
    memUsedMb: typeof raw.memUsedMb === 'number' ? raw.memUsedMb : 0,
    memTotalMb: typeof raw.memTotalMb === 'number' ? raw.memTotalMb : 0,
    diskUsedPct: typeof raw.diskUsedPct === 'number' ? raw.diskUsedPct : 0,
    netInSpeed: typeof raw.netInSpeed === 'number' ? raw.netInSpeed : 0,
    netOutSpeed: typeof raw.netOutSpeed === 'number' ? raw.netOutSpeed : 0,
    lastUpdated: raw.lastUpdated || '',
    ...(raw.boundHostId ? { boundHostId: raw.boundHostId } : {}),
    ...(raw.boundHostName ? { boundHostName: raw.boundHostName } : {}),
    ...(typeof raw.uptimeSec === 'number' ? { uptimeSec: raw.uptimeSec } : {}),
    ...(typeof raw.monthRxBytes === 'number' ? { monthRxBytes: raw.monthRxBytes } : {}),
    ...(typeof raw.monthTxBytes === 'number' ? { monthTxBytes: raw.monthTxBytes } : {}),
    ...(typeof raw.lossPct === 'number' ? { lossPct: raw.lossPct } : {}),
    ...(raw.carrierRttMs
      ? {
          carrierRttMs: {
            CT: typeof raw.carrierRttMs.CT === 'number' ? raw.carrierRttMs.CT : 0,
            CU: typeof raw.carrierRttMs.CU === 'number' ? raw.carrierRttMs.CU : 0,
            CM: typeof raw.carrierRttMs.CM === 'number' ? raw.carrierRttMs.CM : 0,
          },
        }
      : {}),
    ...(raw.region ? { region: raw.region } : {}),
    ...(raw.provider ? { provider: raw.provider } : {}),
    ...(Array.isArray(raw.tags) ? { tags: raw.tags.filter((t): t is string => typeof t === 'string') } : {}),
    ...(typeof raw.nodeCount === 'number' ? { nodeCount: raw.nodeCount } : {}),
    ...(typeof raw.cpuCores === 'number' ? { cpuCores: raw.cpuCores } : {}),
    ...(typeof raw.diskTotalGb === 'number' ? { diskTotalGb: raw.diskTotalGb } : {}),
    ...(typeof raw.diskUsedGb === 'number' ? { diskUsedGb: raw.diskUsedGb } : {}),
  };
}

export function normalizeCFSMThemeEntry(raw: CFSMThemeEntry): CFSMThemeEntry {
  return {
    id: raw.id || '',
    name: raw.name || raw.id || '',
    ...(raw.author ? { author: raw.author } : {}),
    ...(raw.repoUrl ? { repoUrl: raw.repoUrl } : {}),
    ...(raw.branch ? { branch: raw.branch } : {}),
    themeUrl: raw.themeUrl || '',
    ...(raw.description ? { description: raw.description } : {}),
    ...(Array.isArray(raw.tags) ? { tags: raw.tags.filter((t): t is string => typeof t === 'string') } : {}),
    ...(typeof raw.official === 'boolean' ? { official: raw.official } : {}),
    source: raw.source || 'builtin',
  };
}

export function normalizeCFSMThemeState(raw: CFSMThemeState): CFSMThemeState {
  return {
    panelUrl: raw.panelUrl || '',
    activeThemeUrl: raw.activeThemeUrl || '',
    activeThemeName: raw.activeThemeName || '',
    ...(raw.siteTitle ? { siteTitle: raw.siteTitle } : {}),
    ...(raw.themeOptions && typeof raw.themeOptions === 'object' && !Array.isArray(raw.themeOptions)
      ? { themeOptions: raw.themeOptions }
      : {}),
    themes: Array.isArray(raw.themes) ? raw.themes.map(normalizeCFSMThemeEntry) : [],
    catalogSource: raw.catalogSource || 'builtin',
    ...(raw.defaultThemeUrl ? { defaultThemeUrl: raw.defaultThemeUrl } : {}),
    canManage: Boolean(raw.canManage),
    ...(raw.warning ? { warning: raw.warning } : {}),
  };
}

export function normalizeProbeTelemetryEvent(raw: ProbeTelemetryEvent): ProbeTelemetryEvent {
  const seq = typeof raw.seq === 'number' && Number.isFinite(raw.seq) ? raw.seq : undefined;
  const panelServers = Array.isArray(raw.panelServers)
    ? raw.panelServers.map(normalizeCFPanelServerDTO)
    : undefined;
  const prunedHostIds = Array.isArray(raw.prunedHostIds)
    ? raw.prunedHostIds.filter((id): id is string => typeof id === 'string' && id.trim().length > 0)
    : undefined;
  return {
    status: normalizeProbeHubStatus(raw.status),
    frames: Array.isArray(raw.frames) ? raw.frames.map(normalizeHostTelemetryFrame) : [],
    ...(raw.deltaHostId ? { deltaHostId: raw.deltaHostId } : {}),
    eventType: raw.eventType || 'telemetry_delta',
    ...(seq !== undefined ? { seq } : {}),
    ...(panelServers !== undefined ? { panelServers } : {}),
    ...(typeof raw.panelServersUpdatedAt === 'string' && raw.panelServersUpdatedAt
      ? { panelServersUpdatedAt: raw.panelServersUpdatedAt }
      : {}),
    ...(prunedHostIds && prunedHostIds.length > 0 ? { prunedHostIds } : {}),
  };
}

export function normalizeMonitorSnapshot(raw: MonitorSnapshotDTO): MonitorSnapshotDTO {
  return {
    status: normalizeProbeHubStatus(raw.status),
    frames: Array.isArray(raw.frames) ? raw.frames.map(normalizeHostTelemetryFrame) : [],
    panelServers: Array.isArray(raw.panelServers)
      ? raw.panelServers.map(normalizeCFPanelServerDTO)
      : [],
    ...(typeof raw.panelServersUpdatedAt === 'string' && raw.panelServersUpdatedAt
      ? { panelServersUpdatedAt: raw.panelServersUpdatedAt }
      : {}),
    panelServersStale: Boolean(raw.panelServersStale),
    syncing: Boolean(raw.syncing),
    ...(typeof raw.activeThemeName === 'string' && raw.activeThemeName
      ? { activeThemeName: raw.activeThemeName }
      : {}),
    ...(typeof raw.activeThemeUrl === 'string' && raw.activeThemeUrl
      ? { activeThemeUrl: raw.activeThemeUrl }
      : {}),
    ...(typeof raw.siteTitle === 'string' && raw.siteTitle
      ? { siteTitle: raw.siteTitle }
      : {}),
    seq: typeof raw.seq === 'number' && Number.isFinite(raw.seq) ? raw.seq : 0,
  };
}

/** Format bytes-per-second into strict ASCII units (B/s, KB/s, MB/s, GB/s). */
export function formatBps(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return '0 B/s';
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s'];
  let val = bps;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  return `${val >= 100 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
}

/** Format uptime seconds into strict ASCII compact string (e.g. 14d 6h, 42m). */
export function formatUptimeShort(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return '0m';
  const days = Math.floor(sec / 86400);
  const hours = Math.floor((sec % 86400) / 3600);
  const mins = Math.floor((sec % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${Math.max(1, mins)}m`;
}
