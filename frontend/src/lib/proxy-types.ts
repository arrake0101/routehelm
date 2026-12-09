import { resolveEffectiveLocale, stripCjkInMono, translate } from './i18n';
import type { SimulateRouteInput, SimulateRouteResult, SubscriptionProfile } from './subscription-types';

export type ProxyRuntimeState = 'stopped' | 'starting' | 'running' | 'stopping' | 'error';

export type ProxyMode = string;

export type ProxySourceKind = 'subscription_profile' | 'external_file';

export type ProxyTunMode = 'disabled' | 'enabled';

export type ProxyTunStack = 'mixed' | 'system' | 'gvisor';

export type CoreServiceElevationMethod = 'uac' | 'osascript' | 'pkexec' | string;

export interface CoreServiceStatus {
  supported: boolean;
  installed: boolean;
  running: boolean;
  healthy: boolean;
  version?: string;
  binaryPath?: string;
  serviceBinary?: string;
  platform: string;
  elevationMethod?: CoreServiceElevationMethod;
  needsUpgrade: boolean;
  error?: string;
}

export type ProxyLogLevel = 'trace' | 'debug' | 'info' | 'warn' | 'error';

export type ProxyKernelSource = 'env' | 'custom' | 'managed' | 'bundled' | 'path' | 'missing' | string;

export interface ProxyRuntimeStatus {
  running: boolean;
  state: ProxyRuntimeState;
  pid: number;
  startedAt?: string;
  uptimeSec: number;
  kernelVersion: string;
  kernelSource: ProxyKernelSource;
  kernelPath: string;
  kernelInstalled: boolean;
  kernelSha256?: string;
  mode: ProxyMode;
  modeList?: string[];
  groupCount?: number;
  hasGroups?: boolean;
  mixedListen: string;
  mixedPort: number;
  allowLan: boolean;
  systemProxyEnabled: boolean;
  sysProxyGuardActive: boolean;
  tunEnabled?: boolean;
  tunMode: ProxyTunMode;
  tunStack?: ProxyTunStack | string;
  tunInterface?: string;
  serviceInstalled?: boolean;
  serviceRunning?: boolean;
  serviceVersion?: string;
  runningViaService?: boolean;
  startupMs?: number;
  cachedRuleSets?: number;
  activeSourceKind: ProxySourceKind;
  activeProfileId: string;
  activeProfileName: string;
  activeProfileVersion?: number;
  latestPublishedVersion?: number;
  activeProfileLastUpdated?: string;
  activeProfileAutoUpdate?: boolean;
  activeProfileAutoUpdateInterval?: number;
  upRateBps: number;
  downRateBps: number;
  upTotalBytes: number;
  downTotalBytes: number;
  memoryBytes: number;
  activeConnections: number;
  antiLoopHostCount: number;
  antiLoopProbeDomain?: string;
  lastError?: string;
}

export interface ProxyGroupNodeDTO {
  name: string;
  type: string;
  delayMs: number;
  selfHosted: boolean;
  hostId?: string;
  probeOnline?: boolean | null;
  quotaPct?: number | null;
}

export interface ProxyGroupDTO {
  name: string;
  type: string;
  now: string;
  all: string[];
  nodes: ProxyGroupNodeDTO[];
}

export interface ProxyConnectionDTO {
  id: string;
  host: string;
  destinationIp: string;
  destinationPort: string;
  network: string;
  type: string;
  inbound?: string;
  inboundType?: string;
  outbound?: string;
  source?: string;
  process: string;
  processPath: string;
  rule: string;
  rulePayload: string;
  chains: string[];
  uploadBytes: number;
  downloadBytes: number;
  upRateBps?: number;
  downRateBps?: number;
  start: string;
  closedAt?: string;
  closed: boolean;
}

export interface ConnectionsSnapshotDTO {
  uploadTotal: number;
  downloadTotal: number;
  active: ProxyConnectionDTO[];
  closed: ProxyConnectionDTO[];
}

export interface ProxyRuleDTO {
  index: number;
  type: string;
  payload: string;
  proxy: string;
  antiLoop: boolean;
}

