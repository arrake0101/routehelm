// Wave 21 Canonical Contract Lock: Dual-Mode Probe Hub & Real-Time Telemetry
// Aligned 1:1 with Go internal/probe/*, internal/config/settings.go, and ProbeService RPCs.

export type ProbeHubMode = 'auto' | 'cloudflare' | 'host' | 'disabled';

export type ProbeActiveBackend = 'cloudflare' | 'host' | 'none';

export type ProbeConnectionState =
  | 'connected'
  | 'connecting'
  | 'fallback_http'
  | 'disconnected'
  | 'disabled';

export const PROBE_HUB_MODES: ProbeHubMode[] = ['auto', 'cloudflare', 'host', 'disabled'];

export const DEFAULT_PROBE_WORKER_NAME = 'routehelm-probe-hub';
export const DEFAULT_PROBE_FALLBACK_PORT = 19080;
export const DEFAULT_MONTHLY_QUOTA_WARN_PCT = 95;

export interface ProbeHubSettings {
  mode: ProbeHubMode;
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
}

export interface ProbeTelemetryEvent {
  status: ProbeHubStatus;
  frames: HostTelemetryFrame[];
  deltaHostId?: string;
  eventType: 'snapshot_init' | 'telemetry_delta' | 'host_offline' | 'status_change' | string;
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
  };
}

export function normalizeProbeTelemetryEvent(raw: ProbeTelemetryEvent): ProbeTelemetryEvent {
  return {
    status: normalizeProbeHubStatus(raw.status),
    frames: Array.isArray(raw.frames) ? raw.frames.map(normalizeHostTelemetryFrame) : [],
    ...(raw.deltaHostId ? { deltaHostId: raw.deltaHostId } : {}),
    eventType: raw.eventType || 'telemetry_delta',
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