export interface ProxyLogEntry {
  timestamp: string;
  level: ProxyLogLevel | string;
  payload: string;
}

export interface ExternalProxyProfile {
  id: string;
  name: string;
  type?: 'local' | 'remote';
  path: string;
  remoteUrl?: string;
  autoUpdate?: boolean;
  autoUpdateIntervalMinutes?: number;
  lastUpdated?: string;
  updatedAt: string;
}

export interface CreateManagedProfileInput {
  name?: string;
  type: 'local' | 'remote';
  content?: string;
  sourcePath?: string;
  remoteUrl?: string;
  autoUpdate?: boolean;
  autoUpdateIntervalMinutes?: number;
}

export interface UpdateManagedProfileInput {
  id: string;
  name: string;
  remoteUrl?: string;
  autoUpdate?: boolean;
  autoUpdateIntervalMinutes?: number;
  content?: string;
}

export interface STUNCheckResult {
  server: string;
  reachable: boolean;
  mappedAddress: string;
  natBehavior: string;
  latencyMs: number;
  error?: string;
}

export interface ConnectivityCheckTarget {
  target: string;
  url: string;
}

export interface ConnectivityCheckResult {
  target: string;
  url: string;
  reachable: boolean;
  latencyMs: number;
  error?: string;
}

export interface LocalProxySettings {
  mixedHost: string;
  mixedPort: number;
  allowLan: boolean;
  autoRestore: boolean;
  bypassList: string;
  customBinPath: string;
  mirrorUrl: string;
  tunMode: ProxyTunMode;
  tunStack: ProxyTunStack;
  tunMtu: number;
  tunStrictRoute: boolean;
  tunAutoRoute: boolean;
  tunInterfaceName: string;
  tunAddress: string;
  tunEnableIpv6: boolean;
  tunServiceMode: boolean;
  tunExcludeProcesses?: string[];
  activeSourceKind: ProxySourceKind;
  activeProfileId: string;
}

export interface KernelDownloadProgress {
  active: boolean;
  downloadedBytes: number;
  totalBytes: number;
  percent: number;
  stage?: 'downloading' | 'verifying' | 'extracting' | 'done' | 'cancelled' | 'error';
  version?: string;
  error?: string;
}

export interface ProxyTrafficSample {
  upRateBps: number;
  downRateBps: number;
  upTotalBytes?: number;
  downTotalBytes?: number;
  timestampMs?: number;
}

export interface ProxyMemorySample {
  memoryBytes: number;
}

export interface ProxyStartInput {
  sourceKind?: ProxySourceKind;
  profileId?: string;
  mode?: ProxyMode;
  systemProxy?: boolean;
  tunEnabled?: boolean;
}

export interface ProxyImportExternalInput {
  name?: string;
  path: string;
}

export interface ProxySubscriptionProfileOption {
  id: string;
  name: string;
  targetFormat?: SubscriptionProfile['targetFormat'];
  routingProfileId?: string;
  nodeCount?: number;
}

export interface ProxyApiBridge {
  getStatus(): Promise<ProxyRuntimeStatus>;
  start(input?: ProxyStartInput): Promise<ProxyRuntimeStatus>;
  stop(): Promise<ProxyRuntimeStatus>;
  reload(): Promise<ProxyRuntimeStatus>;
  setMode(mode: ProxyMode): Promise<ProxyRuntimeStatus>;
  setSystemProxy(enabled: boolean): Promise<ProxyRuntimeStatus>;
  setTunMode(enabled: boolean): Promise<ProxyRuntimeStatus>;
  getCoreServiceStatus(): Promise<CoreServiceStatus>;
  installCoreService(): Promise<CoreServiceStatus>;
  uninstallCoreService(): Promise<CoreServiceStatus>;
  restartCoreService(): Promise<CoreServiceStatus>;
  warmupRuleSetCache(): Promise<number>;
  selectProfile(sourceKind: ProxySourceKind, profileId: string): Promise<ProxyRuntimeStatus>;
  refreshBuiltinProfile?(profileId: string): Promise<ProxyRuntimeStatus>;
  updateBuiltinProfileSettings?(
    profileId: string,
    autoUpdate: boolean,
    intervalMinutes: number,
  ): Promise<ProxyRuntimeStatus>;
  getGroups(): Promise<ProxyGroupDTO[]>;
  selectGroupNode(group: string, node: string): Promise<ProxyGroupDTO[]>;
  testNodeDelay(node: string, testUrl?: string, timeoutMs?: number): Promise<number>;
  testGroupDelay(group: string, testUrl?: string, timeoutMs?: number): Promise<Record<string, number>>;
  getConnections(): Promise<ConnectionsSnapshotDTO>;
  closeConnection(id: string): Promise<void>;
  closeAllConnections(): Promise<void>;
  getRules(): Promise<ProxyRuleDTO[]>;
  getLogs(level?: ProxyLogLevel): Promise<ProxyLogEntry[]>;
  clearLogs(): Promise<void>;
  runConnectivityChecks(targets?: ConnectivityCheckTarget[]): Promise<ConnectivityCheckResult[]>;
  runStunTest(server?: string): Promise<STUNCheckResult>;
  listExternalProfiles(): Promise<ExternalProxyProfile[]>;
  importExternalProfile(input: ProxyImportExternalInput): Promise<ExternalProxyProfile>;
  createManagedProfile(input: CreateManagedProfileInput): Promise<ExternalProxyProfile>;
  updateManagedProfile(input: UpdateManagedProfileInput): Promise<ExternalProxyProfile>;
  refreshRemoteProfile(id: string): Promise<ExternalProxyProfile>;
  getProfileContent(id: string): Promise<string>;
  deleteExternalProfile(id: string): Promise<void>;
  listSubscriptionProfiles?(): Promise<ProxySubscriptionProfileOption[]>;
  getSettings(): Promise<LocalProxySettings>;
  saveSettings(settings: LocalProxySettings): Promise<LocalProxySettings>;
  downloadKernel(opts?: {
    version?: string;
    mirrorUrl?: string;
    onProgress?: (progress: KernelDownloadProgress) => void;
  }): Promise<ProxyRuntimeStatus>;
  cancelKernelDownload(): Promise<void>;
  importLocalKernel(srcPath: string): Promise<ProxyRuntimeStatus>;
  clearKernelCache(): Promise<void>;
  pickLocalFile?(opts?: { title?: string; filters?: string[] }): Promise<string | null>;
  simulateRoute?(input: SimulateRouteInput): Promise<SimulateRouteResult>;
  subscribeStatus?(cb: (status: ProxyRuntimeStatus) => void): () => void;
  subscribeTraffic?(cb: (sample: ProxyTrafficSample) => void): () => void;
  subscribeMemory?(cb: (sample: ProxyMemorySample) => void): () => void;
  subscribeConnections?(cb: (snapshot: ConnectionsSnapshotDTO) => void): () => void;
  subscribeLogs?(cb: (entry: ProxyLogEntry) => void): () => void;
  subscribeKernelProgress?(cb: (progress: KernelDownloadProgress) => void): () => void;
}

export const DEFAULT_LOCAL_PROXY_BYPASS_LIST =
  'localhost;127.*;10.*;172.16.*;192.168.*;[::1];<local>';

export const DEFAULT_LOCAL_PROXY_SETTINGS: LocalProxySettings = {
  mixedHost: '127.0.0.1',
  mixedPort: 7897,
  allowLan: false,
  autoRestore: false,
  bypassList: DEFAULT_LOCAL_PROXY_BYPASS_LIST,
  customBinPath: '',
  mirrorUrl: '',
  tunMode: 'disabled',
  tunStack: 'mixed',
  tunMtu: 9000,
  tunStrictRoute: false,
  tunAutoRoute: true,
  tunInterfaceName: '',
  tunAddress: '172.19.0.1/30',
  tunEnableIpv6: false,
  tunServiceMode: true,
  tunExcludeProcesses: [],
  activeSourceKind: 'subscription_profile',
  activeProfileId: '',
};

export const DEFAULT_CONNECTIVITY_TARGETS: ConnectivityCheckTarget[] = [
  { target: 'Anthropic', url: 'https://api.anthropic.com' },
  { target: 'OpenAI', url: 'https://api.openai.com' },
  { target: 'GitHub', url: 'https://api.github.com' },
  { target: 'Google', url: 'https://www.google.com/generate_204' },
  { target: 'Cloudflare', url: 'https://cp.cloudflare.com/generate_204' },
];

export function tFallback(
  locale: string,
  key: string,
  zhText: string,
  enText: string,
  vars?: Record<string, string | number>,
): string {
  const translated = translate(locale, key, vars);
  if (translated !== key) {
    return translated;
  }
  const effective = resolveEffectiveLocale(locale);
  let text = effective.toLowerCase().startsWith('zh') ? zhText : enText;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      text = text.replaceAll(`{{${k}}}`, String(v));
    }
  }
  return text;
}

export function isPureAscii(value: string | null | undefined): boolean {
  if (!value) return true;
  return /^[\x00-\x7f]*$/.test(value);
}

export function normalizeKernelVersion(version?: string | null): string {
  const clean = (version ?? '').trim().replace(/^v+/i, '');
  return clean ? `v${clean}` : '';
}

export function safeMonoAscii(value: string | number | null | undefined): string {
  if (value === null || value === undefined) return '';
  const normalized = String(value)
    .replace(/[·•・]/g, '|')
    .replace(/[–—]/g, '-')
    .replace(/→/g, '->')
    .replace(/…/g, '...');
  return stripCjkInMono(normalized);
}

export function formatBytesAscii(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  if (idx === 0) return `${Math.round(val)} B`;
  const fixed = val >= 100 ? val.toFixed(0) : val >= 10 ? val.toFixed(1) : val.toFixed(2);
  return `${fixed.replace(/\.00$/, '').replace(/(\.\d)0$/, '$1')} ${units[idx]}`;
}

export function formatSpeedAscii(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return '0 B/s';
  return `${formatBytesAscii(bps)}/s`;
}

export function formatCompactSpeedAscii(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return '0B';
  if (bps < 1024) return `${Math.round(bps)}B`;
  if (bps < 1024 * 1024) return `${(bps / 1024).toFixed(bps < 10240 ? 1 : 0)}K`;
  if (bps < 1024 * 1024 * 1024) return `${(bps / (1024 * 1024)).toFixed(1)}M`;
  return `${(bps / (1024 * 1024 * 1024)).toFixed(2)}G`;
}

export function formatUptimeAscii(totalSec: number): string {
  const safe = Math.max(0, Math.floor(Number.isFinite(totalSec) ? totalSec : 0));
  const hrs = Math.floor(safe / 3600);
  const mins = Math.floor((safe % 3600) / 60);
  const secs = safe % 60;
  const hStr = hrs < 100 ? String(hrs).padStart(2, '0') : String(hrs);
  return `${hStr}:${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`;
}

export function isPortConflictError(message?: string): boolean {
  if (!message) return false;
  const lower = message.toLowerCase();
  return (
    lower.includes('port') &&
    (lower.includes('in use') ||
      lower.includes('occupied') ||
      lower.includes('bind') ||
      lower.includes('address already in use') ||
      lower.includes('eaddrinuse'))
  );
}

export function getProxyErrorCode(err: unknown): string {
  if (err && typeof err === 'object' && 'code' in err) {
    const code = (err as { code?: unknown }).code;
    if (typeof code === 'string' && code.trim()) {
      return code.trim();
    }
  }
  const msg = (err instanceof Error ? err.message : String(err ?? '')).toLowerCase();
  if (
    msg.includes('tun_privilege_required') ||
    msg.includes('administrator privileges or routehelm core service required')
  ) {
    return 'tun_privilege_required';
  }
  if (msg.includes('elevation_canceled') || msg.includes('privilege elevation canceled')) {
    return 'elevation_canceled';
  }
  if (msg.includes('service_binary_not_found') || msg.includes('routehelm-service binary not found')) {
    return 'service_binary_not_found';
  }
  if (msg.includes('unsupported_platform') || msg.includes('not supported on this platform')) {
    return 'unsupported_platform';
  }
  return '';
}

export function isTunPrivilegeError(err: unknown): boolean {
  return getProxyErrorCode(err) === 'tun_privilege_required';
}
