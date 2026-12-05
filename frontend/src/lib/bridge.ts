import type {
  AgentExportResult,
  AgentHITLState,
  AgentSession,
  AgentSessionCategory,
  AgentSessionDetail,
  AirlockHit,
  AirlockPreviewResult,
  CapabilityMeta,
  CatalogModel,
  MagpieStatus,
  ModelsDevCatalog,
  MultiHostExecMode,
  MultiHostFailPolicy,
  MultiHostHostStatus,
  OpenSetupSessionInput,
  OpenSetupSessionResult,
  ResolveSecretInputPayload,
  SecretPromptState,
  SendMessageAck,
  SendMessageInput,
  UIMessage,
  UIMessagePart,
} from './agent-types';
import { formatHostAddress, formatHostPort } from './host-format';
import {
  ensureLocaleLoaded,
  isLocaleLoaded,
  persistLocaleHint,
  registerExternalLocale,
  resolveEffectiveLocale,
  type LocaleInfo,
} from './i18n';
import {
  applyOpsToSettings,
  classifyPath,
  defaultSettings,
  diffSettings,
  normalizeLocalProxySettings,
  validatePatchPath,
  validateSettingsClient,
  type ConnectorConfig,
  type ConnectorEndpoint,
  type ConnectorHealthStatus,
  type HITLApprovalCard,
  type LocalProxySettingsSchema,
  type PanelHostEligibility,
  type PatchOutcome,
  type PatchRequest,
  type Settings,
  type SetupInboxItem,
  type SetupInboxStatus,
  type SetupProbePanelStatus,
  type SetupQuickAction,
  type ThemeImportResult,
  type ThemePreset,
  type ThemeSlice,
  type VerifyConnectorKeyInput,
  type VerifyConnectorKeyResult,
  type WCAGReport,
} from './settings-schema';
import { standaloneProxyApi } from './proxy-standalone';
import type {
  ConnectionsSnapshotDTO,
  ConnectivityCheckResult,
  ConnectivityCheckTarget,
  CreateManagedProfileInput,
  ExternalProxyProfile,
  KernelDownloadProgress,
  LocalProxySettings,
  ProxyApiBridge,
  ProxyGroupDTO,
  ProxyImportExternalInput,
  ProxyLogEntry,
  ProxyLogLevel,
  ProxyMemorySample,
  ProxyMode,
  ProxyRuleDTO,
  ProxyRuntimeStatus,
  ProxySourceKind,
  ProxyStartInput,
  ProxySubscriptionProfileOption,
  ProxyTrafficSample,
  STUNCheckResult,
  UpdateManagedProfileInput,
} from './proxy-types';
import { adaptLegacyTheme, auditThemeWcag, BUILTIN_PRESETS, sanitizeThemeSlice } from './theme';
import {
  normalizeCFPanelServerDTO,
  normalizeCFSMThemeState,
  normalizeCloudflareTokenTemplate,
  normalizeHostTelemetryFrame,
  normalizeMonitorSnapshot,
  normalizeProbeHubStatus,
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
  type DeployCloudflareHubRequest,
  type DeployCloudflareHubResult,
  type DeployHostHubRequest,
  type DeployHostHubResult,
  type DeployProbeToHostsRequest,
  type DeployProbeToHostsResult,
  type HostTelemetryFrame,
  type MonitorSnapshotDTO,
  type PreviewCFSMThemeResult,
  type ProbeHubSettings,
  type ProbeHubStatus,
  type RotateHubTokensResult,
  type TestHubConnectionResult,
  type VerifyCloudflareTokenResult,
} from './probe-types';
import {
  normalizeCompilePreview,
  normalizeProfileConnectivityResult,
  normalizeProxyNode,
  normalizeRoutingProfile,
  normalizeSimulateRouteResult,
  normalizeSubscriptionProfile,
  type CompilePreviewResult,
  type ImportNodesInput,
  type ImportNodesResult,
  type NodeTier,
  type ProfileConnectivityResult,
  type ProxyNode,
  type PublishHostProbeResult,
  type PublishLog,
  type PublishResult,
  type RevealedPublishURL,
  type RoutingProfile,
  type SaveSourceInput,
  type SimulateRouteInput,
  type SimulateRouteResult,
  type SubscriptionNodeFilter,
  type SubscriptionProfile,
  type SubscriptionSource,
  type SyncSourceResult,
} from './subscription-types';
import {
  normalizeFlowBinding,
  normalizeFlowFullDTO,
  normalizeFlowListItem,
  normalizeFlowRunDetail,
  normalizeFlowRunRecord,
  normalizeRunFlowResponse,
  normalizeTrustDiffReport,
  type CreateFlowRequest,
  type DataDirInfoDTO,
  type ExportFlowZipResult,
  type FlowBinding,
  type FlowFullDTO,
  type FlowListItemDTO,
  type FlowRunDetailDTO,
  type FlowRunRecord,
  type FlowRunStepRecord,
  type FlowSchedule,
  type FlowTemplateMeta,
  type FlowTrust,
  type ImportFlowZipRequest,
  type ImportFlowZipResult,
  type LegacyImportReport,
  type LocalPreflightResult,
  type ManagedSingBoxInfo,
  type MigrateDataDirResult,
  type ResolveFlowChoiceRequest,
  type RunFlowRequest,
  type RunFlowResponse,
  type TrustDiffReport,
  type UpdateFlowMetaRequest,
  type WriteFlowFileRequest,
} from './flow-types';
import { parseHostAutoTags } from './host-tags';
import { setHostsSnapshot } from './runtime-stores';

export {
  AUTO_TAG_DIM_ORDER,
  getActiveAutoTags,
  getAllAutoTags,
  getHostDisplayTags,
  getHostMergedTagTokens,
  parseHostAutoTags,
} from './host-tags';
export type {
  ActiveAutoTagItem,
  AutoTagDim,
  AutoTagEntry,
  AutoTagTone,
  HostAutoTags,
  HostDisplayTag,
} from './host-tags';
export * from './flow-types';
export * from './probe-types';
export * from './proxy-types';
export type {
  AgentHITLApproval,
  AgentRiskTier,
  AgentStreamEvent,
  AgentStreamStopReason,
  AirlockHit,
  AirlockPreviewResult,
  OpenSetupSessionInput,
  OpenSetupSessionResult,
} from './agent-types';
export {
  normalizeAgentAutonomy,
  type AgentAutonomyMode,
  type AgentAutonomyValue,
  type ConnectorHealthStatus,
  type ConnectorScopeCheck,
  type PanelHostEligibility,
  type SetupInboxItem,
  type SetupInboxStatus,
  type SetupProbePanelStatus,
  type SetupQuickAction,
  type VerifyConnectorKeyInput,
  type VerifyConnectorKeyOutcome,
  type VerifyConnectorKeyResult,
} from './settings-schema';

export interface ShellBootstrapState {
  settings: Settings;
  effectiveLocale: string;
  catalog: Record<string, string>;
  locales: LocaleInfo[];
  recentLogs: LogEntry[];
  themePresets: ThemePreset[];
  homeDir: string;
  dataDir: string;
  cacheDir: string;
  dataDirMode?: string;
  needsDataDirConfirm?: boolean;
  needsConfirm?: boolean;
  recommendedDataDir?: string;
  legacyDir?: string;
  legacyDetected?: boolean;
}

export type RuntimeMode = 'wails' | 'http' | 'standalone';

export interface CredentialMeta {
  ref: string;
  label: string;
  kind: string;
  hint: string;
  keyVersion: number;
  legacyRef?: string;
  refCount: number;
  createdAt: string;
  updatedAt: string;
}

export interface CredentialRefUsage {
  credRef: string;
  ownerType: string;
  ownerId: string;
  field: string;
  createdAt: string;
}

export interface StoreCredentialInput {
  scope: string;
  label: string;
  kind: string;
  secret: string;
  passphrase?: string;
  username?: string;
}

export interface LogEntry {
  id: string;
  timestamp: string;
  category: 'workflow' | 'cron' | 'agent_audit' | 'alert' | 'config' | 'vault' | 'system';
  level: 'info' | 'warn' | 'error';
  source: string;
  message: string;
  meta?: Record<string, unknown>;
}

export interface PaletteItem {
  id: string;
  group: string;
  title: string;
  subtitle: string;
  action: string;
  shortcut?: string;
}

export type SshRouteMode = 'system' | 'proxy' | 'jump' | 'direct_nic';

export interface PhysicalNICInfo {
  name: string;
  displayName?: string;
  ipv4?: string[];
  ipv6?: string[];
  isUp?: boolean;
  isDefault?: boolean;
  isWireless?: boolean;
  mac?: string;
}

export interface PhysicalDirectResult {
  physicalDirectReachable: boolean;
  physicalDirectRttMs: number;
  physicalNicName?: string;
  physicalLocalIp?: string;
  tunBypassVerified?: boolean;
  physicalDirectError?: string;
  probedAt?: string;
}

export interface IPQualityRiskSource {
  provider: string;
  score?: number;
  riskLevel?: string;
  degraded?: boolean;
  error?: string;
}

export interface IPQualityResult {
  ipv4?: string;
  ipv6?: string;
  asn?: string;
  org?: string;
  region?: string;
  country?: string;
  city?: string;
  ipType?: string;
  usageType?: string;
  isNative?: boolean | null;
  nativeLabel?: string;
  riskSources?: IPQualityRiskSource[];
  blacklist?: {
    total?: number;
    clean?: number;
    listed?: number;
    degraded?: boolean;
  };
  blacklistClean?: boolean;
  blacklistCount?: number;
  blacklistChecked?: number;
  unlock?: UnlockStatus[];
  degradedFields?: string[];
  degradedSources?: string[];
  privacyMode?: boolean;
  rawSource?: string;
  error?: string;
  collectedAt?: string;
  probedAt?: string;
}

export interface SingBoxClientBundleRequest {
  nodeName: string;
  publicHost: string;
  vlessPort: number;
  anytlsPort: number;
  vlessUuid: string;
  anytlsPassword: string;
  realityServer?: string;
  realityPublicKey: string;
  realityShortId: string;
  primaryProtocol?: string;
}

export interface SingBoxClientBundle {
  recommendedPrimary: string;
  vlessUri: string;
  anytlsUri: string;
  mobileConfigJson: string;
  desktopConfigJson: string;
  protocols?: string[];
  mobileMtu: number;
  generatedAt: string;
}

export interface SpeedtestProtocolTarget {
  protocol: string;
  host: string;
  port: number;
  serverName?: string;
  realityPublicKey?: string;
  realityShortId?: string;
  uuid?: string;
  password?: string;
}

export interface SpeedtestV1Request {
  hostId: string;
  preferredNic?: string;
  protocols?: SpeedtestProtocolTarget[];
  probeUrl?: string;
  maxSingleMb?: number;
  concurrentStreams?: number;
  timeoutSec?: number;
}

export interface SpeedtestProtocolMetric {
  protocol: string;
  host?: string;
  port?: number;
  reachable: boolean;
  ttfbMs?: number;
  singleStreamMbps?: number;
  singleMbps?: number;
  concurrentMbps?: number;
  multiMbps?: number;
  recommended?: boolean;
  error?: string;
}

export interface SpeedtestV1Summary {
  hostId?: string;
  physicalNicName?: string;
  physicalLocalIp?: string;
  tunBypassVerified?: boolean;
  runnerMode?: string;
  results?: SpeedtestProtocolMetric[];
  protocols?: SpeedtestProtocolMetric[];
  recommendedProto?: string;
  degraded?: boolean;
  note?: string;
  summary?: string;
  testedAt?: string;
  probedAt?: string;
  error?: string;
}

export interface HostRecord {
  id: string;
  name: string;
  host: string;
  port: number;
  username: string;
  credRef: string;
  hostKeyFp: string;
  tagsJson: string;
  /** Wave 26: Dimension-keyed system auto-tags (`{ dims, muted }`), strictly isolated from manual `tagsJson`. */
  autoTagsJson?: string;
  role: string;
  provider: string;
  region: string;
  expireDate: string;
  monthlyBwGb: number;
  usedBwGb: number;
  status: string;
  lastRttMs: number;
  factsJson: string;
  probeJson: string;
  zeroWrite: boolean;
  mutatingOps: number;
  lastMutatedAt: string;
  networkMode: string;
  portRange: string;
  internalIp: string;
  notes: string;
  sshRouteMode?: SshRouteMode | string;
  sshProxyUrl?: string;
  sshJumpHostId?: string;
  sshBindNic?: string;
  consoleUrl?: string;
  consoleNote?: string;
  legacyId?: string;
  createdAt: string;
  updatedAt: string;
}

export interface HostFacts {
  os: string;
  kernel: string;
  arch: string;
  virt: string;
  serviceManager?: string;
  privilegeCmd: string;
  cpuModel?: string;
  cpuCores: number;
  cpuUsagePct: number;
  ramUsedMb: number;
  ramTotalMb: number;
  swapUsedMB?: number;
  swapTotalMB?: number;
  diskUsedGb: number;
  diskTotalGb: number;
  bbrStatus: string;
  publicIp: string;
  publicIPv4?: string;
  publicIPv6?: string;
  isNatEgress?: boolean;
  dnsServers?: string[];
  dnsWarning?: string;
  tools?: Record<string, boolean>;
  usedBwGb: number;
  monthlyBwGb: number;
  networkMode: string;
  portRange?: string;
  collectedAt: string;
}

export interface NetworkMetrics {
  avgRttMs: number;
  minRttMs: number;
  maxRttMs: number;
  lossPct: number;
  samples: number;
  reachable: boolean;
  error?: string;
}

export interface UnlockStatus {
  service: string;
  status: string;
  region?: string;
  detail?: string;
}

export interface FraudReport {
  score: number;
  riskLevel: string;
  provider: string;
  publicIp?: string;
  error?: string;
}

export interface ProbeSnapshot {
  hostId: string;
  facts: HostFacts;
  hostfacts?: HostFacts;
  network: NetworkMetrics;
  directProbe?: PhysicalDirectResult;
  ipQuality?: IPQualityResult;
  protocolDeploy?: Record<string, unknown>;
  speedtest?: SpeedtestV1Summary;
  unlock: UnlockStatus[];
  fraud: FraudReport;
  probedAt: string;
  stale: boolean;
  error?: string;
}

export interface AddHostInput {
  id?: string;
  name: string;
  host: string;
  port: number;
  username: string;
  authKind?: string;
  secret?: string;
  passphrase?: string;
  credRef?: string;
  role?: string;
  tags?: string[];
  provider?: string;
  region?: string;
  expireDate?: string;
  monthlyBwGb?: number;
  networkMode?: string;
  portRange?: string;
  internalIp?: string;
  notes?: string;
  sshRouteMode?: SshRouteMode | string;
  sshProxyUrl?: string;
  sshJumpHostId?: string;
  sshBindNic?: string;
  consoleUrl?: string;
  consoleNote?: string;
}

export interface AddHostResult {
  host: HostRecord;
  probe?: ProbeSnapshot;
  probeError?: string;
}

export interface UpdateHostInput {
  id: string;
  name: string;
  host: string;
  port: number;
  username: string;
  role?: string;
  tags?: string[];
  provider?: string;
  region?: string;
  expireDate?: string;
  monthlyBwGb?: number;
  networkMode?: string;
  portRange?: string;
  internalIp?: string;
  notes?: string;
  sshRouteMode?: SshRouteMode | string;
  sshProxyUrl?: string;
  sshJumpHostId?: string;
  sshBindNic?: string;
  consoleUrl?: string;
  consoleNote?: string;
  replaceOptional?: boolean;
  credMode?: 'keep' | 'ssh_password' | 'ssh_private_key' | 'existing';
  secret?: string;
  passphrase?: string;
  credRef?: string;
}

export interface AgentSessionUpdatedPayload {
  sessionId: string;
  title: string;
  updatedAt?: string;
  source?: 'user' | 'agent' | string;
}

export interface HostLogRecord {
  id: string;
  hostId: string;
  category: string;
  level: string;
  source: string;
  message: string;
  metaJson: string;
  createdAt: string;
}

export interface HostWorkflowRunRecord {
  id: string;
  workflowRunId?: string;
  hostId: string;
  workflowId: string;
  workflowName: string;
  status: string;
  triggerSource: string;
  summary: string;
  logsJson: string;
  zeroWrite: boolean;
  startedAt: string;
  finishedAt: string;
  createdAt: string;
}

export interface SshSessionSnapshot {
  sessionId: string;
  hostId: string;
  hostName: string;
  state: string;
  reused: boolean;
  scrollback: string;
  seq: number;
  cols: number;
  rows: number;
  error?: string;
}

export interface ActiveSessionInfo {
  sessionId: string;
  hostId: string;
  hostName: string;
  kind: string;
  state: string;
  createdAt: string;
  cols: number;
  rows: number;
}

export interface SshStreamChunk {
  type: 'data' | 'state';
  sessionId: string;
  hostId: string;
  data?: string;
  state?: string;
  error?: string;
  seq?: number;
}

export interface RemoteFileEntry {
  name: string;
  path: string;
  isDir: boolean;
  size: number;
  mode: string;
  modTime: string;
}

export interface SftpProgressEvent {
  transferId: string;
  hostId: string;
  direction: 'upload' | 'download';
  remotePath: string;
  fileName: string;
  bytesSent: number;
  totalBytes: number;
  percent: number;
  done: boolean;
  error?: string;
}

export interface TextPreview {
  path: string;
  size: number;
  content: string;
  isBinary: boolean;
  tooLarge: boolean;
}

export interface SaveFileResult {
  path: string;
  backupPath?: string;
  bytes: number;
}

export type AgentStreamPart =
  | { type: 'text'; text: string }
  | { type: 'reasoning'; text: string }
  | { type: 'tool-call'; toolCallId: string; toolName: string; args: Record<string, unknown> }
  | { type: 'tool-result'; toolCallId: string; result: unknown }
  | { type: 'approval-request'; approvalId: string; summary: string; risk: 'high' }
  | { type: 'data-progress'; label: string; completed: number; total: number };

export interface AgentTransport {
  send(prompt: string, contextRefs?: string[]): AsyncIterable<AgentStreamPart>;
}

export interface ActiveTaskCounts {
  sshSessions: number;
  sftpTransfers: number;
  workflowRuns: number;
  agentRuns: number;
  pendingHitl: number;
  updaterDownloading: boolean;
  totalBlocking: number;
}

export interface QuitGuardStatus {
  allowed: boolean;
  reasons?: string[];
  counts: ActiveTaskCounts;
}

export type GuardChoice = '' | 'wait_completion' | 'install_on_quit' | 'force_snapshot_restart';

export interface UpdaterStatus {
  currentVersion: string;
  latestVersion?: string;
  channel: string;
  checkInterval: string;
  downloadPolicy: string;
  proxyMode: string;
  state: string;
  updateAvailable: boolean;
  skipped: boolean;
  skippedVersion?: string;
  changelog?: string;
  publishedAt?: string;
  assetUrl?: string;
  assetSize: number;
  downloadedBytes: number;
  totalBytes: number;
  progressPercent: number;
  verifyStatus?: '' | 'pass' | 'fail';
  verified: boolean;
  stagedPath?: string;
  installOnQuit: boolean;
  lastCheckedAt?: string;
  lastError?: string;
  activeSnapshotId?: string;
  guardStatus?: QuitGuardStatus;
  pendingChoice?: string;
  restartPending: boolean;
}

export interface BackupSnapshotInfo {
  id: string;
  createdAt: string;
  version: string;
  reason?: string;
  dir: string;
  settingsSha256: string;
  dbSha256: string;
  files: string[];
}

export function detectRuntimeMode(): RuntimeMode {
  if (typeof window === 'undefined') return 'standalone';
  const w = window as unknown as {
    _wails?: unknown;
    wails?: unknown;
    chrome?: { webview?: { postMessage?: unknown } };
    webkit?: { messageHandlers?: { external?: { postMessage?: unknown } } };
    __ROUTEHELM_HTTP_API__?: string;
  };
  if (
    w._wails ||
    w.wails ||
    Boolean(w.chrome?.webview?.postMessage || w.webkit?.messageHandlers?.external?.postMessage)
  ) {
    return 'wails';
  }
  if (
    w.__ROUTEHELM_HTTP_API__ ||
    new URLSearchParams(window.location.search).get('api') ||
    document.querySelector('meta[name="routehelm-api"]')
  ) {
    return 'http';
  }
  return 'standalone';
}

function getHttpApiBase(): string {
  if (typeof window === 'undefined') return '';
  const w = window as unknown as { __ROUTEHELM_HTTP_API__?: string };
  if (w.__ROUTEHELM_HTTP_API__) return w.__ROUTEHELM_HTTP_API__.replace(/\/$/, '');
  const q = new URLSearchParams(window.location.search).get('api');
  if (q) return q.replace(/\/$/, '');
  const meta = document.querySelector('meta[name="routehelm-api"]')?.getAttribute('content');
  return meta ? meta.replace(/\/$/, '') : '';
}

export function getHttpBridgeToken(): string {
  if (typeof window === 'undefined') return '';
  const w = window as unknown as { __ROUTEHELM_BRIDGE_TOKEN__?: string };
  if (w.__ROUTEHELM_BRIDGE_TOKEN__) return w.__ROUTEHELM_BRIDGE_TOKEN__.trim();
  const meta = document.querySelector('meta[name="rh-bridge-token"]')?.getAttribute('content');
  return meta ? meta.trim() : '';
}

export function getHttpAuthHeaders(extra?: Record<string, string>): Record<string, string> {
  const headers: Record<string, string> = { ...(extra ?? {}) };
  const token = getHttpBridgeToken();
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }
  return headers;
}

const latestHttpRpcSettingsRevByBase = new Map<string, number>();

export interface LogSubscribeOptions {
  /** Optional topic whitelist so subscribers never wake on unrelated high-freq streams (e.g. ssh:data / probe:telemetry). */
  events?: readonly string[];
}

interface FilteredSubscriber {
  handler: (event: string, data: unknown) => void;
  filter: Set<string> | null;
}

interface HttpSseHub {
  base: string;
  token: string;
  es: EventSource;
  hasConnectedOnce: boolean;
  lastSseRev: number;
  subscribers: Set<FilteredSubscriber>;
}

interface WailsEventHub {
  subscribers: Set<FilteredSubscriber>;
  boundTopics: Map<string, () => void>;
  runtimePromise: Promise<typeof import('@wailsio/runtime')> | null;
  runtime: typeof import('@wailsio/runtime') | null;
  disposed: boolean;
}

let activeHttpSse: HttpSseHub | null = null;
let activeWailsHub: WailsEventHub | null = null;

async function callBackend<T>(
  serviceMethod: string,
  httpPayload?: unknown,
  wailsArgs: unknown[] = [],
): Promise<T> {
  const mode = detectRuntimeMode();
  if (mode === 'wails') {
    const [svcName, methodName] = serviceMethod.split('.');
    const bindings = (await import('@bindings/routehelm/internal/app/index.js')) as unknown as Record<
      string,
      Record<string, (...args: unknown[]) => Promise<T>>
    >;
    const svc = bindings[svcName];
    if (!svc || typeof svc[methodName] !== 'function') {
      throw new Error(`Wails binding not found: ${serviceMethod}`);
    }
    try {
      return await svc[methodName](...wailsArgs);
    } catch (rawErr: unknown) {
      const msg = rawErr instanceof Error ? rawErr.message : String(rawErr);
      if (msg.trim().startsWith('{')) {
        try {
          const parsed = JSON.parse(msg) as { code?: string; message?: string; details?: unknown };
          if (parsed && (parsed.code || parsed.message || parsed.details !== undefined)) {
            const err = new Error(parsed.message || msg) as Error & {
              code?: string;
              details?: unknown;
            };
            err.code = parsed.code;
            err.details = parsed.details;
            throw err;
          }
        } catch (parseOrRethrow) {
          if (parseOrRethrow instanceof Error && 'code' in parseOrRethrow) {
            throw parseOrRethrow;
          }
        }
      }
      throw rawErr;
    }
  }
  if (mode === 'http') {
    const base = getHttpApiBase();
    const res = await fetch(`${base}/api/rpc/${serviceMethod}`, {
      method: 'POST',
      headers: getHttpAuthHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(httpPayload ?? {}),
    });
    const revHeader = Number(res.headers?.get?.('X-RouteHelm-Settings-Rev') || '0');
    if (Number.isFinite(revHeader) && revHeader > 0) {
      const prevRev = latestHttpRpcSettingsRevByBase.get(base) ?? 0;
      if (revHeader > prevRev) {
        latestHttpRpcSettingsRevByBase.set(base, revHeader);
      }
    }
    const data = (await res.json()) as {
      result?: T;
      error?: { code: string; message: string; details?: unknown };
    };
    if (!res.ok || data.error) {
      const err = new Error(data.error?.message || `HTTP ${res.status}`) as Error & {
        code?: string;
        details?: unknown;
      };
      err.code = data.error?.code;
      err.details = data.error?.details;
      throw err;
    }
    return data.result as T;
  }
  throw new Error('Standalone mode should not invoke network callBackend');
}

// --- Standalone stateful simulation (0 network requests for spec ui-check / vite preview) ---

interface StandaloneState {
  settings: Settings;
  undoStack: Settings[];
  pendingHITL: Map<string, { ops: PatchRequest['ops']; next: Settings }>;
  credentials: Array<CredentialMeta & { _secret: string }>;
  logs: LogEntry[];
  hosts: HostRecord[];
  hostLogs: HostLogRecord[];
  hostRuns: HostWorkflowRunRecord[];
  sshSessions: Map<string, { sessionId: string; hostId: string; hostName: string; scrollback: string; cwd: string; cols: number; rows: number; seq: number }>;
  sftpFiles: Map<string, Map<string, { content: string; isDir: boolean; binary?: boolean; mode: string; readonly?: boolean }>>;
  agentSessions: AgentSession[];
  agentMessages: Map<string, UIMessage[]>;
  agentHitl: Map<string, AgentHITLState>;
  agentSecretPrompts: Map<string, SecretPromptState>;
  agentCatalog: ModelsDevCatalog;
  magpieStatus: MagpieStatus;
  dataDirInfo: DataDirInfoDTO;
  singBoxInfo: ManagedSingBoxInfo;
  activeRuns: Set<string>;
  activeRunMeta: Map<
    string,
    { sessionId: string; messageId: string; timer: ReturnType<typeof setTimeout> | null }
  >;
  updaterStatus: UpdaterStatus;
  snapshots: BackupSnapshotInfo[];
  setupConnectorOverrides: Map<
    string,
    {
      status: ConnectorHealthStatus;
      accountLabel: string;
      keyFingerprint: string;
      keyVersion: number;
      scopes: string[];
      missingScopes: string[];
      expiresOn?: string;
      expiringSoon?: boolean;
      lastVerifiedAt?: string;
      lastError?: string;
    }
  >;
  setupExtraConnectors: SetupInboxItem[];
  listeners: Set<(ev: string, data: unknown) => void>;
}

function makeSeededProbe(
  hostId: string,
  os: string,
  virt: string,
  bbrStatus: string,
  cpuUsagePct: number,
  ramUsedMb: number,
  ramTotalMb: number,
  avgRttMs: number,
  lossPct: number,
  fraudScore: number,
  riskLevel: string,
  unlock: UnlockStatus[],
): string {
  const snap: ProbeSnapshot = {
    hostId,
    facts: {
      os,
      kernel: '6.1.0-26-amd64',
      arch: 'x86_64',
      virt,
      serviceManager: virt === 'lxc' ? 'openrc' : 'systemd',
      privilegeCmd: virt === 'lxc' ? 'doas' : 'root',
      cpuModel: 'AMD EPYC 7763',
      cpuCores: 2,
      cpuUsagePct,
      ramUsedMb,
      ramTotalMb,
      swapUsedMB: 0,
      swapTotalMB: 512,
      diskUsedGb: 6.4,
      diskTotalGb: 40,
      bbrStatus,
      publicIp: '203.0.113.42',
      publicIPv4: '203.0.113.42',
      isNatEgress: virt === 'lxc' || virt === 'podman',
      dnsServers: ['1.1.1.1', '8.8.8.8'],
      usedBwGb: 312,
      monthlyBwGb: 1000,
      networkMode: virt === 'lxc' ? 'nat' : 'public_ip',
      collectedAt: '2026-11-27T21:00:00Z',
    },
    network: {
      avgRttMs,
      minRttMs: Math.max(1, avgRttMs - 3),
      maxRttMs: avgRttMs + 4,
      lossPct,
      samples: 8,
      reachable: avgRttMs >= 0,
    },
    directProbe: {
      physicalDirectReachable: avgRttMs >= 0,
      physicalDirectRttMs: avgRttMs >= 0 ? avgRttMs + 4 : -1,
      physicalNicName: 'WLAN',
      physicalLocalIp: '192.168.1.24',
      probedAt: '2026-11-27T21:00:00Z',
    },
    ipQuality: {
      ipv4: '203.0.113.42',
      asn: 'AS24940',
      org: 'Example Backbone',
      region: 'Tokyo, JP',
      ipType: fraudScore <= 50 ? 'native' : 'broadcast',
      usageType: fraudScore > 50 ? 'datacenter' : 'isp',
      isNative: fraudScore <= 50,
      riskSources: [
        { provider: 'IPPure', score: Math.max(0, fraudScore - 4), riskLevel },
        { provider: 'Scamalytics', score: fraudScore, riskLevel },
        { provider: 'ipapi.is', score: Math.min(100, fraudScore + 3), riskLevel },
      ],
      blacklistClean: fraudScore <= 70,
      blacklistCount: fraudScore > 70 ? 2 : 0,
      blacklistChecked: 12,
      unlock,
      collectedAt: '2026-11-27T21:00:00Z',
    },
    unlock,
    fraud: { score: fraudScore, riskLevel, provider: 'Scamalytics' },
    probedAt: '2026-11-27T21:00:00Z',
    stale: false,
  };
  return JSON.stringify(snap);
}

const defaultSftpFs = (): Map<string, { content: string; isDir: boolean; binary?: boolean; mode: string; readonly?: boolean }> =>
  new Map([
    ['/', { content: '', isDir: true, mode: '0755' }],
    ['/etc', { content: '', isDir: true, mode: '0755' }],
    ['/etc/sing-box', { content: '', isDir: true, mode: '0755' }],
    [
      '/etc/sing-box/config.json',
      {
        content: '{\n  "log": {\n    "level": "info"\n  },\n  "inbounds": []\n}\n',
        isDir: false,
        mode: '0644',
      },
    ],
    ['/etc/sing-box/ruleset-cn.srs', { content: '', isDir: false, binary: true, mode: '0644' }],
    ['/readonly', { content: '', isDir: true, mode: '0555', readonly: true }],
    ['/readonly/locked.conf', { content: '# readonly system config\nlock=true\n', isDir: false, mode: '0444', readonly: true }],
  ]);

const standalone: StandaloneState = {
  settings: defaultSettings(),
  undoStack: [],
  pendingHITL: new Map(),
  credentials: [
    {
      ref: 'vault://ssh/demo_jp01',
      label: 'JP-Tokyo-01 SSH Key',
      kind: 'ssh_private_key',
      hint: 'PEM:OPENSSH PRIVATE KEY',
      keyVersion: 1,
      refCount: 1,
      createdAt: '2026-11-27T12:00:00Z',
      updatedAt: '2026-11-27T12:00:00Z',
      _secret: '-----BEGIN OPENSSH PRIVATE KEY-----\nDEMO_STANDALONE\n-----END OPENSSH PRIVATE KEY-----',
    },
    {
      ref: 'vault://providers/opencode_01',
      label: 'OpenCode Go Token',
      kind: 'llm_api_key',
      hint: '****9f2a',
      keyVersion: 1,
      refCount: 0,
      createdAt: '2026-11-27T12:05:00Z',
      updatedAt: '2026-11-27T12:05:00Z',
      _secret: 'sk-demo-standalone-9f2a',
    },
  ],
  logs: [
    {
      id: 'log-1',
      timestamp: '2026-11-27T21:00:00.000Z',
      category: 'system',
      level: 'info',
      source: 'app.bootstrap',
      message: 'RouteHelm initialized using vault://ssh/demo_jp01 [REDACTED_SECRET]',
    },
    {
      id: 'log-2',
      timestamp: '2026-11-27T21:02:11.000Z',
      category: 'config',
      level: 'info',
      source: 'settings.schema',
      message: 'Loaded settings.json schema v1 (downloadPolicy=notify-only)',
    },
    {
      id: 'log-3',
      timestamp: '2026-11-27T21:05:44.000Z',
      category: 'alert',
      level: 'warn',
      source: 'vault.guard',
      message: 'Blocked plaintext secret pattern; use vault:// handle instead',
    },
  ],
  hosts: [
    {
      id: 'jp-tokyo-01',
      name: 'JP-Tokyo-01',
      host: '203.0.113.42',
      port: 22,
      username: 'root',
      credRef: 'vault://ssh/demo_jp01',
      hostKeyFp: 'SHA256:DemoTokyoFingerprint01',
      tagsJson: '["直连","日本"]',
      autoTagsJson: JSON.stringify({
        dims: {
          net_env: { value: 'dual_stack', labelZh: '公网双栈', labelEn: 'Dual Stack', tone: 'primary', source: 'official.host.facts', updatedAt: '2026-12-02T02:00:00Z' },
          ip_type: { value: 'native', labelZh: '原生IP', labelEn: 'Native IP', tone: 'success', source: 'official.ip.quality', updatedAt: '2026-12-02T02:00:00Z' },
          ip_risk: { value: 'low', labelZh: '低风控', labelEn: 'Low Risk', tone: 'success', source: 'official.ip.quality', updatedAt: '2026-12-02T02:00:00Z' },
          unlock: { value: 'full', labelZh: '全解锁', labelEn: 'Full Unlock', tone: 'primary', source: 'official.ip.quality', updatedAt: '2026-12-02T02:00:00Z' },
          speed: { value: 'fast', labelZh: '高速', labelEn: 'Fast', tone: 'success', source: 'official.speedtest.nic', updatedAt: '2026-12-02T02:00:00Z' },
          probe: { value: 'online', labelZh: '探针在线', labelEn: 'Probe Online', tone: 'success', source: 'probe.hub', updatedAt: '2026-12-02T02:00:00Z' },
        },
        muted: [],
      }),
      role: 'direct',
      provider: 'TokyoKVM',
      region: 'JP-TYO',
      expireDate: '2027-03-15',
      monthlyBwGb: 1000,
      usedBwGb: 312,
      status: 'online',
      lastRttMs: 38,
      factsJson: '{}',
      probeJson: makeSeededProbe(
        'jp-tokyo-01',
        'Debian GNU/Linux 12 (bookworm)',
        'kvm',
        'bbr + fq',
        14,
        420,
        2048,
        38,
        0,
        18,
        'low',
        [
          { service: 'ChatGPT', status: 'Unlocked', region: 'JP' },
          { service: 'Claude', status: 'Unlocked', region: 'JP' },
          { service: 'Gemini', status: 'Unlocked', region: 'JP' },
          { service: 'Netflix', status: 'Unlocked', region: 'Full' },
          { service: 'YouTube', status: 'Unlocked', region: 'JP' },
          { service: 'Disney+', status: 'Unlocked', region: 'CDN' },
        ],
      ),
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      notes: 'Primary Tokyo direct node',
      createdAt: '2026-11-27T12:00:00Z',
      updatedAt: '2026-11-27T21:00:00Z',
    },
    {
      id: 'sg-bgp-02',
      name: 'SG-BGP-02',
      host: '198.51.100.22',
      port: 22,
      username: 'ubuntu',
      credRef: 'vault://ssh/demo_jp01',
      hostKeyFp: 'SHA256:DemoSGFingerprint02',
      tagsJson: '["中转","新加坡"]',
      autoTagsJson: JSON.stringify({
        dims: {
          net_env: { value: 'ipv4_only', labelZh: '仅IPv4', labelEn: 'IPv4 Only', tone: 'neutral', source: 'official.host.facts', updatedAt: '2026-12-02T02:00:00Z' },
          ip_type: { value: 'native', labelZh: '原生IP', labelEn: 'Native IP', tone: 'success', source: 'official.ip.quality', updatedAt: '2026-12-02T02:00:00Z' },
          ip_risk: { value: 'low', labelZh: '低风控', labelEn: 'Low Risk', tone: 'success', source: 'official.ip.quality', updatedAt: '2026-12-02T02:00:00Z' },
          unlock: { value: 'ai_only', labelZh: 'AI解锁', labelEn: 'AI Unlock', tone: 'primary', source: 'official.ip.quality', updatedAt: '2026-12-02T02:00:00Z' },
          probe: { value: 'needs_probe', labelZh: '待装探针', labelEn: 'Needs Probe', tone: 'warn', source: 'official.probe.cfsm', updatedAt: '2026-12-02T02:00:00Z' },
        },
        muted: [],
      }),
      role: 'relay',
      provider: 'CloudRelay',
      region: 'SG-SIN',
      expireDate: '2027-06-01',
      monthlyBwGb: 2000,
      usedBwGb: 480,
      status: 'online',
      lastRttMs: 54,
      factsJson: '{}',
      probeJson: makeSeededProbe(
        'sg-bgp-02',
        'Ubuntu 24.04 LTS',
        'kvm',
        'bbr + fq',
        22,
        960,
        4096,
        54,
        0,
        24,
        'low',
        [
          { service: 'ChatGPT', status: 'Unlocked', region: 'SG' },
          { service: 'Claude', status: 'Unlocked', region: 'SG' },
          { service: 'Gemini', status: 'Unlocked', region: 'SG' },
          { service: 'Netflix', status: 'Unlocked', region: 'Full' },
          { service: 'YouTube', status: 'Unlocked', region: 'SG' },
          { service: 'Disney+', status: 'Unlocked', region: 'SG' },
        ],
      ),
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      notes: 'Singapore BGP relay',
      createdAt: '2026-11-27T12:10:00Z',
      updatedAt: '2026-11-27T21:00:00Z',
    },
    {
      id: 'us-lax-03',
      name: 'US-LAX-03',
      host: '192.0.2.88',
      port: 22,
      username: 'root',
      credRef: 'vault://ssh/demo_jp01',
      hostKeyFp: 'SHA256:DemoUSFingerprint03',
      tagsJson: '["落地","美国"]',
      role: 'landing',
      provider: 'LAXEdge',
      region: 'US-LAX',
      expireDate: '2027-09-10',
      monthlyBwGb: 1000,
      usedBwGb: 190,
      status: 'online',
      lastRttMs: 142,
      factsJson: '{}',
      probeJson: makeSeededProbe(
        'us-lax-03',
        'Debian GNU/Linux 12 (bookworm)',
        'kvm',
        'bbr + fq',
        9,
        310,
        2048,
        142,
        0.2,
        12,
        'low',
        [
          { service: 'ChatGPT', status: 'Unlocked', region: 'US' },
          { service: 'Claude', status: 'Unlocked', region: 'US' },
          { service: 'Gemini', status: 'Unlocked', region: 'US' },
          { service: 'Netflix', status: 'Unlocked', region: 'Full' },
          { service: 'YouTube', status: 'Unlocked', region: 'US' },
          { service: 'Disney+', status: 'Unlocked', region: 'Full' },
        ],
      ),
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      notes: 'US West clean landing node',
      createdAt: '2026-11-27T12:20:00Z',
      updatedAt: '2026-11-27T21:00:00Z',
    },
    {
      id: 'bad-vps-04',
      name: 'Bad-VPS-04',
      host: '203.0.113.99',
      port: 22,
      username: 'root',
      credRef: 'vault://ssh/demo_jp01',
      hostKeyFp: 'SHA256:DemoBadFingerprint04',
      tagsJson: '["直连","试用"]',
      role: 'direct',
      provider: 'TrialHost',
      region: 'US-MIA',
      expireDate: '2026-12-01',
      monthlyBwGb: 1000,
      usedBwGb: 820,
      status: 'online',
      lastRttMs: 310,
      factsJson: '{}',
      probeJson: makeSeededProbe(
        'bad-vps-04',
        'Debian GNU/Linux 12 (bookworm)',
        'kvm',
        'cubic + pfifo_fast',
        78,
        890,
        1024,
        310,
        12.5,
        88,
        'high',
        [
          { service: 'ChatGPT', status: 'Blocked' },
          { service: 'Claude', status: 'Blocked' },
          { service: 'Gemini', status: 'Blocked' },
          { service: 'Netflix', status: 'Blocked' },
          { service: 'YouTube', status: 'Unlocked', region: 'US' },
          { service: 'Disney+', status: 'Blocked' },
        ],
      ),
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      notes: 'High fraud score candidate for circuit-breaker audit',
      createdAt: '2026-11-27T12:30:00Z',
      updatedAt: '2026-11-27T21:00:00Z',
    },
  ],
  hostLogs: [
    {
      id: 'hlog-1',
      hostId: 'jp-tokyo-01',
      category: 'probe',
      level: 'info',
      source: 'probe.network',
      message: 'Zero-write probe completed for jp-tokyo-01 (rtt=38ms)',
      metaJson: '{}',
      createdAt: '2026-11-27T21:00:00Z',
    },
  ],
  hostRuns: [
    {
      id: 'run-108',
      workflowRunId: 'run-108',
      hostId: 'jp-tokyo-01',
      workflowId: 'wf-tokyo-direct',
      workflowName: '东京直连节点部署流',
      status: 'passed',
      triggerSource: 'manual',
      summary: 'System check -> RTT 38ms -> sing-box check OK -> Connectivity PASS',
      logsJson: '[]',
      zeroWrite: false,
      startedAt: '2026-11-27T21:00:00Z',
      finishedAt: '2026-11-27T21:00:03Z',
      createdAt: '2026-11-27T21:00:03Z',
    },
  ],
  sshSessions: new Map(),
  sftpFiles: new Map([
    ['jp-tokyo-01', defaultSftpFs()],
    ['sg-bgp-02', defaultSftpFs()],
    ['us-lax-03', defaultSftpFs()],
    ['bad-vps-04', defaultSftpFs()],
  ]),
  agentSessions: [
    {
      id: 'sess-demo-manual',
      title: 'JP-Tokyo-01 sing-box DoH timeout check',
      category: 'manual',
      pinned: true,
      archived: false,
      unread: false,
      hostIds: ['jp-tokyo-01'],
      providerId: 'magpie-local',
      modelId: 'magpie/qwen3-32b',
      messageCount: 2,
      createdAt: '2026-11-27T20:40:00Z',
      updatedAt: '2026-11-27T21:15:00Z',
    },
    {
      id: 'sess-demo-cron',
      title: 'Cron Hourly Triage: SG-BGP-02 RTT spike',
      category: 'cron_report',
      pinned: false,
      archived: false,
      unread: true,
      hostIds: ['sg-bgp-02'],
      workflowId: 'tpl-05-cron-triage',
      workflowRunId: 'run-cron-102',
      providerId: 'magpie-local',
      modelId: 'magpie/llama3.3-8b',
      messageCount: 1,
      createdAt: '2026-11-27T21:00:00Z',
      updatedAt: '2026-11-27T21:05:00Z',
    },
    {
      id: 'sess-demo-diag',
      title: 'Auto-Diag: Bad-VPS-04 Fraud Gate Rescue',
      category: 'auto_diag',
      pinned: false,
      archived: false,
      unread: false,
      hostIds: ['bad-vps-04'],
      workflowId: 'tpl-01-new-vps-audit',
      workflowRunId: 'run-108',
      workflowNodeId: 'gate_risk_04',
      providerId: 'opencode-go',
      modelId: 'glm-5',
      messageCount: 1,
      createdAt: '2026-11-27T19:30:00Z',
      updatedAt: '2026-11-27T19:35:00Z',
    },
    {
      id: 'sess-demo-multihost',
      title: 'Multi-Host Canary: sing-box config reload',
      category: 'multihost',
      pinned: false,
      archived: false,
      unread: false,
      hostIds: ['jp-tokyo-01', 'sg-bgp-02'],
      providerId: 'magpie-local',
      modelId: 'magpie/qwen3-32b',
      messageCount: 1,
      createdAt: '2026-11-27T18:10:00Z',
      updatedAt: '2026-11-27T18:15:00Z',
    },
  ],
  agentMessages: new Map([
    [
      'sess-demo-manual',
      [
        {
          id: 'msg-demo-1',
          sessionId: 'sess-demo-manual',
          seq: 1,
          role: 'user',
          parts: [{ type: 'text', text: 'Check sing-box DoH timeout on JP-Tokyo-01' }],
          plainText: 'Check sing-box DoH timeout on JP-Tokyo-01',
          contextRefs: [{ type: 'host', id: 'jp-tokyo-01', label: 'JP-Tokyo-01', hostId: 'jp-tokyo-01' }],
          createdAt: '2026-11-27T21:14:00Z',
        },
        {
          id: 'msg-demo-2',
          sessionId: 'sess-demo-manual',
          seq: 2,
          role: 'assistant',
          parts: [
            {
              type: 'tool-call',
              toolCallId: 'tc-1',
              toolName: 'vps.facts.read',
              args: { hostId: 'jp-tokyo-01' },
              status: 'ok',
              durationMs: 320,
              readOnly: true,
            },
            {
              type: 'tool-result',
              toolCallId: 'tc-1',
              toolName: 'vps.facts.read',
              result: { hostId: 'jp-tokyo-01', rttMs: 38, bbr: 'bbr+fq', zeroWrite: true },
              durationMs: 320,
              readOnly: true,
            },
            {
              type: 'text',
              text: 'Read-only diagnostics complete: JP-Tokyo-01 RTT is 38ms with bbr+fq active. Zero disk writes performed.',
            },
          ],
          plainText: 'Read-only diagnostics complete: JP-Tokyo-01 RTT is 38ms with bbr+fq active. Zero disk writes performed.',
          providerId: 'magpie-local',
          modelId: 'magpie/qwen3-32b',
          latencyMs: 640,
          createdAt: '2026-11-27T21:15:00Z',
        },
      ],
    ],
  ]),
  agentHitl: new Map(),
  agentSecretPrompts: new Map(),
  agentCatalog: {
    source: 'seed',
    syncedAt: '2026-11-27T21:00:00Z',
    providerCount: 7,
    modelCount: 14,
    providers: [
      {
        id: 'opencode-go',
        name: 'OpenCode Go',
        api: 'https://opencode.ai/zen/v1',
        models: [
          { id: 'glm-5', providerId: 'opencode-go', name: 'GLM-5', contextLen: 128000, outputLen: 16384, toolCall: true, reasoning: true, inputCost: 0.5, outputCost: 1.5 },
          { id: 'kimi-k2.5', providerId: 'opencode-go', name: 'Kimi K2.5', contextLen: 200000, outputLen: 32768, toolCall: true, reasoning: true, inputCost: 0.8, outputCost: 2.4 },
          { id: 'claude-sonnet-4', providerId: 'opencode-go', name: 'Claude Sonnet 4', contextLen: 200000, outputLen: 16384, toolCall: true, reasoning: true, inputCost: 3, outputCost: 15 },
        ],
      },
      {
        id: 'ollama-cloud',
        name: 'Ollama Cloud',
        api: 'https://ollama.com/v1',
        models: [
          { id: 'qwen2.5-72b', providerId: 'ollama-cloud', name: 'Qwen 2.5 72B', contextLen: 128000, outputLen: 8192, toolCall: true, reasoning: false, inputCost: 0.4, outputCost: 0.9 },
          { id: 'llama3.3-70b', providerId: 'ollama-cloud', name: 'Llama 3.3 70B', contextLen: 128000, outputLen: 8192, toolCall: true, reasoning: false, inputCost: 0.35, outputCost: 0.8 },
        ],
      },
      {
        id: 'openrouter',
        name: 'OpenRouter',
        api: 'https://openrouter.ai/api/v1',
        models: [
          { id: 'anthropic/claude-sonnet-4', providerId: 'openrouter', name: 'Claude Sonnet 4 (OR)', contextLen: 200000, outputLen: 16384, toolCall: true, reasoning: true, inputCost: 3, outputCost: 15 },
          { id: 'openai/gpt-4.1', providerId: 'openrouter', name: 'GPT-4.1 (OR)', contextLen: 1000000, outputLen: 32768, toolCall: true, reasoning: false, inputCost: 2, outputCost: 8 },
        ],
      },
      {
        id: 'openai',
        name: 'OpenAI',
        api: 'https://api.openai.com/v1',
        models: [
          { id: 'gpt-4.1', providerId: 'openai', name: 'GPT-4.1', contextLen: 1000000, outputLen: 32768, toolCall: true, reasoning: false, inputCost: 2, outputCost: 8 },
        ],
      },
      {
        id: 'anthropic',
        name: 'Anthropic',
        api: 'https://api.anthropic.com/v1',
        models: [
          { id: 'claude-sonnet-4-20250514', providerId: 'anthropic', name: 'Claude Sonnet 4', contextLen: 200000, outputLen: 16384, toolCall: true, reasoning: true, inputCost: 3, outputCost: 15 },
        ],
      },
      {
        id: 'deepseek',
        name: 'DeepSeek',
        api: 'https://api.deepseek.com/v1',
        models: [
          { id: 'deepseek-chat', providerId: 'deepseek', name: 'DeepSeek V3', contextLen: 128000, outputLen: 8192, toolCall: true, reasoning: false, inputCost: 0.27, outputCost: 1.1 },
          { id: 'deepseek-reasoner', providerId: 'deepseek', name: 'DeepSeek R1', contextLen: 128000, outputLen: 16384, toolCall: true, reasoning: true, inputCost: 0.55, outputCost: 2.19 },
        ],
      },
      {
        id: 'google',
        name: 'Google',
        api: 'https://generativelanguage.googleapis.com/v1beta/openai',
        models: [
          { id: 'gemini-2.5-pro', providerId: 'google', name: 'Gemini 2.5 Pro', contextLen: 1000000, outputLen: 65536, toolCall: true, reasoning: true, inputCost: 1.25, outputCost: 10 },
        ],
      },
    ],
  },
  magpieStatus: {
    detected: true,
    endpoint: 'http://127.0.0.1:3425/v1',
    models: ['magpie/qwen3-32b', 'magpie/llama3.3-8b'],
    latencyMs: 12,
    discoverySource: 'process',
    version: '0.1.5106',
  },
  dataDirInfo: {
    dataDir: '~/RouteHelm',
    cacheDir: '~/AppData/Local/RouteHelm/cache',
    flowsDir: '~/RouteHelm/flows',
    skillsDir: '~/RouteHelm/skills',
    workspaceBinDir: '~/RouteHelm/workspace/bin',
    workspaceRunsDir: '~/RouteHelm/workspace/runs',
    webView2Dir: '~/AppData/Local/RouteHelm/cache/webview2',
    bootstrapPath: '~/AppData/Roaming/RouteHelm/bootstrap.json',
    mode: 'default',
    portable: false,
    needsConfirm: false,
    legacyDir: '',
    legacyDetected: false,
  },
  singBoxInfo: {
    installed: true,
    path: '~/RouteHelm/workspace/bin/sing-box',
    expectedPath: '~/RouteHelm/workspace/bin/sing-box',
    source: 'managed',
    version: '1.11.4',
  },
  activeRuns: new Set(),
  activeRunMeta: new Map(),
  updaterStatus: {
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
  },
  snapshots: [],
  setupConnectorOverrides: new Map([
    [
      'narwhal-cloud',
      {
        status: 'ready',
        accountLabel: 'user_demo@narwhal',
        keyFingerprint: 'rnm_standalone_demo_8821',
        keyVersion: 1,
        scopes: ['vps:list', 'nat:ports', 'billing:read'],
        missingScopes: [],
        lastVerifiedAt: '2026-12-05T08:00:00Z',
      },
    ],
  ]),
  setupExtraConnectors: [],
  listeners: new Set(),
};

interface BuiltinConnectorBlueprint {
  id: string;
  name: string;
  nameEn: string;
  category: string;
  baseUrl: string;
  desc: string;
  descEn: string;
  consoleUrl: string;
  consoleLabel: string;
  consoleLabelEn: string;
  formatHint: string;
  formatHintEn: string;
  guideSteps: string[];
  guideStepsEn: string[];
  quickActions: SetupQuickAction[];
}

const STANDALONE_BUILTIN_CONNECTORS: BuiltinConnectorBlueprint[] = [
  {
    id: 'narwhal-cloud',
    name: '独角鲸云',
    nameEn: 'Narwhal Cloud',
    category: 'vps',
    baseUrl: 'https://api.fuckip.me/api/v1',
    desc: '同步 VPS 主机与 NAT 映射端口、查看余额与实例状态',
    descEn: 'Sync VPS hosts, NAT port mappings, balance, and instance status',
    consoleUrl: 'https://fuckip.me',
    consoleLabel: '打开独角鲸云控制台',
    consoleLabelEn: 'Open Narwhal Cloud Console',
    formatHint: '以 rnm_ 开头的 API Key（不要复制浏览器 Cookie 或登录 JWT）',
    formatHintEn: 'API Key starting with rnm_ (do not paste browser cookies or login JWT)',
    guideSteps: [
      '登录独角鲸云控制台 -> 点击右上角「个人资料 -> API Key」。',
      '复制以 rnm_ 开头的长期密钥（若尚未生成，点击「生成 API Key」）。',
      '将密钥粘贴到下方，系统会先调 GET /user/me 验通；后续同步主机返回的 SSH 密码将自动拦截封存进 Vault。',
    ],
    guideStepsEn: [
      'Sign in to Narwhal Cloud console -> click Profile -> API Key.',
      'Copy the long-lived key starting with rnm_ (generate one if none exists).',
      'Paste it below. RouteHelm verifies via GET /user/me first; SSH passwords in sync responses are sealed into Vault automatically.',
    ],
    quickActions: [
      {
        id: 'narwhal-sync-vps',
        label: '同步 VPS 与 NAT 端口',
        labelEn: 'Sync VPS & NAT Ports',
        prompt: '使用独角鲸云连接器同步最新 VPS 实例和 NAT 端口映射列表（只读检查并展示差异）。',
      },
      {
        id: 'narwhal-balance',
        label: '查看余额与实例',
        labelEn: 'Check Balance & Instances',
        prompt: '调用独角鲸云连接器查询当前账号余额与实例到期情况。',
      },
    ],
  },
  {
    id: 'cloudflare',
    name: 'Cloudflare',
    nameEn: 'Cloudflare',
    category: 'dns_edge',
    baseUrl: 'https://api.cloudflare.com/client/v4',
    desc: '管理名下域名 DNS 解析、部署探针面板、绑定订阅域名',
    descEn: 'Manage DNS records, deploy Probe Panel to Workers, and bind subscription domains',
    consoleUrl:
      'https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=%5B%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%2C%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_scripts%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_routes%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22d1%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22account_settings%22%2C%22type%22%3A%22read%22%7D%5D&accountId=%2A&zoneId=all&name=RouteHelm',
    consoleLabel: '一键打开 Cloudflare 预填授权页',
    consoleLabelEn: 'Open Pre-filled Cloudflare Token Setup',
    formatHint: '约 40 位字母数字/下划线自定义 API Token（不要填 Global API Key 或账号密码）',
    formatHintEn: 'Custom API Token (~40 chars; never use Global API Key or account password)',
    guideSteps: [
      '点击右上角「一键打开 Cloudflare 预填授权页」，在系统浏览器中自动预填 RouteHelm 名称与 Zone/DNS/Workers/D1 最小权限。',
      '确认权限无误后点击页面底部 Continue to summary -> Create Token。',
      '立刻复制仅显示一次的 API Token 并粘贴到下方输入框验通封存。',
    ],
    guideStepsEn: [
      'Click "Open Pre-filled Cloudflare Token Setup" above to open your browser with the RouteHelm name and least-privilege Zone/DNS/Workers/D1 scopes pre-checked.',
      'Review the permissions, then click Continue to summary -> Create Token.',
      'Copy the one-time API Token and paste it below to verify and seal it locally.',
    ],
    quickActions: [
      {
        id: 'cf-list-zones',
        label: '查看名下域名',
        labelEn: 'List Domains',
        prompt: '通过 Cloudflare 连接器列出当前账号下的所有域名 Zone 及状态。',
      },
      {
        id: 'cf-dns-manage',
        label: '新增/更新 DNS',
        labelEn: 'Manage DNS Records',
        prompt: '帮我查看并管理 Cloudflare 域名 DNS 解析记录。',
      },
      {
        id: 'cf-deploy-panel',
        label: '部署探针面板到 CF',
        labelEn: 'Deploy Probe Panel to CF',
        prompt: 'open:probe_panel',
      },
    ],
  },
  {
    id: 'webshare',
    name: 'Webshare',
    nameEn: 'Webshare',
    category: 'proxy',
    baseUrl: 'https://proxy.webshare.io/api/v2',
    desc: '拉取静态住宅代理（自动挂中转），解锁 AI 严选落地槽位',
    descEn: 'Fetch static residential proxies (auto-chained via relay) for clean AI landing slots',
    consoleUrl: 'https://proxy.webshare.io/userapi/keys',
    consoleLabel: '打开 Webshare API Keys 页面',
    consoleLabelEn: 'Open Webshare API Keys',
    formatHint: '纯字母数字 API Token（不要粘贴 http://user:pass@ip:port 单条代理链接）',
    formatHintEn: 'Alphanumeric API Token (do not paste an http://user:pass@ip:port proxy URI)',
    guideSteps: [
      '登录 Webshare 后台 -> 左侧菜单点击 API -> Keys。',
      '复制页面上方的 API Token（如尚未创建，点 Create New Key 生成）。',
      '粘贴到下方验通；后续同步代理列表时，代理密码自动拦截封存进 Vault 并自动绑定中转组。',
    ],
    guideStepsEn: [
      'Sign in to Webshare dashboard -> open API -> Keys in the left menu.',
      'Copy the API Token at the top (or click Create New Key).',
      'Paste below to verify. Synced proxy credentials are sealed into Vault and chained safely.',
    ],
    quickActions: [
      {
        id: 'webshare-sync',
        label: '同步住宅代理到节点池',
        labelEn: 'Sync Residential Proxies',
        prompt: '调用 Webshare 连接器同步最新静态住宅代理列表到节点池（密码自动进 Vault）。',
      },
      {
        id: 'webshare-quota',
        label: '查看配额',
        labelEn: 'Check Quota',
        prompt: '调用 Webshare 连接器查看当前住宅代理配额与套餐状态。',
      },
    ],
  },
];

function isStandaloneLlmReady(): { ready: boolean; provider: string } {
  const agent = standalone.settings.agent;
  if (!agent?.providers) return { ready: false, provider: '' };
  const primaryId = agent.routing?.primary || '';
  const ordered = Object.entries(agent.providers).sort((a, b) => {
    if (a[0] === primaryId) return -1;
    if (b[0] === primaryId) return 1;
    return (a[1].priority ?? 99) - (b[1].priority ?? 99);
  });
  for (const [id, prov] of ordered) {
    if (!prov || !prov.enabled) continue;
    const isLocal = prov.kind === 'magpie' || (prov.endpoint || '').includes('127.0.0.1');
    if (isLocal || Boolean(prov.secretRef && prov.secretRef.trim())) {
      return { ready: true, provider: id };
    }
  }
  return { ready: false, provider: '' };
}

function evaluateStandaloneHostEligibility(h: HostRecord): PanelHostEligibility {
  let ramTotalMb = 0;
  let diskAvailGb = 0;
  let netMode = (h.networkMode || '').trim().toLowerCase();
  if (h.probeJson) {
    try {
      const parsed = JSON.parse(h.probeJson) as {
        facts?: { ramTotalMb?: number; diskTotalGb?: number; diskUsedGb?: number; networkMode?: string };
      };
      if (parsed?.facts) {
        ramTotalMb = parsed.facts.ramTotalMb ?? 0;
        if ((parsed.facts.diskTotalGb ?? 0) > 0) {
          diskAvailGb = Math.max(0, (parsed.facts.diskTotalGb ?? 0) - (parsed.facts.diskUsedGb ?? 0));
        }
        if (!netMode && parsed.facts.networkMode) {
          netMode = parsed.facts.networkMode.trim().toLowerCase();
        }
      }
    } catch {
      // ignore malformed probeJson
    }
  }
  const reasonsZh: string[] = [];
  const reasonsEn: string[] = [];
  if (netMode === 'nat') {
    reasonsZh.push('NAT 主机（无独立公网 80/443）');
    reasonsEn.push('NAT host (no dedicated public IP)');
  }
  if (ramTotalMb > 0 && ramTotalMb < 512) {
    reasonsZh.push(`内存 ${ramTotalMb}MB (<512MB)`);
    reasonsEn.push(`RAM ${ramTotalMb}MB (<512MB)`);
  }
  if (diskAvailGb > 0 && diskAvailGb < 1.5) {
    reasonsZh.push(`可用盘 ${diskAvailGb.toFixed(1)}GB (<1.5GB)`);
    reasonsEn.push(`Free disk ${diskAvailGb.toFixed(1)}GB (<1.5GB)`);
  }
  const eligible = reasonsZh.length === 0;
  return {
    hostId: h.id,
    hostName: h.name,
    name: h.name,
    address: `${h.host}:${h.port || 22}`,
    host: h.host,
    region: h.region,
    networkMode: netMode || 'public_ip',
    memTotalMb: ramTotalMb,
    diskAvailGb: Number(diskAvailGb.toFixed(1)),
    eligible,
    reason: eligible
      ? `独立公网 IP · ${ramTotalMb || 1024}MB 内存 · ${(diskAvailGb || 10).toFixed(1)}GB 可用盘`
      : reasonsZh.join(' + '),
    reasonEn: eligible
      ? `Public IP · ${ramTotalMb || 1024}MB RAM · ${(diskAvailGb || 10).toFixed(1)}GB free disk`
      : reasonsEn.join(' + '),
    reasons: reasonsZh,
    reasonsEn,
  };
}

function buildStandaloneSetupInbox(): SetupInboxStatus {
  const llm = isStandaloneLlmReady();
  const hostResults = standalone.hosts.map(evaluateStandaloneHostEligibility);
  const eligibleHosts = hostResults.filter((h) => h.eligible);
  const excludedHosts = hostResults.filter((h) => !h.eligible);
  const probeHub = standalone.settings.probeHub;
  const panelConfigured = Boolean(
    probeHub &&
      probeHub.mode &&
      probeHub.mode !== 'disabled' &&
      (probeHub.endpoint || probeHub.cfWorkerUrl || probeHub.fallbackHostId),
  );
  const targetLabel = panelConfigured
    ? probeHub?.cfCustomDomain || probeHub?.cfWorkerUrl || probeHub?.endpoint || probeHub?.fallbackHostId || 'Hub'
    : '';

  const probePanel: SetupProbePanelStatus = {
    configured: panelConfigured,
    activeBackend: panelConfigured ? probeHub?.mode || 'host' : '',
    targetLabel,
    endpoint: probeHub?.endpoint || probeHub?.cfWorkerUrl || '',
    eligibleHosts,
    excludedHosts,
  };

  if (!llm.ready) {
    return {
      llmReady: false,
      llmProvider: '',
      pendingCount: 0,
      expiredCount: 0,
      items: [],
      probePanel,
    };
  }

  const userConnectors = new Map<string, ConnectorConfig>();
  for (const c of standalone.settings.connectors ?? []) {
    userConnectors.set(c.id, c);
  }

  const items: SetupInboxItem[] = STANDALONE_BUILTIN_CONNECTORS.map((bp) => {
    const ov = standalone.setupConnectorOverrides.get(bp.id);
    const userCfg = userConnectors.get(bp.id);
    const status: ConnectorHealthStatus =
      ov?.status ??
      (userCfg?.healthStatus as ConnectorHealthStatus | undefined) ??
      (userCfg?.secretRef ? 'ready' : 'unconfigured');
    return {
      id: bp.id,
      kind: 'connector',
      builtin: true,
      name: bp.name,
      nameEn: bp.nameEn,
      category: bp.category,
      baseUrl: userCfg?.baseUrl || bp.baseUrl,
      status,
      accountLabel: ov?.accountLabel ?? userCfg?.accountLabel ?? '',
      scopes: ov?.scopes ?? userCfg?.scopes ?? [],
      missingScopes: ov?.missingScopes ?? userCfg?.missingScopes ?? [],
      expiresOn: ov?.expiresOn ?? userCfg?.expiresOn ?? '',
      expiringSoon: ov?.expiringSoon ?? false,
      lastVerifiedAt: ov?.lastVerifiedAt ?? userCfg?.lastVerifiedAt ?? '',
      lastError: ov?.lastError ?? '',
      keyVersion: ov?.keyVersion ?? (status === 'ready' || status === 'partial' ? 1 : 0),
      desc: bp.desc,
      descEn: bp.descEn,
      consoleUrl: bp.consoleUrl,
      consoleLabel: bp.consoleLabel,
      consoleLabelEn: bp.consoleLabelEn,
      formatHint: bp.formatHint,
      formatHintEn: bp.formatHintEn,
      guideSteps: bp.guideSteps,
      guideStepsEn: bp.guideStepsEn,
      quickActions: bp.quickActions,
    };
  });

  const builtinIds = new Set(STANDALONE_BUILTIN_CONNECTORS.map((b) => b.id));
  for (const extra of standalone.setupExtraConnectors) {
    items.push({ ...extra });
  }
  for (const uc of standalone.settings.connectors ?? []) {
    if (builtinIds.has(uc.id) || standalone.setupExtraConnectors.some((e) => e.id === uc.id)) {
      continue;
    }
    items.push({
      id: uc.id,
      kind: 'connector',
      builtin: false,
      name: uc.name,
      baseUrl: uc.baseUrl,
      status: (uc.healthStatus as ConnectorHealthStatus | undefined) ?? (uc.secretRef ? 'ready' : 'unconfigured'),
      accountLabel: uc.accountLabel ?? '',
      scopes: uc.scopes ?? [],
      missingScopes: uc.missingScopes ?? [],
      expiresOn: uc.expiresOn ?? '',
      lastVerifiedAt: uc.lastVerifiedAt ?? '',
      keyVersion: uc.secretRef ? 1 : 0,
      desc: uc.notes || uc.baseUrl,
      descEn: uc.notes || uc.baseUrl,
      quickActions: [],
    });
  }

  let pendingCount = 0;
  let expiredCount = 0;
  for (const it of items) {
    if (it.status === 'expired') {
      pendingCount += 1;
      expiredCount += 1;
    } else if (it.builtin && it.status === 'unconfigured') {
      pendingCount += 1;
    }
  }
  if (!probePanel.configured) {
    pendingCount += 1;
  }

  return {
    llmReady: true,
    llmProvider: llm.provider,
    pendingCount,
    expiredCount,
    items,
    probePanel,
  };
}

function normalizeSetupInboxStatus(raw: SetupInboxStatus | null | undefined): SetupInboxStatus {
  const safeItems = Array.isArray(raw?.items)
    ? raw.items.map((it) => ({
        ...it,
        scopes: Array.isArray(it.scopes) ? it.scopes : [],
        missingScopes: Array.isArray(it.missingScopes) ? it.missingScopes : [],
        guideSteps: Array.isArray(it.guideSteps) ? it.guideSteps : [],
        guideStepsEn: Array.isArray(it.guideStepsEn) ? it.guideStepsEn : [],
        quickActions: Array.isArray(it.quickActions) ? it.quickActions : [],
      }))
    : [];
  const rawPanel = raw?.probePanel;
  return {
    llmReady: Boolean(raw?.llmReady),
    llmProvider: raw?.llmProvider ?? '',
    pendingCount: typeof raw?.pendingCount === 'number' ? raw.pendingCount : 0,
    expiredCount: typeof raw?.expiredCount === 'number' ? raw.expiredCount : 0,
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

function normalizeVerifyConnectorKeyResult(
  raw: VerifyConnectorKeyResult | null | undefined,
): VerifyConnectorKeyResult {
  return {
    ok: Boolean(raw?.ok),
    outcome: raw?.outcome ?? 'error',
    message: raw?.message ?? '',
    messageEn: raw?.messageEn,
    strippedPrefix: Boolean(raw?.strippedPrefix),
    connectorId: raw?.connectorId,
    accountLabel: raw?.accountLabel,
    prevAccountLabel: raw?.prevAccountLabel,
    keyVersion: raw?.keyVersion,
    expiresOn: raw?.expiresOn,
    scopeChecks: Array.isArray(raw?.scopeChecks) ? raw.scopeChecks : [],
    canRetryViaLocalProxy: Boolean(raw?.canRetryViaLocalProxy),
    localProxyListen: raw?.localProxyListen,
    inbox: raw?.inbox ? normalizeSetupInboxStatus(raw.inbox) : undefined,
  };
}

function validateStandaloneConnectorSecretFormat(
  id: string,
  cleaned: string,
): { zh: string; en: string } | null {
  if (id === 'cloudflare') {
    if (cleaned.includes('://') || cleaned.includes('@')) {
      return {
        zh: '这看起来像网址或邮箱，不是 Cloudflare API Token。请回到 API Tokens 页面复制刚创建的自定义 Token。',
        en: 'This looks like a URL or email, not a Cloudflare API Token. Copy the custom token from API Tokens.',
      };
    }
    if (/^[a-f0-9]{37}$/i.test(cleaned)) {
      return {
        zh: '检测到这是 Cloudflare Global API Key（37 位十六进制）。为保障安全，请改用最小权限的自定义 API Token。',
        en: 'Detected a 37-char Cloudflare Global API Key. Use a least-privilege custom API Token instead.',
      };
    }
    if (cleaned.length < 16) {
      return {
        zh: '长度过短，请确认复制了完整的 Cloudflare API Token（通常约 40 位）。',
        en: 'Token is too short. Please copy the complete Cloudflare API Token (~40 characters).',
      };
    }
    return null;
  }
  if (id === 'webshare') {
    if (/^(https?|socks5?):\/\//i.test(cleaned) || (cleaned.includes('@') && cleaned.includes(':'))) {
      return {
        zh: '检测到粘贴的是单条代理链接而非 Webshare API Token。请在 Webshare 左侧 API -> Keys 复制 Token。',
        en: 'Detected a proxy URI instead of a Webshare API Token. Copy the API Token from Webshare API -> Keys.',
      };
    }
    if (cleaned.length < 12) {
      return {
        zh: '长度过短，请确认复制了完整的 Webshare API Token。',
        en: 'Token is too short. Please copy the complete Webshare API Token.',
      };
    }
    return null;
  }
  if (id === 'narwhal-cloud') {
    if (cleaned.startsWith('eyJ') && cleaned.split('.').length === 3) {
      return {
        zh: '检测到这是短期登录 JWT 令牌，很快会过期。请到「个人资料 -> API Key」复制以 rnm_ 开头的长期密钥。',
        en: 'Detected a short-lived login JWT. Copy the long-lived rnm_ API Key from Profile -> API Key.',
      };
    }
    if (!cleaned.startsWith('rnm_')) {
      return {
        zh: '独角鲸云 API Key 应以 rnm_ 开头，请检查是否复制错了字段。',
        en: 'Narwhal Cloud API Key must start with rnm_. Please verify the copied value.',
      };
    }
    return null;
  }
  if (cleaned.length < 6) {
    return {
      zh: '密钥长度过短，请检查输入。',
      en: 'Secret is too short. Please check your input.',
    };
  }
  return null;
}

export function resetStandaloneSetupInbox(): void {
  standalone.setupConnectorOverrides = new Map([
    [
      'narwhal-cloud',
      {
        status: 'ready',
        accountLabel: 'user_demo@narwhal',
        keyFingerprint: 'rnm_standalone_demo_8821',
        keyVersion: 1,
        scopes: ['vps:list', 'nat:ports', 'billing:read'],
        missingScopes: [],
        lastVerifiedAt: '2026-12-05T08:00:00Z',
      },
    ],
  ]);
  standalone.setupExtraConnectors = [];
  const removedSetupIds = new Set(
    standalone.agentSessions.filter((s) => s.category === 'setup').map((s) => s.id),
  );
  if (removedSetupIds.size > 0) {
    standalone.agentSessions = standalone.agentSessions.filter((s) => !removedSetupIds.has(s.id));
    for (const sid of removedSetupIds) {
      standalone.agentMessages.delete(sid);
    }
  }
}

function recordStandaloneSetupAudit(
  sessionId: string | undefined,
  connectorId: string,
  cardStatus: 'completed' | 'cleared',
  outcome: string,
  summary: string,
  summaryEn: string,
  inbox: SetupInboxStatus,
): void {
  const sid = (sessionId || '').trim();
  if (!sid) return;
  const sess = standalone.agentSessions.find((s) => s.id === sid);
  if (!sess) return;
  const msgs = standalone.agentMessages.get(sid) ?? [];
  const updatedItem = inbox.items.find((it) => it.id === connectorId);
  const now = new Date().toISOString();
  const nextMsgs = msgs.map((m) => {
    if (m.role !== 'assistant') return m;
    let changed = false;
    const nextParts = m.parts.map((p) => {
      if (
        p.type === 'tool-result' &&
        p.toolName === 'setup_wizard_card' &&
        p.result &&
        typeof p.result === 'object'
      ) {
        const resObj = p.result as Record<string, unknown>;
        if (resObj.targetId === connectorId && resObj.status === 'active') {
          changed = true;
          return {
            ...p,
            result: {
              ...resObj,
              status: cardStatus,
              outcome,
              summary,
              summaryEn,
              completedAt: now,
              ...(updatedItem ? { item: updatedItem } : {}),
            },
          };
        }
      }
      return p;
    });
    return changed ? { ...m, parts: nextParts } : m;
  });
  const auditMsg: UIMessage = {
    id: `msg-setup-audit-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`,
    sessionId: sid,
    seq: nextMsgs.length + 1,
    role: 'assistant',
    parts: [{ type: 'text', text: summary }],
    plainText: summary,
    createdAt: now,
  };
  const allMsgs = [...nextMsgs, auditMsg];
  standalone.agentMessages.set(sid, allMsgs);
  sess.messageCount = allMsgs.length;
  sess.updatedAt = now;
  emitStandalone('agent:session_updated', {
    sessionId: sess.id,
    title: sess.title,
    updatedAt: now,
    source: 'agent',
  } satisfies AgentSessionUpdatedPayload);
}

type StandaloneRuntimeModule = typeof import('./standalone-runtime');
let standaloneRuntimePromise: Promise<StandaloneRuntimeModule> | null = null;
function loadStandaloneRuntime(): Promise<StandaloneRuntimeModule> {
  if (!standaloneRuntimePromise) {
    standaloneRuntimePromise = import('./standalone-runtime');
  }
  return standaloneRuntimePromise;
}

function emitStandalone(ev: string, data: unknown) {
  for (const fn of standalone.listeners) {
    fn(ev, data);
  }
}

function scrubStandalone(msg: string): string {
  let out = msg;
  for (const c of standalone.credentials) {
    if (c._secret.length >= 4) {
      out = out.replaceAll(c._secret, '[REDACTED_SECRET]');
    }
  }
  out = out.replace(/sk-[A-Za-z0-9_-]{8,}/g, '[REDACTED_SECRET]');
  return out;
}

function setByPath(target: Record<string, unknown>, path: string, value: unknown): void {
  const parts = validatePatchPath(path);
  let cur = target;
  for (let i = 0; i < parts.length - 1; i++) {
    const p = parts[i];
    if (
      !Object.prototype.hasOwnProperty.call(cur, p) ||
      !cur[p] ||
      typeof cur[p] !== 'object'
    ) {
      cur[p] = {};
    }
    cur = cur[p] as Record<string, unknown>;
  }
  if (value === undefined) {
    delete cur[parts[parts.length - 1]];
    return;
  }
  cur[parts[parts.length - 1]] = value;
}

function applyStandalonePatch(req: PatchRequest): PatchOutcome {
  const next = JSON.parse(JSON.stringify(standalone.settings)) as Settings;
  const diffs = req.ops.map((op) => {
    const risk = classifyPath(op.path);
    setByPath(next as unknown as Record<string, unknown>, op.path, op.value);
    return { path: op.path, oldValue: undefined, newValue: op.value, risk };
  });
  const check = validateSettingsClient(next);
  if (!check.valid) {
    throw new Error(check.errors.join('; '));
  }
  const hasHighRisk = diffs.some((d) => d.risk === 'high');
  if (hasHighRisk) {
    if (req.approvalToken && standalone.pendingHITL.has(req.approvalToken)) {
      standalone.pendingHITL.delete(req.approvalToken);
    } else {
      const token = `hitl_${Math.random().toString(16).slice(2, 14)}`;
      const unifiedDiff = [
        '--- settings.json (current)',
        '+++ settings.json (proposed)',
        ...diffs.map(
          (d) => `@@ ${d.path} (${d.risk}) @@\n+ ${d.path}: ${JSON.stringify(d.newValue)}`,
        ),
      ].join('\n');
      const card: HITLApprovalCard = {
        token,
        expiresAt: new Date(Date.now() + 600_000).toISOString(),
        summary: `Approval required for ${diffs.filter((d) => d.risk === 'high').map((d) => d.path).join(', ')}`,
        diffs,
        unifiedDiff,
      };
      standalone.pendingHITL.set(token, { ops: req.ops, next });
      emitStandalone('settings:hitl_required', card);
      return { applied: false, settings: standalone.settings, diffs, hitlCard: card };
    }
  }
  if (req.previewOnly) {
    return { applied: false, settings: next, diffs };
  }
  standalone.undoStack.push(JSON.parse(JSON.stringify(standalone.settings)) as Settings);
  standalone.settings = next;
  emitStandalone('settings:updated', next);
  return { applied: true, settings: next, diffs };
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
        needsDataDirConfirm: needsConfirm,
        needsConfirm,
        recommendedDataDir: raw.recommendedDataDir || raw.dataDir,
      };
    }
    const loc = resolveEffectiveLocale(standalone.settings.ui.locale);
    const catalog = await ensureLocaleLoaded(loc);
    return {
      settings: JSON.parse(JSON.stringify(standalone.settings)) as Settings,
      effectiveLocale: loc,
      catalog,
      locales: [
        { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
        { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
      ],
      recentLogs: [...standalone.logs],
      themePresets: BUILTIN_PRESETS,
      homeDir: standalone.dataDirInfo.dataDir,
      dataDir: standalone.dataDirInfo.dataDir,
      cacheDir: standalone.dataDirInfo.cacheDir,
      dataDirMode: standalone.dataDirInfo.mode,
      needsDataDirConfirm: standalone.dataDirInfo.needsConfirm,
      needsConfirm: standalone.dataDirInfo.needsConfirm,
      recommendedDataDir: standalone.dataDirInfo.dataDir,
      legacyDir: standalone.dataDirInfo.legacyDir,
      legacyDetected: standalone.dataDirInfo.legacyDetected,
    };
  },

  async toggleThemeMode(): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('ShellService.ToggleThemeMode', {}, []);
    }
    const nextMode = standalone.settings.appearance.mode === 'dark' ? 'light' : 'dark';
    const nextTheme = nextMode === 'dark' ? 'obsidian-charcoal-v2' : 'routehelm-daylight';
    const ops: PatchRequest['ops'] = [
      { path: 'appearance.mode', value: nextMode },
      { path: 'appearance.theme', value: nextTheme },
    ];
    const curOverrides = standalone.settings.appearance.overrides;
    if (
      curOverrides?.['--rh-primary'] === '#0f766e' &&
      (curOverrides['--rh-brand-text'] === '#0f766e' || curOverrides['--rh-brand-text'] === '#2dd4bf')
    ) {
      ops.push({
        path: 'appearance.overrides',
        value: {
          ...curOverrides,
          '--rh-brand-text': nextMode === 'dark' ? '#2dd4bf' : '#0f766e',
          '--rh-primary-soft':
            nextMode === 'dark' ? 'rgba(20, 184, 166, 0.14)' : 'rgba(15, 118, 110, 0.10)',
          '--rh-primary-border':
            nextMode === 'dark' ? 'rgba(45, 212, 191, 0.30)' : 'rgba(15, 118, 110, 0.28)',
        },
      });
    }
    return applyStandalonePatch({
      caller: 'user',
      ops,
    }).settings;
  },

  async setRailExpanded(expanded: boolean): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('ShellService.SetRailExpanded', { expanded }, [expanded]);
    }
    return applyStandalonePatch({
      caller: 'user',
      ops: [{ path: 'ui.railExpanded', value: expanded }],
    }).settings;
  },

  async searchCommandPalette(query: string): Promise<PaletteItem[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<PaletteItem[] | null>('ShellService.SearchCommandPalette', { query }, [
          query,
        ])) ?? []
      );
    }
    const isZh = resolveEffectiveLocale(standalone.settings.ui.locale).toLowerCase().startsWith('zh');
    const baseItems: PaletteItem[] = isZh
      ? [
          { id: 'nav-hosts', group: 'navigation', title: '主机管理工作台', subtitle: '切换至主机列表、SSH 终端与 SFTP 文件区', action: 'route:hosts' },
          { id: 'nav-agent', group: 'navigation', title: 'AI 运维台', subtitle: '全屏对话运维、凭据自动加密封存与标准化上线执行', action: 'route:agent' },
          { id: 'act-add-host', group: 'action', title: '添加主机', subtitle: '打开表单手动添加或连接新主机', action: 'action:add-host' },
          { id: 'nav-workflows', group: 'navigation', title: '自动化流程', subtitle: '打开内置标准化运行手册与步骤编排执行', action: 'route:workflows' },
          { id: 'nav-subscriptions', group: 'navigation', title: '节点与订阅', subtitle: '管理代理节点池、外部订阅源、分级分流规则与静态发布交付', action: 'route:subscriptions' },
          { id: 'act-workflow-generate', group: 'workflow', title: 'AI 生成流程草案', subtitle: '打开 AI 助手并注入流程编排上下文', action: 'workflow:generate' },
          { id: 'nav-settings-appearance', group: 'settings', title: '设置：外观与主题', subtitle: '预设主题、界面密度、圆角与对比度检查', action: 'settings:appearance' },
          { id: 'nav-settings-agent', group: 'settings', title: '设置：模型与 AI 助手', subtitle: '模型服务商、AI 权限开关与模型路由', action: 'settings:agent' },
          { id: 'nav-settings-vault', group: 'settings', title: '设置：凭据保险箱', subtitle: '管理本地加密保存的凭据与句柄', action: 'settings:vault' },
          { id: 'nav-settings-probe-hub', group: 'settings', title: '设置：探针中枢', subtitle: '配置 Cloudflare Worker / 公网主机双模探针与实时遥测接收', action: 'settings:probeHub' },
          { id: 'nav-settings-general', group: 'settings', title: '设置：通用与语言', subtitle: '界面语言、AI 回复语言与更新策略', action: 'settings:general' },
          { id: 'act-theme-toggle', group: 'action', title: '切换浅色 / 暗色主题', subtitle: '在航舵晨光与黑曜炭影主题之间切换', action: 'action:toggle-theme' },
          { id: 'act-locale-en-us', group: 'settings', title: '切换界面语言：English (en-US)', subtitle: '将界面语言切换为 English (en-US)', action: 'locale:set:en-US' },
          { id: 'act-locale-zh-cn', group: 'settings', title: '切换界面语言：简体中文 (zh-CN)', subtitle: '将界面语言切换为 简体中文 (zh-CN)', action: 'locale:set:zh-CN' },
          { id: 'act-check-updates', group: 'action', title: '检查软件更新', subtitle: '按当前通道与代理/镜像源检查最新签名发布清单', action: 'action:check-updates' },
          { id: 'act-agent-drawer', group: 'action', title: '切换 AI 助手面板', subtitle: '展开或收起右侧 AI 助手侧边面板', action: 'action:toggle-agent', shortcut: 'Ctrl+J' },
          { id: 'act-log-toggle', group: 'action', title: '切换全局实时日志条', subtitle: '展开或收起底部实时日志流', action: 'action:toggle-logs' },
        ]
      : [
          { id: 'nav-hosts', group: 'navigation', title: 'Hosts Workbench', subtitle: 'Switch to hosts list, SSH terminal & SFTP workspace', action: 'route:hosts' },
          { id: 'nav-agent', group: 'navigation', title: 'AI Ops', subtitle: 'Full-stage conversational ops, sealed credentials & runbook execution', action: 'route:agent' },
          { id: 'act-add-host', group: 'action', title: 'Add Host', subtitle: 'Open form to add and connect a new host', action: 'action:add-host' },
          { id: 'nav-workflows', group: 'navigation', title: 'Flow Runbooks', subtitle: 'Open built-in runbook templates and step-by-step execution', action: 'route:workflows' },
          { id: 'nav-subscriptions', group: 'navigation', title: 'Nodes & Subscriptions', subtitle: 'Manage proxy node pool, external sources, tiered routing & static publishing', action: 'route:subscriptions' },
          { id: 'act-workflow-generate', group: 'workflow', title: 'Generate Workflow with AI', subtitle: 'Open AI Assistant with workflow authoring context', action: 'workflow:generate' },
          { id: 'nav-settings-appearance', group: 'settings', title: 'Settings: Appearance & Theme', subtitle: 'Presets, density, radius & contrast check', action: 'settings:appearance' },
          { id: 'nav-settings-agent', group: 'settings', title: 'Settings: Models & AI', subtitle: 'Providers, AI capabilities & model routing', action: 'settings:agent' },
          { id: 'nav-settings-vault', group: 'settings', title: 'Settings: Credential Vault', subtitle: 'Manage locally encrypted credentials', action: 'settings:vault' },
          { id: 'nav-settings-probe-hub', group: 'settings', title: 'Settings: Probe Hub', subtitle: 'Configure Cloudflare Worker / host fallback probe hub and live telemetry', action: 'settings:probeHub' },
          { id: 'nav-settings-general', group: 'settings', title: 'Settings: General & Language', subtitle: 'Interface language, AI reply language & updates', action: 'settings:general' },
          { id: 'act-theme-toggle', group: 'action', title: 'Toggle Light / Dark Theme', subtitle: 'Switch between RouteHelm Daylight and Obsidian Charcoal', action: 'action:toggle-theme' },
          { id: 'act-locale-en-us', group: 'settings', title: 'Switch UI Language: English (en-US)', subtitle: 'Set interface language to English (en-US)', action: 'locale:set:en-US' },
          { id: 'act-locale-zh-cn', group: 'settings', title: 'Switch UI Language: Simplified Chinese (zh-CN)', subtitle: 'Set interface language to Simplified Chinese (zh-CN)', action: 'locale:set:zh-CN' },
          { id: 'act-check-updates', group: 'action', title: 'Check for Updates', subtitle: 'Fetch signed release manifest using current channel and proxy', action: 'action:check-updates' },
          { id: 'act-agent-drawer', group: 'action', title: 'Toggle AI Assistant', subtitle: 'Open or close right AI Assistant drawer', action: 'action:toggle-agent', shortcut: 'Ctrl+J' },
          { id: 'act-log-toggle', group: 'action', title: 'Toggle Global Live Log Bar', subtitle: 'Expand or collapse bottom log stream', action: 'action:toggle-logs' },
        ];
    const rt = await loadStandaloneRuntime();
    const standaloneFlows = rt.standaloneFlowListFlows();
    const standaloneTemplates = rt.standaloneFlowListTemplates();
    const items: PaletteItem[] = [
      ...baseItems,
      ...standaloneTemplates.map((tpl) => ({
        id: `tpl-${tpl.id}`,
        group: 'workflow',
        title: tpl.name,
        subtitle: tpl.description,
        action: `flow:template:${tpl.id}`,
      })),
      ...standaloneFlows.map((fl) => ({
        id: `fl-${fl.slug}`,
        group: 'workflow',
        title: fl.name,
        subtitle: fl.description || fl.slug,
        action: `flow:open:${fl.slug}`,
      })),
      ...standalone.hosts.flatMap((h) => {
        const target = formatHostPort(h.host, h.port);
        return [
          {
            id: `host-${h.id}-ssh`,
            group: 'host',
            title: isZh ? `${h.name} · SSH 终端` : `${h.name} · SSH Terminal`,
            subtitle: isZh ? `打开 ${target} 交互式终端` : `Open interactive SSH terminal on ${target}`,
            action: `host:${h.id}:ssh`,
          },
          {
            id: `host-${h.id}-overview`,
            group: 'host',
            title: isZh ? `${h.name} · 主机概览` : `${h.name} · Overview`,
            subtitle: isZh
              ? `查看系统与硬件信息及解锁检测 (${target})`
              : `Inspect system & hardware info and unlock status (${target})`,
            action: `host:${h.id}:overview`,
          },
          {
            id: `host-${h.id}-sftp`,
            group: 'host',
            title: isZh ? `${h.name} · SFTP 文件` : `${h.name} · SFTP Files`,
            subtitle: isZh ? `浏览 ${target} 远端文件` : `Browse remote files on ${target}`,
            action: `host:${h.id}:sftp`,
          },
        ];
      }),
    ];
    const q = query.trim().toLowerCase();
    if (!q) return items;
    const titleMatches: PaletteItem[] = [];
    const otherMatches: PaletteItem[] = [];
    for (const item of items) {
      if (item.title.toLowerCase().includes(q)) {
        titleMatches.push(item);
      } else if (`${item.subtitle} ${item.action}`.toLowerCase().includes(q)) {
        otherMatches.push(item);
      }
    }
    return [...titleMatches, ...otherMatches];
  },

  async canQuit(): Promise<QuitGuardStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<QuitGuardStatus>('ShellService.CanQuit', {}, []);
    }
    const sshSessions = standalone.sshSessions.size;
    const agentRuns = standalone.activeRuns.size;
    const pendingHitl =
      standalone.pendingHITL.size +
      Array.from(standalone.agentHitl.values()).filter((h) => h.status === 'pending').length;
    const updaterDownloading = standalone.updaterStatus.state === 'downloading';
    const totalBlocking = sshSessions + agentRuns + pendingHitl + (updaterDownloading ? 1 : 0);
    const reasons: string[] = [];
    if (sshSessions > 0) reasons.push(`${sshSessions} active SSH PTY session(s)`);
    if (agentRuns > 0) reasons.push(`${agentRuns} active Agent run(s)`);
    if (pendingHitl > 0) reasons.push(`${pendingHitl} pending approval(s)`);
    if (updaterDownloading) reasons.push('1 active update download in progress');
    return {
      allowed: totalBlocking === 0,
      reasons,
      counts: {
        sshSessions,
        sftpTransfers: 0,
        workflowRuns: 0,
        agentRuns,
        pendingHitl,
        updaterDownloading,
        totalBlocking,
      },
    };
  },

  async requestQuit(): Promise<QuitGuardStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<QuitGuardStatus>('ShellService.RequestQuit', {}, []);
    }
    const st = await ShellApi.canQuit();
    if (!st.allowed) {
      emitStandalone('shell:quit_blocked', st);
    }
    return st;
  },

  async minimizeToTray(): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('ShellService.MinimizeToTray', {}, []);
      return;
    }
    emitStandalone('shell:minimized_to_tray', { ok: true });
  },
};

export const SettingsApi = {
  async get(): Promise<Settings> {
    const out =
      detectRuntimeMode() !== 'standalone'
        ? await callBackend<Settings>('SettingsService.GetSettings', {}, [])
        : (JSON.parse(JSON.stringify(standalone.settings)) as Settings);
    persistLocaleHint(out?.ui?.locale);
    await ensureLocaleLoaded(out?.ui?.locale);
    return out;
  },

  async patch(req: PatchRequest): Promise<PatchOutcome> {
    const out =
      detectRuntimeMode() !== 'standalone'
        ? await callBackend<PatchOutcome>('SettingsService.Patch', req, [req])
        : applyStandalonePatch(req);
    if (!req.previewOnly && out?.applied !== false) {
      persistLocaleHint(out?.settings?.ui?.locale);
    }
    await ensureLocaleLoaded(out?.settings?.ui?.locale);
    return out;
  },

  async saveRawJson(raw: string, caller: 'user' | 'agent' = 'user', approvalToken = ''): Promise<PatchOutcome> {
    if (detectRuntimeMode() !== 'standalone') {
      const out = await callBackend<PatchOutcome>(
        'SettingsService.SaveRawJSON',
        { raw, caller, approvalToken },
        [raw, caller, approvalToken],
      );
      if (out?.applied) persistLocaleHint(out?.settings?.ui?.locale);
      await ensureLocaleLoaded(out?.settings?.ui?.locale);
      return out;
    }
    const parsed = JSON.parse(raw) as unknown;
    const check = validateSettingsClient(parsed);
    if (!check.valid || !check.settings) {
      throw new Error(check.errors.join('; '));
    }
    const { ops } = diffSettings(standalone.settings, check.settings);
    if (ops.length === 0) {
      await ensureLocaleLoaded(standalone.settings.ui.locale);
      return { applied: false, settings: standalone.settings, diffs: [] };
    }
    const out = applyStandalonePatch({ caller, ops, approvalToken });
    if (out?.applied) persistLocaleHint(out?.settings?.ui?.locale);
    await ensureLocaleLoaded(out?.settings?.ui?.locale);
    return out;
  },

  async approvePatch(token: string): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      const next = await callBackend<Settings>('SettingsService.ApprovePatch', { token }, [token]);
      persistLocaleHint(next?.ui?.locale);
      await ensureLocaleLoaded(next?.ui?.locale);
      return next;
    }
    const pend = standalone.pendingHITL.get(token);
    if (!pend) throw new Error('Invalid or expired HITL approval token');
    standalone.pendingHITL.delete(token);
    const next = applyOpsToSettings(standalone.settings, pend.ops);
    const check = validateSettingsClient(next);
    if (!check.valid || !check.settings) {
      throw new Error(check.errors.join('; '));
    }
    standalone.undoStack.push(JSON.parse(JSON.stringify(standalone.settings)) as Settings);
    standalone.settings = check.settings;
    persistLocaleHint(check.settings.ui.locale);
    await ensureLocaleLoaded(check.settings.ui.locale);
    emitStandalone('settings:updated', check.settings);
    return check.settings;
  },

  async rejectPatch(token: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SettingsService.RejectPatch', { token }, [token]);
      return;
    }
    standalone.pendingHITL.delete(token);
  },

  async undoLast(): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      const prev = await callBackend<Settings>('SettingsService.UndoLast', {}, []);
      persistLocaleHint(prev?.ui?.locale);
      await ensureLocaleLoaded(prev?.ui?.locale);
      return prev;
    }
    const prev = standalone.undoStack.pop();
    if (!prev) throw new Error('Nothing to undo');
    standalone.settings = prev;
    persistLocaleHint(prev.ui.locale);
    await ensureLocaleLoaded(prev.ui.locale);
    emitStandalone('settings:updated', prev);
    return prev;
  },

  async getThemePresets(): Promise<ThemePreset[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<ThemePreset[] | null>('SettingsService.GetThemePresets', {}, [])) ?? [];
    }
    return BUILTIN_PRESETS;
  },

  async exportThemeSlice(): Promise<ThemeSlice> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ThemeSlice>('SettingsService.ExportThemeSlice', {}, []);
    }
    return sanitizeThemeSlice(standalone.settings);
  },

  async importThemeSlice(rawJson: string): Promise<ThemeImportResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ThemeImportResult>(
        'SettingsService.ImportThemeSlice',
        { rawJson },
        [rawJson],
      );
    }
    const res = adaptLegacyTheme(rawJson);
    applyStandalonePatch({
      caller: 'user',
      ops: [
        { path: 'appearance', value: res.slice.appearance },
        { path: 'terminal.palette', value: res.slice.terminalPalette },
      ],
    });
    return res;
  },

  async auditThemeWcag(tokens?: Record<string, string>): Promise<WCAGReport> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<WCAGReport>(
        'SettingsService.AuditThemeWCAG',
        { tokens: tokens ?? {} },
        [tokens ?? {}],
      );
    }
    return auditThemeWcag(standalone.settings.appearance);
  },

  async getDataDirInfo(): Promise<DataDirInfoDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<DataDirInfoDTO>('SettingsService.GetDataDirInfo', {}, []);
    }
    return { ...standalone.dataDirInfo };
  },

  async confirmDataDir(targetDir: string): Promise<DataDirInfoDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<DataDirInfoDTO>(
        'SettingsService.ConfirmDataDir',
        { targetDir },
        [targetDir],
      );
    }
    const clean = targetDir.trim() || standalone.dataDirInfo.dataDir;
    standalone.dataDirInfo = {
      ...standalone.dataDirInfo,
      dataDir: clean,
      flowsDir: `${clean}/flows`,
      skillsDir: `${clean}/skills`,
      workspaceBinDir: `${clean}/workspace/bin`,
      workspaceRunsDir: `${clean}/workspace/runs`,
      needsConfirm: false,
    };
    return { ...standalone.dataDirInfo };
  },

  async migrateDataDir(targetDir: string): Promise<MigrateDataDirResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<MigrateDataDirResult>(
        'SettingsService.MigrateDataDir',
        { targetDir },
        [targetDir],
      );
    }
    const sourceDir = standalone.dataDirInfo.dataDir;
    const clean = targetDir.trim() || sourceDir;
    standalone.dataDirInfo = {
      ...standalone.dataDirInfo,
      dataDir: clean,
      flowsDir: `${clean}/flows`,
      skillsDir: `${clean}/skills`,
      workspaceBinDir: `${clean}/workspace/bin`,
      workspaceRunsDir: `${clean}/workspace/runs`,
      needsConfirm: false,
    };
    return {
      sourceDir,
      targetDir: clean,
      bootstrapPath: standalone.dataDirInfo.bootstrapPath || '~/AppData/Roaming/RouteHelm/bootstrap.json',
      filesCopied: 8,
      bytesCopied: 65536,
      restartNeeded: true,
    };
  },

  async importLegacyDataDir(legacyDir = ''): Promise<LegacyImportReport> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<LegacyImportReport>(
        'SettingsService.ImportLegacyDataDir',
        { legacyDir },
        [legacyDir],
      );
      return {
        ...raw,
        warnings: Array.isArray(raw.warnings) ? raw.warnings : [],
      };
    }
    standalone.dataDirInfo = { ...standalone.dataDirInfo, legacyDetected: false };
    return {
      hostsImported: 0,
      credentialsImported: 0,
      credentialsLocked: 0,
      sanitizedHints: 0,
      warnings: [],
    };
  },

  async openDataDir(): Promise<string> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('SettingsService.OpenDataDir', {}, []);
    }
    return standalone.dataDirInfo.dataDir;
  },

  async getManagedSingBoxStatus(): Promise<ManagedSingBoxInfo> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ManagedSingBoxInfo>('SettingsService.GetManagedSingBoxStatus', {}, []);
    }
    const st = await standaloneProxyApi.getStatus();
    standalone.singBoxInfo = {
      ...standalone.singBoxInfo,
      installed: st.kernelInstalled,
      source: st.kernelSource || 'missing',
      version: st.kernelVersion || '',
      path: st.kernelPath || '',
      expectedPath: st.kernelPath || standalone.singBoxInfo.expectedPath,
    };
    return { ...standalone.singBoxInfo };
  },

  async downloadManagedSingBox(version = ''): Promise<ManagedSingBoxInfo> {
    const st = await ProxyApi.downloadKernel({ version });
    const info: ManagedSingBoxInfo = {
      installed: st.kernelInstalled,
      path: st.kernelPath,
      expectedPath: st.kernelPath || standalone.singBoxInfo.expectedPath,
      source: st.kernelSource || 'managed',
      version: st.kernelVersion || version.trim(),
    };
    if (detectRuntimeMode() === 'standalone') {
      standalone.singBoxInfo = { ...info };
    }
    return info;
  },

  async getSetupInboxStatus(): Promise<SetupInboxStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<SetupInboxStatus>(
        'SettingsService.GetSetupInboxStatus',
        {},
        [],
      );
      return normalizeSetupInboxStatus(raw);
    }
    return buildStandaloneSetupInbox();
  },

  async refreshConnectorHealth(force = true): Promise<SetupInboxStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<SetupInboxStatus>(
        'SettingsService.RefreshConnectorHealth',
        { force },
        [force],
      );
      return normalizeSetupInboxStatus(raw);
    }
    const now = new Date().toISOString();
    for (const [id, ov] of standalone.setupConnectorOverrides.entries()) {
      if (ov.status === 'ready' || ov.status === 'partial') {
        standalone.setupConnectorOverrides.set(id, { ...ov, lastVerifiedAt: now });
      }
    }
    const inbox = buildStandaloneSetupInbox();
    emitStandalone('setup:updated', inbox);
    return inbox;
  },

  async verifyAndSaveConnectorKey(
    input: VerifyConnectorKeyInput,
  ): Promise<VerifyConnectorKeyResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<VerifyConnectorKeyResult>(
        'SettingsService.VerifyAndSaveConnectorKey',
        input,
        [input],
      );
      return normalizeVerifyConnectorKeyResult(raw);
    }

    const id = (input.id || '').trim().toLowerCase();
    let cleaned = (input.secret || '').replace(/[\r\n]+/g, '').trim();
    let strippedPrefix = false;
    if (/^(bearer|token)\s+/i.test(cleaned)) {
      cleaned = cleaned.replace(/^(bearer|token)\s+/i, '').trim();
      strippedPrefix = true;
    }

    // E1: Local format check (zero network calls)
    const fmtErr = validateStandaloneConnectorSecretFormat(id, cleaned);
    if (fmtErr) {
      return {
        ok: false,
        outcome: 'format_error',
        message: fmtErr.zh,
        messageEn: fmtErr.en,
        strippedPrefix,
        connectorId: id,
      };
    }

    const existing = standalone.setupConnectorOverrides.get(id);
    // E6: Unchanged dedup + read-only health recheck
    if (existing && existing.status === 'ready' && existing.keyFingerprint === cleaned) {
      const now = new Date().toISOString();
      standalone.setupConnectorOverrides.set(id, { ...existing, lastVerifiedAt: now });
      const inbox = buildStandaloneSetupInbox();
      return {
        ok: true,
        outcome: 'unchanged',
        message: '与当前正在使用的密钥一致，已跳过重复写盘并完成只读健康复检。',
        messageEn: 'Matches current active key. Skipped duplicate write and passed read-only health recheck.',
        strippedPrefix,
        connectorId: id,
        accountLabel: existing.accountLabel,
        keyVersion: existing.keyVersion,
        inbox,
      };
    }

    // E4: Direct network timeout -> offer retry via local proxy
    if (cleaned.includes('timeout') && !input.useLocalProxy) {
      const proxySt = await standaloneProxyApi.getStatus();
      const listen = proxySt.mixedListen || `127.0.0.1:${proxySt.mixedPort || 7897}`;
      return {
        ok: false,
        outcome: 'network_timeout',
        message: '直连目标 API 超时（并非密钥错误），原配置保持不变。',
        messageEn: 'Direct connection timed out (not a bad key). Existing configuration preserved.',
        strippedPrefix,
        connectorId: id,
        canRetryViaLocalProxy: Boolean(proxySt.running),
        localProxyListen: listen,
      };
    }

    // E2: Auth failure (HTTP 401/403) -> preserve old Vault key untouched
    if (cleaned.includes('invalid') || cleaned.includes('401')) {
      return {
        ok: false,
        outcome: 'auth_failed',
        message: '服务端返回 HTTP 401 鉴权失败，原有有效密钥已完好保留。',
        messageEn: 'Server rejected the key (HTTP 401). Previous valid key was preserved untouched.',
        strippedPrefix,
        connectorId: id,
        keyVersion: existing?.keyVersion ?? 0,
      };
    }

    // E3: Cloudflare partial scopes check
    if (id === 'cloudflare' && cleaned.includes('partial') && !input.acceptPartialScopes) {
      return {
        ok: false,
        outcome: 'partial_scopes',
        message: 'Cloudflare Token 有效，但缺少 Workers/D1 权限。可先按域名权限保存或补全后重试。',
        messageEn: 'Cloudflare Token is valid, but missing Workers/D1 scopes. Save partial scopes or add permissions.',
        strippedPrefix,
        connectorId: id,
        accountLabel: 'ops@example-ops.com',
        scopeChecks: [
          {
            scope: 'tokens:verify',
            label: '/user/tokens/verify',
            ok: true,
            required: true,
            detail: '令牌有效未过期',
            detailEn: 'Token active and valid',
          },
          {
            scope: 'zone:dns',
            label: 'Zone / DNS',
            ok: true,
            required: false,
            detail: '已授权域名解析管理',
            detailEn: 'Authorized for DNS zone management',
          },
          {
            scope: 'account:workers',
            label: 'Account / Workers & D1',
            ok: false,
            required: false,
            detail: '未授权（暂无法一键部署 Workers 探针面板）',
            detailEn: 'Missing (cannot deploy Workers Probe Panel yet)',
          },
        ],
      };
    }

    // E5: Cross-account conflict detection during rotation
    const newAcct = cleaned.includes('other_acct')
      ? id === 'cloudflare'
        ? 'work@other-domain.net'
        : id === 'webshare'
          ? 'team_b@webshare'
          : 'alt_account@narwhal'
      : existing?.accountLabel ||
        (id === 'cloudflare'
          ? 'ops@example-ops.com'
          : id === 'webshare'
            ? 'demo@webshare'
            : 'user_demo@narwhal');

    if (
      existing &&
      existing.accountLabel &&
      existing.accountLabel !== newAcct &&
      !input.confirmAccountSwitch &&
      !input.saveAsNew
    ) {
      return {
        ok: false,
        outcome: 'account_conflict',
        message: `检测到跨账号变更（${existing.accountLabel} -> ${newAcct}），请确认覆盖或另存为独立连接器。`,
        messageEn: `Account mismatch detected (${existing.accountLabel} -> ${newAcct}). Confirm overwrite or save as independent connector.`,
        strippedPrefix,
        connectorId: id,
        prevAccountLabel: existing.accountLabel,
        accountLabel: newAcct,
      };
    }

    const now = new Date().toISOString();
    if (input.saveAsNew) {
      const bp = STANDALONE_BUILTIN_CONNECTORS.find((b) => b.id === id);
      let suffix = 2;
      while (standalone.setupExtraConnectors.some((e) => e.id === `${id}-${suffix}`)) {
        suffix += 1;
      }
      const newId = `${id}-${suffix}`;
      standalone.setupExtraConnectors.push({
        id: newId,
        kind: 'connector',
        builtin: false,
        name: `${bp?.name || id} #${suffix}`,
        category: bp?.category,
        baseUrl: bp?.baseUrl || '',
        status: 'ready',
        accountLabel: newAcct,
        scopes: bp?.id === 'cloudflare' ? ['zone:dns', 'account:workers'] : ['api:read'],
        missingScopes: [],
        lastVerifiedAt: now,
        keyVersion: 1,
        desc: bp?.desc || '',
        descEn: bp?.descEn || '',
        quickActions: bp?.quickActions || [],
      });
      const inbox = buildStandaloneSetupInbox();
      emitStandalone('setup:updated', inbox);
      const summary = `已保留原账号，并将新账号独立封存为 ${newId}。`;
      const summaryEn = `Original account preserved. Saved new account as independent connector ${newId}.`;
      recordStandaloneSetupAudit(
        input.sessionId,
        id,
        'completed',
        'saved_as_new',
        summary,
        summaryEn,
        inbox,
      );
      return {
        ok: true,
        outcome: 'saved_as_new',
        message: summary,
        messageEn: summaryEn,
        strippedPrefix,
        connectorId: newId,
        accountLabel: newAcct,
        keyVersion: 1,
        inbox,
      };
    }

    const isPartial = id === 'cloudflare' && cleaned.includes('partial');
    const nextVersion = (existing?.keyVersion ?? 0) + 1;
    standalone.setupConnectorOverrides.set(id, {
      status: isPartial ? 'partial' : 'ready',
      accountLabel: newAcct,
      keyFingerprint: cleaned,
      keyVersion: nextVersion,
      scopes: isPartial
        ? ['tokens:verify', 'zone:dns']
        : id === 'cloudflare'
          ? ['tokens:verify', 'zone:dns', 'account:workers']
          : id === 'webshare'
            ? ['proxy:list', 'proxy:config']
            : ['vps:list', 'nat:ports', 'billing:read'],
      missingScopes: isPartial ? ['account:workers'] : [],
      lastVerifiedAt: now,
    });
    const inbox = buildStandaloneSetupInbox();
    emitStandalone('setup:updated', inbox);
    const savedMsg = isPartial
      ? '已按现有域名权限原子保存至凭据保险箱，稍后可随时补全 Workers 权限。'
      : '只读验通成功，密钥已原子写入凭据保险箱。';
    const savedMsgEn = isPartial
      ? 'Saved with current DNS scopes to Vault. You can add Workers scopes anytime.'
      : 'Verified via read-only check and saved atomically to Vault.';
    recordStandaloneSetupAudit(
      input.sessionId,
      id,
      'completed',
      isPartial ? 'saved_partial' : 'saved',
      savedMsg,
      savedMsgEn,
      inbox,
    );
    return {
      ok: true,
      outcome: isPartial ? 'saved_partial' : 'saved',
      message: savedMsg,
      messageEn: savedMsgEn,
      strippedPrefix,
      connectorId: id,
      accountLabel: newAcct,
      keyVersion: nextVersion,
      inbox,
    };
  },

  async clearConnectorKey(id: string, sessionId = ''): Promise<SetupInboxStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      const cleanSid = (sessionId || '').trim();
      const raw = await callBackend<SetupInboxStatus>(
        'SettingsService.ClearConnectorKey',
        cleanSid ? { id, sessionId: cleanSid } : { id },
        [id, cleanSid],
      );
      return normalizeSetupInboxStatus(raw);
    }
    const cleanId = (id || '').trim().toLowerCase();
    if (STANDALONE_BUILTIN_CONNECTORS.some((b) => b.id === cleanId)) {
      standalone.setupConnectorOverrides.set(cleanId, {
        status: 'unconfigured',
        accountLabel: '',
        keyFingerprint: '',
        keyVersion: 0,
        scopes: [],
        missingScopes: [],
      });
    } else {
      standalone.setupExtraConnectors = standalone.setupExtraConnectors.filter((e) => e.id !== cleanId);
    }
    const inbox = buildStandaloneSetupInbox();
    emitStandalone('setup:updated', inbox);
    if (sessionId && sessionId.trim()) {
      recordStandaloneSetupAudit(
        sessionId,
        cleanId,
        'cleared',
        'cleared',
        `已清除 ${cleanId} 的本地密钥，原有主机与生效代理不受影响。`,
        `Cleared local key for ${cleanId}. Existing hosts and active proxy are unaffected.`,
        inbox,
      );
    }
    return inbox;
  },
};

export interface UpsertConnectorInput {
  id?: string;
  name: string;
  baseUrl: string;
  allowedHosts: string[];
  authType?: string;
  authDescription?: string;
  defaultHeaders?: Record<string, string>;
  secretMode?: 'keep' | 'new' | 'existing' | 'none';
  secret?: string;
  secretRef?: string;
  secretPaths?: string[];
  docUrl?: string;
  playbookSkill?: string;
  endpoints?: ConnectorEndpoint[] | null;
  enabled: boolean;
  notes?: string;
}

export const ConnectorsApi = {
  async list(): Promise<ConnectorConfig[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<ConnectorConfig[] | null>('SettingsService.ListConnectors', {}, [])) ?? []
      );
    }
    return JSON.parse(JSON.stringify(standalone.settings.connectors ?? [])) as ConnectorConfig[];
  },

  async upsert(input: UpsertConnectorInput): Promise<ConnectorConfig> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ConnectorConfig>('SettingsService.UpsertConnector', input, [input]);
    }
    const cleanName = input.name.trim();
    const cleanBaseUrl = input.baseUrl.trim();
    if (!cleanName) throw new Error('Connector name is required');
    if (!/^https?:\/\/.+/.test(cleanBaseUrl)) throw new Error('Connector baseUrl must be http:// or https://');
    const hosts = (input.allowedHosts ?? []).map((h) => h.trim().toLowerCase()).filter(Boolean);
    if (hosts.length === 0) throw new Error('At least one allowedHost is required');

    const list = standalone.settings.connectors ?? [];
    const slug =
      (input.id || cleanName)
        .toLowerCase()
        .replace(/[^a-z0-9-]+/g, '-')
        .replace(/^-|-$/g, '') || `conn-${Date.now().toString(36)}`;
    const existingIdx = list.findIndex((c) => c.id === slug);
    const existing = existingIdx >= 0 ? list[existingIdx] : null;

    let nextSecretRef = existing?.secretRef ?? '';
    let vaultMutated = false;
    if (input.secret && input.secret.trim()) {
      const keySuffix = /\bapi$/i.test(cleanName) ? 'Key' : 'API Key';
      const meta = await VaultApi.create({
        scope: 'connector',
        label: `${cleanName} ${keySuffix}`,
        kind: 'connector_secret',
        secret: input.secret.trim(),
      });
      nextSecretRef = meta.ref;
      vaultMutated = true;
    } else if (input.secretMode === 'existing' && input.secretRef?.trim()) {
      nextSecretRef = input.secretRef.trim();
    } else if (input.secretMode === 'none') {
      nextSecretRef = '';
    }

    const now = new Date().toISOString();
    const saved: ConnectorConfig = {
      id: slug,
      name: cleanName,
      baseUrl: cleanBaseUrl,
      allowedHosts: hosts,
      authType: input.authType || 'bearer',
      authDescription: input.authDescription?.trim() || undefined,
      defaultHeaders: input.defaultHeaders,
      secretRef: nextSecretRef || undefined,
      secretPaths: input.secretPaths?.length ? input.secretPaths : undefined,
      docUrl: input.docUrl !== undefined ? input.docUrl.trim() || undefined : existing?.docUrl,
      playbookSkill:
        input.playbookSkill !== undefined
          ? input.playbookSkill.trim() || undefined
          : existing?.playbookSkill,
      endpoints:
        input.endpoints !== undefined
          ? input.endpoints && input.endpoints.length > 0
            ? input.endpoints
            : undefined
          : existing?.endpoints,
      enabled: input.enabled,
      notes: input.notes?.trim() || undefined,
      createdAt: existing?.createdAt || now,
      updatedAt: now,
    };

    const nextList = [...list];
    if (existingIdx >= 0) nextList[existingIdx] = saved;
    else nextList.push(saved);
    standalone.settings = { ...standalone.settings, connectors: nextList };
    if (vaultMutated) {
      emitStandalone('vault:updated', { connectorId: saved.id, secretRef: saved.secretRef });
    }
    emitStandalone('settings:updated', JSON.parse(JSON.stringify(standalone.settings)));
    return JSON.parse(JSON.stringify(saved)) as ConnectorConfig;
  },

  async setEnabled(id: string, enabled: boolean): Promise<ConnectorConfig> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ConnectorConfig>(
        'SettingsService.SetConnectorEnabled',
        { id, enabled },
        [id, enabled],
      );
    }
    const list = standalone.settings.connectors ?? [];
    const idx = list.findIndex((c) => c.id === id);
    if (idx < 0) throw new Error(`Connector not found: ${id}`);
    const next: ConnectorConfig = {
      ...list[idx],
      enabled,
      updatedAt: new Date().toISOString(),
    };
    const nextList = [...list];
    nextList[idx] = next;
    standalone.settings = { ...standalone.settings, connectors: nextList };
    emitStandalone('settings:updated', JSON.parse(JSON.stringify(standalone.settings)));
    return JSON.parse(JSON.stringify(next)) as ConnectorConfig;
  },

  async delete(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('SettingsService.DeleteConnector', { id }, [id]);
      return;
    }
    const list = standalone.settings.connectors ?? [];
    const target = list.find((c) => c.id === id);
    standalone.settings = {
      ...standalone.settings,
      connectors: list.filter((c) => c.id !== id),
    };
    if (target?.secretRef) {
      standalone.credentials = standalone.credentials.filter((c) => c.ref !== target.secretRef);
      emitStandalone('vault:updated', { deletedConnector: id });
    }
    emitStandalone('settings:updated', JSON.parse(JSON.stringify(standalone.settings)));
  },
};

export const VaultApi = {
  async list(kindFilter = ''): Promise<CredentialMeta[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<CredentialMeta[] | null>(
          'VaultService.ListCredentials',
          { kindFilter },
          [kindFilter],
        )) ?? []
      );
    }
    return standalone.credentials
      .filter((c) => !kindFilter || c.kind === kindFilter)
      .map((c) => ({
        ref: c.ref,
        label: c.label,
        kind: c.kind,
        hint: c.hint,
        keyVersion: c.keyVersion,
        legacyRef: c.legacyRef,
        refCount: c.refCount,
        createdAt: c.createdAt,
        updatedAt: c.updatedAt,
      }));
  },

  async create(input: StoreCredentialInput): Promise<CredentialMeta> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<CredentialMeta>('VaultService.StoreCredential', input, [input]);
    }
    if (!input.secret.trim()) throw new Error('secret cannot be empty');
    const id = Math.random().toString(16).slice(2, 10);
    const scope = input.scope || 'generic';
    const ref = `vault://${scope}/${id}`;
    const runes = Array.from(input.secret.trim());
    const hint = runes.length <= 4 ? '****' : `****${runes.slice(-2).join('')}`;
    const now = new Date().toISOString();
    const item = {
      ref,
      label: input.label || input.kind,
      kind: input.kind || 'generic_secret',
      hint,
      keyVersion: 1,
      refCount: 0,
      createdAt: now,
      updatedAt: now,
      _secret: input.secret,
    };
    standalone.credentials.unshift(item);
    LogsApi.publishLocal('vault', 'info', 'vault.store', `Stored encrypted credential ${ref}`);
    return {
      ref: item.ref,
      label: item.label,
      kind: item.kind,
      hint: item.hint,
      keyVersion: item.keyVersion,
      refCount: item.refCount,
      createdAt: item.createdAt,
      updatedAt: item.updatedAt,
    };
  },

  async rotate(ref: string, input: StoreCredentialInput): Promise<CredentialMeta> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<CredentialMeta>(
        'VaultService.RotateCredential',
        { ref, input },
        [ref, input],
      );
    }
    const found = standalone.credentials.find((c) => c.ref === ref);
    if (!found) throw new Error('Credential not found');
    const runes = Array.from(input.secret.trim());
    found.hint = runes.length <= 4 ? '****' : `****${runes.slice(-2).join('')}`;
    found.updatedAt = new Date().toISOString();
    found._secret = input.secret;
    LogsApi.publishLocal('vault', 'info', 'vault.rotate', `Rotated credential ${ref}`);
    return { ...found };
  },

  async delete(ref: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('VaultService.DeleteCredential', { ref }, [ref]);
      return;
    }
    const idx = standalone.credentials.findIndex((c) => c.ref === ref);
    if (idx < 0) throw new Error('Credential not found');
    const usedInSettings = Object.values(standalone.settings.agent.providers).some(
      (p) => p.secretRef === ref,
    );
    if (standalone.credentials[idx].refCount > 0 || usedInSettings) {
      throw new Error('Cannot delete credential while active references exist');
    }
    standalone.credentials.splice(idx, 1);
    LogsApi.publishLocal('vault', 'info', 'vault.delete', `Deleted credential ${ref}`);
  },

  async refs(ref: string): Promise<CredentialRefUsage[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<CredentialRefUsage[] | null>(
          'VaultService.ListReferences',
          { ref },
          [ref],
        )) ?? []
      );
    }
    const out: CredentialRefUsage[] = [];
    const found = standalone.credentials.find((c) => c.ref === ref);
    if (found && found.refCount > 0) {
      out.push({
        credRef: ref,
        ownerType: 'host',
        ownerId: 'jp-tokyo-01',
        field: 'credRef',
        createdAt: found.createdAt,
      });
    }
    for (const [id, p] of Object.entries(standalone.settings.agent.providers)) {
      if (p.secretRef === ref) {
        out.push({
          credRef: ref,
          ownerType: 'settings.provider',
          ownerId: id,
          field: `agent.providers.${id}.secretRef`,
          createdAt: new Date().toISOString(),
        });
      }
    }
    return out;
  },

  async cleanupOrphans(): Promise<string[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<string[] | null>('VaultService.CleanupOrphans', {}, [])) ?? [];
    }
    const removed: string[] = [];
    standalone.credentials = standalone.credentials.filter((c) => {
      const used =
        c.refCount > 0 ||
        Object.values(standalone.settings.agent.providers).some((p) => p.secretRef === c.ref);
      if (!used) {
        removed.push(c.ref);
        return false;
      }
      return true;
    });
    return removed;
  },

  async importLegacy(dataDir = 'data'): Promise<LegacyImportReport> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<LegacyImportReport>(
        'VaultService.ImportLegacyFromDataDir',
        { dataDir },
        [dataDir],
      );
    }
    return {
      hostsImported: 2,
      credentialsImported: 0,
      credentialsLocked: 9,
      sanitizedHints: 1,
      warnings: [],
    };
  },

  async exportBackup(passphrase: string): Promise<string> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('VaultService.ExportEncryptedBackup', { passphrase }, [passphrase]);
    }
    return btoa(`RHK1-STANDALONE-BACKUP:${standalone.credentials.length}`);
  },
};

export const I18nApi = {
  async listLocales(): Promise<LocaleInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<LocaleInfo[] | null>('I18nService.ListLocales', {}, [])) ?? [];
    }
    return [
      { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
      { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
    ];
  },

  async getPack(locale: string): Promise<Record<string, string>> {
    if (detectRuntimeMode() !== 'standalone') {
      const pack =
        (await callBackend<Record<string, string> | null>('I18nService.GetCatalog', { locale }, [
          locale,
        ])) ?? {};
      registerExternalLocale(locale, pack);
      return pack;
    }
    return ensureLocaleLoaded(locale);
  },

  async reloadExternal(): Promise<LocaleInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<LocaleInfo[] | null>('I18nService.ReloadExternalLocales', {}, [])) ?? []
      );
    }
    return I18nApi.listLocales();
  },

  async setLocale(locale: string): Promise<Settings> {
    await ensureLocaleLoaded(locale);
    if (detectRuntimeMode() !== 'standalone') {
      const next = await callBackend<Settings>('I18nService.SetUILocale', { locale }, [locale]);
      persistLocaleHint(next?.ui?.locale || locale);
      await ensureLocaleLoaded(next?.ui?.locale);
      return next;
    }
    const next = applyStandalonePatch({
      caller: 'user',
      ops: [{ path: 'ui.locale', value: locale }],
    }).settings;
    persistLocaleHint(next?.ui?.locale || locale);
    return next;
  },
};

export const LogsApi = {
  async list(category = 'all', query = '', limit = 100): Promise<LogEntry[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<LogEntry[] | null>(
          'LogService.ListLogs',
          { category, query, limit },
          [category, query, limit],
        )) ?? []
      );
    }
    return standalone.logs.filter((entry) => {
      if (category && category !== 'all' && entry.category !== category) return false;
      if (query && !`${entry.source} ${entry.message}`.toLowerCase().includes(query.toLowerCase())) {
        return false;
      }
      return true;
    });
  },

  publishLocal(
    category: LogEntry['category'],
    level: LogEntry['level'],
    source: string,
    message: string,
  ): void {
    const entry: LogEntry = {
      id: `log-${Date.now()}-${Math.random().toString(16).slice(2, 6)}`,
      timestamp: new Date().toISOString(),
      category,
      level,
      source,
      message: scrubStandalone(message),
    };
    standalone.logs = [...standalone.logs.slice(-199), entry];
    emitStandalone('logs:entry', entry);
  },

  subscribe(
    handler: (event: string, data: unknown) => void,
    options?: LogSubscribeOptions,
  ): () => void {
    const mode = detectRuntimeMode();
    const allEvents = [
      'logs:entry',
      'settings:updated',
      'settings:preview',
      'settings:hitl_required',
      'setup:updated',
      'vault:updated',
      'i18n:updated',
      'shell:updated',
      'vps:updated',
      'ssh:data',
      'ssh:state',
      'sftp:progress',
      'probe:updated',
      'agent:stream',
      'agent:session',
      'agent:session_updated',
      'agent:hitl',
      'agent:secret_prompt',
      'agent:providers',
      'agent:ui_nav',
      'flow:updated',
      'flow:run',
      'flow:step',
      'flow:step_log',
      'flow:artifact',
      'subscription:updated',
      'subscription:published',
      'probe:telemetry',
      'updater:event',
      'shell:quit_blocked',
      'shell:minimized_to_tray',
      'proxy:status',
      'proxy:traffic',
      'proxy:memory',
      'proxy:log',
      'proxy:connections',
      'proxy:kernel_progress',
    ] as const;
    const requestedFilter =
      options?.events && options.events.length > 0
        ? new Set(options.events.map((e) => e.trim()).filter(Boolean))
        : null;
    const localeAwareHandler = (ev: string, data: unknown) => {
      if ((ev === 'settings:updated' || ev === 'settings:preview') && data && typeof data === 'object') {
        const uiLoc = (data as { ui?: { locale?: string } }).ui?.locale;
        if (ev === 'settings:updated' && uiLoc) {
          persistLocaleHint(uiLoc);
        }
        if (uiLoc && !isLocaleLoaded(uiLoc)) {
          void ensureLocaleLoaded(uiLoc)
            .catch(() => undefined)
            .finally(() => {
              handler(ev, data);
            });
          return;
        }
      }
      handler(ev, data);
    };
    const sub: FilteredSubscriber = { handler: localeAwareHandler, filter: requestedFilter };
    const topicsToBind: readonly string[] = requestedFilter
      ? Array.from(requestedFilter)
      : allEvents;

    if (mode === 'http') {
      const base = getHttpApiBase();
      const token = getHttpBridgeToken();
      if (activeHttpSse && (activeHttpSse.base !== base || activeHttpSse.token !== token)) {
        activeHttpSse.es.close();
        activeHttpSse = null;
      }
      if (!activeHttpSse) {
        const eventsUrl = token
          ? `${base}/api/events?token=${encodeURIComponent(token)}`
          : `${base}/api/events`;
        const hub: HttpSseHub = {
          base,
          token,
          es: new EventSource(eventsUrl),
          hasConnectedOnce: false,
          lastSseRev: 0,
          subscribers: new Set(),
        };
        hub.es.addEventListener('open', () => {
          if (!hub.hasConnectedOnce) {
            hub.hasConnectedOnce = true;
            return;
          }
          const payload = { reconnectedAt: Date.now() };
          for (const s of [...hub.subscribers]) {
            if (s.filter && !s.filter.has('sse:reconnected')) continue;
            try {
              s.handler('sse:reconnected', payload);
            } catch {
              // isolate subscriber errors so other listeners continue receiving events
            }
          }
        });
        for (const ev of allEvents) {
          hub.es.addEventListener(ev, (e) => {
            const msgEv = e as MessageEvent;
            if (ev === 'settings:updated') {
              const evRev = Number(msgEv.lastEventId || '0');
              const rpcRev = latestHttpRpcSettingsRevByBase.get(hub.base) ?? 0;
              if (Number.isFinite(evRev) && evRev > 0) {
                if (evRev <= Math.max(rpcRev, hub.lastSseRev)) {
                  return;
                }
                hub.lastSseRev = evRev;
              }
            }
            let parsed: unknown;
            try {
              parsed = JSON.parse(msgEv.data);
            } catch {
              parsed = msgEv.data;
            }
            for (const s of [...hub.subscribers]) {
              if (s.filter && !s.filter.has(ev)) continue;
              try {
                s.handler(ev, parsed);
              } catch {
                // isolate subscriber errors so other listeners continue receiving events
              }
            }
          });
        }
        activeHttpSse = hub;
      }
      const hub = activeHttpSse;
      hub.subscribers.add(sub);
      let closed = false;
      return () => {
        if (closed) return;
        closed = true;
        hub.subscribers.delete(sub);
        if (hub.subscribers.size === 0) {
          hub.es.close();
          if (activeHttpSse === hub) {
            activeHttpSse = null;
          }
        }
      };
    }
    if (mode === 'wails') {
      if (!activeWailsHub || activeWailsHub.disposed) {
        activeWailsHub = {
          subscribers: new Set(),
          boundTopics: new Map(),
          runtimePromise: null,
          runtime: null,
          disposed: false,
        };
      }
      const hub = activeWailsHub;
      hub.subscribers.add(sub);

      const bindTopics = (rt: typeof import('@wailsio/runtime')) => {
        if (hub.disposed) return;
        for (const ev of topicsToBind) {
          if (ev === 'sse:reconnected' || hub.boundTopics.has(ev)) continue;
          const u = rt.Events.On(ev, (eventObj: { data: unknown }) => {
            if (hub.disposed) return;
            const payload = eventObj?.data;
            for (const s of [...hub.subscribers]) {
              if (s.filter && !s.filter.has(ev)) continue;
              try {
                s.handler(ev, payload);
              } catch {
                // isolate subscriber errors so other listeners continue receiving events
              }
            }
          });
          if (typeof u === 'function') {
            hub.boundTopics.set(ev, u);
          }
        }
      };

      if (hub.runtime) {
        bindTopics(hub.runtime);
      } else {
        if (!hub.runtimePromise) {
          hub.runtimePromise = import('@wailsio/runtime');
        }
        void hub.runtimePromise
          .then((rt) => {
            hub.runtime = rt;
            bindTopics(rt);
          })
          .catch(() => {
            // ignore outside Wails runtime
          });
      }

      let closed = false;
      return () => {
        if (closed) return;
        closed = true;
        hub.subscribers.delete(sub);
        if (hub.subscribers.size === 0) {
          hub.disposed = true;
          for (const unsub of hub.boundTopics.values()) {
            try {
              unsub();
            } catch {
              // ignore cleanup errors
            }
          }
          hub.boundTopics.clear();
          if (activeWailsHub === hub) {
            activeWailsHub = null;
          }
        }
      };
    }
    const standaloneWrapper = requestedFilter
      ? (ev: string, data: unknown) => {
          if (requestedFilter.has(ev)) localeAwareHandler(ev, data);
        }
      : localeAwareHandler;
    standalone.listeners.add(standaloneWrapper);
    return () => {
      standalone.listeners.delete(standaloneWrapper);
    };
  },
};

export const HostsApi = {
  async list(): Promise<HostRecord[]> {
    const list =
      detectRuntimeMode() !== 'standalone'
        ? ((await callBackend<HostRecord[] | null>('HostService.ListHosts', {}, [])) ?? [])
        : standalone.hosts.map((h) => ({ ...h }));
    setHostsSnapshot(list);
    return list;
  },

  async get(id: string): Promise<HostRecord> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<HostRecord>('HostService.GetHost', { id }, [id]);
    }
    const found = standalone.hosts.find((h) => h.id === id);
    if (!found) throw new Error(`Host not found: ${id}`);
    return { ...found };
  },

  async create(input: AddHostInput): Promise<AddHostResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AddHostResult>('HostService.AddHost', input, [input]);
    }
    const hostAddr = formatHostAddress(input.host);
    if (!hostAddr || /[\s/\\@]/.test(hostAddr)) throw new Error('Invalid host address');
    if (input.port < 1 || input.port > 65535) throw new Error('Port out of range (1-65535)');
    const name = (input.name || hostAddr).trim();
    if (
      standalone.hosts.some(
        (h) =>
          h.name.toLowerCase() === name.toLowerCase() ||
          (formatHostAddress(h.host).toLowerCase() === hostAddr.toLowerCase() && h.port === input.port),
      )
    ) {
      throw new Error('Duplicate host alias or target');
    }
    let credRef = input.credRef ?? '';
    if (!credRef) {
      if (!input.secret?.trim()) throw new Error('Credential secret is required');
      const created = await VaultApi.create({
        scope: 'ssh',
        label: `${name} SSH`,
        kind: input.authKind || (input.secret.includes('-----BEGIN ') ? 'ssh_private_key' : 'ssh_password'),
        secret: input.secret,
        passphrase: input.passphrase,
        username: input.username,
      });
      credRef = created.ref;
    }
    const credItem = standalone.credentials.find((c) => c.ref === credRef);
    if (credItem) credItem.refCount += 1;

    const id = input.id || name.toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-|-$/g, '') || `host-${Date.now()}`;
    const now = new Date().toISOString();
    const rec: HostRecord = {
      id,
      name,
      host: hostAddr,
      port: input.port || 22,
      username: input.username || 'root',
      credRef,
      hostKeyFp: 'SHA256:StandaloneHostKey',
      tagsJson: JSON.stringify(input.tags ?? []),
      role: input.role || 'direct',
      provider: input.provider || '',
      region: input.region || '',
      expireDate: input.expireDate || '',
      monthlyBwGb: input.monthlyBwGb || 1000,
      usedBwGb: 0,
      status: input.port === 1 ? 'offline' : 'online',
      lastRttMs: input.port === 1 ? -1 : 35,
      factsJson: '{}',
      probeJson: makeSeededProbe(id, 'Debian GNU/Linux 12 (bookworm)', 'kvm', 'bbr + fq', 8, 256, 2048, input.port === 1 ? -1 : 35, 0, 14, 'low', [
        { service: 'ChatGPT', status: 'Unlocked', region: 'JP' },
        { service: 'Claude', status: 'Unlocked', region: 'JP' },
        { service: 'Gemini', status: 'Unlocked', region: 'JP' },
        { service: 'Netflix', status: 'Unlocked', region: 'Full' },
        { service: 'YouTube', status: 'Unlocked', region: 'JP' },
        { service: 'Disney+', status: 'Unlocked', region: 'CDN' },
      ]),
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      networkMode: input.networkMode || 'public_ip',
      portRange: input.portRange || '',
      internalIp: input.internalIp || '',
      notes: input.notes || '',
      sshRouteMode: input.sshRouteMode || 'system',
      sshProxyUrl: input.sshProxyUrl || '',
      sshJumpHostId: input.sshJumpHostId || '',
      sshBindNic: input.sshBindNic || '',
      consoleUrl: input.consoleUrl || '',
      consoleNote: input.consoleNote || '',
      createdAt: now,
      updatedAt: now,
    };
    standalone.hosts.push(rec);
    standalone.sftpFiles.set(id, defaultSftpFs());
    standalone.hostLogs.unshift({
      id: `hlog-${Date.now()}`,
      hostId: id,
      category: 'system',
      level: 'info',
      source: 'host.add',
      message: `Added host ${name} (${hostAddr}:${rec.port}) bound to ${credRef}`,
      metaJson: '{}',
      createdAt: now,
    });
    LogsApi.publishLocal('system', 'info', 'host.add', `Added host ${name} bound to ${credRef}`);
    emitStandalone('vps:updated', rec);
    emitStandalone('vault:updated', { hostId: id, credRef });
    return { host: { ...rec } };
  },

  async update(input: UpdateHostInput): Promise<HostRecord> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<HostRecord>('HostService.UpdateHost', input, [input]);
    }
    const idx = standalone.hosts.findIndex((h) => h.id === input.id);
    if (idx < 0) throw new Error(`Host not found: ${input.id}`);
    const cur = standalone.hosts[idx];
    const hostAddr = formatHostAddress(input.host);
    if (!hostAddr || /[\s/\\@]/.test(hostAddr)) throw new Error('Invalid host address');
    if (input.port < 1 || input.port > 65535) throw new Error('Port out of range (1-65535)');
    const name = (input.name || hostAddr).trim();
    if (
      standalone.hosts.some(
        (h) =>
          h.id !== input.id &&
          (h.name.toLowerCase() === name.toLowerCase() ||
            (formatHostAddress(h.host).toLowerCase() === hostAddr.toLowerCase() && h.port === input.port)),
      )
    ) {
      throw new Error('Duplicate host alias or target');
    }

    let nextCredRef = cur.credRef;
    let credChanged = false;
    const mode = input.credMode || 'keep';
    if (mode === 'ssh_password' || mode === 'ssh_private_key') {
      if (!input.secret?.trim()) throw new Error('Credential secret is required');
      const created = await VaultApi.create({
        scope: 'ssh',
        label: `${name} SSH`,
        kind: mode,
        secret: input.secret,
        passphrase: mode === 'ssh_private_key' ? input.passphrase : undefined,
        username: input.username || cur.username,
      });
      nextCredRef = created.ref;
      credChanged = true;
    } else if (mode === 'existing') {
      if (!input.credRef?.trim()) throw new Error('Existing Vault handle is required');
      nextCredRef = input.credRef.trim();
      credChanged = nextCredRef !== cur.credRef;
    }

    if (credChanged) {
      const oldCred = standalone.credentials.find((c) => c.ref === cur.credRef);
      if (oldCred && oldCred.refCount > 0) oldCred.refCount -= 1;
      const newCred = standalone.credentials.find((c) => c.ref === nextCredRef);
      if (newCred) newCred.refCount += 1;
    }

    const now = new Date().toISOString();
    const targetUsername = input.username.trim() || cur.username;
    const targetEndpointChanged =
      formatHostAddress(cur.host).toLowerCase() !== hostAddr.toLowerCase() || cur.port !== input.port;
    const authOrTargetChanged =
      targetEndpointChanged || cur.username !== targetUsername || credChanged;
    const replaceOpt = Boolean(input.replaceOptional);
    const updated: HostRecord = {
      ...cur,
      name,
      host: hostAddr,
      port: input.port,
      username: targetUsername,
      credRef: nextCredRef,
      hostKeyFp: targetEndpointChanged ? '' : cur.hostKeyFp,
      status: authOrTargetChanged ? 'unknown' : cur.status,
      lastRttMs: authOrTargetChanged ? -1 : cur.lastRttMs,
      factsJson: authOrTargetChanged ? '{}' : cur.factsJson,
      probeJson: authOrTargetChanged ? '{}' : cur.probeJson,
      usedBwGb: authOrTargetChanged ? 0 : cur.usedBwGb,
      role: input.role ?? cur.role,
      tagsJson:
        replaceOpt || input.tags !== undefined ? JSON.stringify(input.tags ?? []) : cur.tagsJson,
      provider: replaceOpt ? (input.provider ?? '') : (input.provider ?? cur.provider),
      region: replaceOpt ? (input.region ?? '') : (input.region ?? cur.region),
      expireDate: replaceOpt ? (input.expireDate ?? '') : (input.expireDate ?? cur.expireDate),
      monthlyBwGb:
        replaceOpt
          ? (input.monthlyBwGb ?? 0)
          : input.monthlyBwGb !== undefined
            ? input.monthlyBwGb
            : cur.monthlyBwGb,
      networkMode: input.networkMode ?? cur.networkMode,
      portRange: replaceOpt ? (input.portRange ?? '') : (input.portRange ?? cur.portRange),
      internalIp: replaceOpt ? (input.internalIp ?? '') : (input.internalIp ?? cur.internalIp),
      notes: replaceOpt ? (input.notes ?? '') : (input.notes ?? cur.notes),
      sshRouteMode: input.sshRouteMode ?? cur.sshRouteMode ?? 'system',
      sshProxyUrl: replaceOpt ? (input.sshProxyUrl ?? '') : (input.sshProxyUrl ?? cur.sshProxyUrl ?? ''),
      sshJumpHostId: replaceOpt
        ? (input.sshJumpHostId ?? '')
        : (input.sshJumpHostId ?? cur.sshJumpHostId ?? ''),
      sshBindNic: replaceOpt ? (input.sshBindNic ?? '') : (input.sshBindNic ?? cur.sshBindNic ?? ''),
      consoleUrl: replaceOpt ? (input.consoleUrl ?? '') : (input.consoleUrl ?? cur.consoleUrl ?? ''),
      consoleNote: replaceOpt
        ? (input.consoleNote ?? '')
        : (input.consoleNote ?? cur.consoleNote ?? ''),
      updatedAt: now,
    };
    standalone.hosts[idx] = updated;
    emitStandalone('vps:updated', updated);
    if (credChanged) {
      emitStandalone('vault:updated', { hostId: updated.id, credRef: nextCredRef });
    }
    return { ...updated };
  },

  async delete(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('HostService.DeleteHost', { id }, [id]);
      return;
    }
    const idx = standalone.hosts.findIndex((h) => h.id === id);
    if (idx >= 0) {
      const removed = standalone.hosts[idx];
      const cred = standalone.credentials.find((c) => c.ref === removed.credRef);
      if (cred && cred.refCount > 0) cred.refCount -= 1;
      standalone.hosts.splice(idx, 1);
      standalone.sshSessions.delete(id);
      emitStandalone('vps:updated', { deleted: id });
      emitStandalone('vault:updated', { unbound: id });
    }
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
    const idx = standalone.hosts.findIndex((h) => h.id === hostId);
    if (idx < 0) throw new Error(`Host not found: ${hostId}`);
    const cur = standalone.hosts[idx];
    const parsed = parseHostAutoTags(cur.autoTagsJson);
    const nextAutoTags = {
      dims: parsed.dims,
      muted: cleanMuted,
    };
    const updated: HostRecord = {
      ...cur,
      autoTagsJson: JSON.stringify(nextAutoTags),
      updatedAt: new Date().toISOString(),
    };
    standalone.hosts[idx] = updated;
    emitStandalone('vps:updated', updated);
    return { ...updated };
  },

  async probe(id: string): Promise<ProbeSnapshot> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ProbeSnapshot>('HostService.ProbeHost', { id }, [id]);
    }
    const host = standalone.hosts.find((h) => h.id === id);
    if (!host) throw new Error(`Host not found: ${id}`);
    const snap = JSON.parse(host.probeJson || '{}') as ProbeSnapshot;
    snap.probedAt = new Date().toISOString();
    host.probeJson = JSON.stringify(snap);
    emitStandalone('probe:updated', snap);
    emitStandalone('vps:updated', host);
    return snap;
  },

  async listPhysicalNICs(): Promise<PhysicalNICInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<PhysicalNICInfo[] | null>('HostService.ListPhysicalNICs', {}, [])) ?? []
      );
    }
    return [
      { name: 'WLAN', ipv4: ['192.168.1.24'], isUp: true, isDefault: true },
      { name: 'Ethernet', ipv4: ['192.168.1.10'], isUp: true, isDefault: false },
    ];
  },

  async probePhysicalDirect(hostId: string, preferredNic = ''): Promise<PhysicalDirectResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<PhysicalDirectResult>(
        'HostService.ProbePhysicalDirect',
        { hostId, preferredNic },
        [hostId, preferredNic],
      );
    }
    const host = standalone.hosts.find((h) => h.id === hostId);
    if (!host) throw new Error(`Host not found: ${hostId}`);
    const now = new Date().toISOString();
    const direct: PhysicalDirectResult = {
      physicalDirectReachable: host.port !== 1,
      physicalDirectRttMs: host.port === 1 ? -1 : Math.max(12, (host.lastRttMs > 0 ? host.lastRttMs : 36) + 3),
      physicalNicName: preferredNic || 'WLAN',
      physicalLocalIp: preferredNic === 'Ethernet' ? '192.168.1.10' : '192.168.1.24',
      physicalDirectError: host.port === 1 ? 'connectex: connection refused' : '',
      probedAt: now,
    };
    const prev = JSON.parse(host.probeJson || '{}') as Partial<ProbeSnapshot>;
    // Incremental merge: preserve facts, ipQuality, protocolDeploy, speedtest
    const merged: Partial<ProbeSnapshot> = { ...prev, hostId, directProbe: direct, probedAt: now };
    host.probeJson = JSON.stringify(merged);
    emitStandalone('probe:updated', merged);
    emitStandalone('vps:updated', host);
    return direct;
  },

  async runReadOnlyAudit(hostId: string, preferredNic = ''): Promise<ProbeSnapshot> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ProbeSnapshot>(
        'HostService.RunReadOnlyAudit',
        { hostId, preferredNic },
        [hostId, preferredNic],
      );
    }
    const host = standalone.hosts.find((h) => h.id === hostId);
    if (!host) throw new Error(`Host not found: ${hostId}`);
    const now = new Date().toISOString();
    const prev = JSON.parse(host.probeJson || '{}') as Partial<ProbeSnapshot>;
    const direct = await HostsApi.probePhysicalDirect(hostId, preferredNic);
    const updatedSnap: ProbeSnapshot = {
      ...(prev as ProbeSnapshot),
      hostId,
      facts: {
        ...(prev.facts ?? {
          os: 'Debian GNU/Linux 12 (bookworm)',
          kernel: '6.1.0-26-amd64',
          arch: 'x86_64',
          virt: 'kvm',
          privilegeCmd: 'root',
          cpuCores: 2,
          cpuUsagePct: 9,
          ramUsedMb: 280,
          ramTotalMb: 2048,
          diskUsedGb: 6.5,
          diskTotalGb: 40,
          bbrStatus: 'bbr + fq',
          publicIp: host.host,
          usedBwGb: host.usedBwGb,
          monthlyBwGb: host.monthlyBwGb,
          networkMode: host.networkMode || 'public_ip',
          collectedAt: now,
        }),
        collectedAt: now,
      },
      directProbe: direct,
      ipQuality: {
        ...(prev.ipQuality ?? {
          ipv4: host.host,
          asn: 'AS24940',
          org: 'Example Backbone',
          region: host.region || 'Tokyo, JP',
          ipType: 'isp',
          isNative: true,
          riskSources: [
            { provider: 'IPPure', score: 12, riskLevel: 'low' },
            { provider: 'Scamalytics', score: 14, riskLevel: 'low' },
            { provider: 'ipapi.is', degraded: true, error: 'rate limited' },
          ],
          degradedSources: ['ipapi.is'],
          blacklistClean: true,
          blacklistCount: 0,
          blacklistChecked: 12,
          unlock: prev.unlock ?? [],
        }),
        collectedAt: now,
      },
      probedAt: now,
      stale: false,
    };
    host.probeJson = JSON.stringify(updatedSnap);
    emitStandalone('probe:updated', updatedSnap);
    emitStandalone('vps:updated', host);
    return updatedSnap;
  },

  async buildSingBoxClientBundle(req: SingBoxClientBundleRequest): Promise<SingBoxClientBundle> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SingBoxClientBundle>(
        'HostService.BuildSingBoxClientBundle',
        req,
        [req],
      );
    }
    const serverName = req.realityServer || 'www.apple.com';
    const tag = encodeURIComponent(req.nodeName || req.publicHost);
    const vlessUri = `vless://${req.vlessUuid}@${req.publicHost}:${req.vlessPort}?encryption=none&flow=xtls-rprx-vision&security=reality&sni=${serverName}&pbk=${req.realityPublicKey}&sid=${req.realityShortId}#${tag}-vless`;
    const anytlsUri = `anytls://${req.anytlsPassword}@${req.publicHost}:${req.anytlsPort}?sni=${serverName}#${tag}-anytls`;
    const mobileCfg = {
      log: { level: 'warn' },
      dns: { servers: [{ tag: 'remote', type: 'https', server: '1.1.1.1' }] },
      inbounds: [{ type: 'tun', tag: 'tun-in', mtu: 1400, auto_route: true }],
      outbounds: [{ type: 'vless', tag: 'proxy', server: req.publicHost, server_port: req.vlessPort }],
    };
    return {
      recommendedPrimary: req.primaryProtocol || 'vless',
      vlessUri,
      anytlsUri,
      mobileConfigJson: JSON.stringify(mobileCfg, null, 2),
      desktopConfigJson: JSON.stringify(mobileCfg, null, 2),
      protocols: ['vless', 'anytls'],
      mobileMtu: 1400,
      generatedAt: new Date().toISOString(),
    };
  },

  async runProtocolQuickSpeedtest(req: SpeedtestV1Request): Promise<SpeedtestV1Summary> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestV1Summary>(
        'HostService.RunProtocolQuickSpeedtest',
        req,
        [req],
      );
    }
    const now = new Date().toISOString();
    const protocols: SpeedtestProtocolMetric[] = (
      req.protocols?.length
        ? req.protocols
        : [
            { protocol: 'vless', host: '203.0.113.10', port: 11443 },
            { protocol: 'anytls', host: '203.0.113.10', port: 10443 },
          ]
    ).map((p, idx) => ({
      protocol: p.protocol,
      host: p.host,
      port: p.port,
      reachable: true,
      ttfbMs: 42 + idx * 9,
      singleMbps: 165 - idx * 18,
      multiMbps: 240 - idx * 22,
      recommended: idx === 0,
    }));
    const report: SpeedtestV1Summary = {
      hostId: req.hostId,
      physicalNicName: req.preferredNic || 'WLAN',
      physicalLocalIp: '192.168.1.24',
      tunBypassVerified: true,
      runnerMode: 'mock',
      results: protocols,
      protocols,
      recommendedProto: protocols[0]?.protocol || 'vless',
      degraded: false,
      summary: 'VLESS Vision recommended',
      testedAt: now,
      probedAt: now,
    };
    const host = standalone.hosts.find((h) => h.id === req.hostId);
    if (host) {
      const prev = JSON.parse(host.probeJson || '{}') as Partial<ProbeSnapshot>;
      const merged = { ...prev, hostId: req.hostId, speedtest: report, probedAt: now };
      host.probeJson = JSON.stringify(merged);
      emitStandalone('probe:updated', merged);
      emitStandalone('vps:updated', host);
    }
    return report;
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
    return standalone.hostLogs.filter((l) => l.hostId === hostId).slice(0, limit);
  },

  async listWorkflowRuns(hostId: string, limit = 50): Promise<HostWorkflowRunRecord[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<HostWorkflowRunRecord[] | null>(
          'HostService.ListHostWorkflowRuns',
          { hostId, limit },
          [hostId, limit],
        )) ?? []
      );
    }
    return standalone.hostRuns.filter((r) => r.hostId === hostId).slice(0, limit);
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
    const existing = standalone.sshSessions.get(hostId);
    if (existing) {
      return {
        sessionId: existing.sessionId,
        hostId: existing.hostId,
        hostName: existing.hostName,
        state: 'connected',
        reused: true,
        scrollback: existing.scrollback,
        seq: existing.seq,
        cols: existing.cols,
        rows: existing.rows,
      };
    }
    const host = standalone.hosts.find((h) => h.id === hostId);
    const hostName = host?.name ?? hostId;
    const sessionId = `pty_demo_${hostId}`;
    const banner = `Welcome to ${hostName} (RouteHelm PTY)\r\n${host?.username ?? 'root'}@${hostId}:/root# `;
    const sess = { sessionId, hostId, hostName, scrollback: banner, cwd: '/root', cols, rows, seq: 1 };
    standalone.sshSessions.set(hostId, sess);
    emitStandalone('ssh:state', { type: 'state', sessionId, hostId, state: 'connected' });
    return {
      sessionId,
      hostId,
      hostName,
      state: 'connected',
      reused: false,
      scrollback: banner,
      seq: 1,
      cols,
      rows,
    };
  },

  async sendInput(sessionId: string, data: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SSHService.SendInput', { sessionId, data }, [sessionId, data]);
      return;
    }
    const sess = Array.from(standalone.sshSessions.values()).find((s) => s.sessionId === sessionId);
    if (!sess) return;
    const out = data.includes('\n') || data.includes('\r') ? `${data.trim()}\r\n${sess.hostId}:${sess.cwd}# ` : data;
    sess.scrollback += out;
    sess.seq += 1;
    emitStandalone('ssh:data', { type: 'data', sessionId, hostId: sess.hostId, data: out, seq: sess.seq });
  },

  async resize(sessionId: string, cols: number, rows: number): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SSHService.ResizePTY', { sessionId, cols, rows }, [sessionId, cols, rows]);
      return;
    }
    const sess = Array.from(standalone.sshSessions.values()).find((s) => s.sessionId === sessionId);
    if (sess) {
      sess.cols = cols;
      sess.rows = rows;
    }
  },

  async closeSession(sessionId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SSHService.CloseSession', { sessionId }, [sessionId]);
      return;
    }
    for (const [hid, s] of standalone.sshSessions.entries()) {
      if (s.sessionId === sessionId) {
        standalone.sshSessions.delete(hid);
        emitStandalone('ssh:state', { type: 'state', sessionId, hostId: hid, state: 'disconnected' });
      }
    }
  },

  async listActiveSessions(): Promise<ActiveSessionInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<ActiveSessionInfo[] | null>('SSHService.ListActiveSessions', {}, [])) ?? [];
    }
    return Array.from(standalone.sshSessions.values()).map((s) => ({
      sessionId: s.sessionId,
      hostId: s.hostId,
      hostName: s.hostName,
      kind: 'SSH',
      state: 'connected',
      createdAt: new Date().toISOString(),
      cols: s.cols,
      rows: s.rows,
    }));
  },

  async prepareAgentDiagnostic(hostId: string, excerpt: string): Promise<string> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('SSHService.PrepareAgentDiagnostic', { hostId, excerpt }, [hostId, excerpt]);
    }
    return scrubStandalone(excerpt);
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

export const SftpApi = {
  async listDir(hostId: string, remoteDir: string): Promise<RemoteFileEntry[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<RemoteFileEntry[] | null>(
          'SFTPService.ListDir',
          { hostId, remoteDir },
          [hostId, remoteDir],
        )) ?? []
      );
    }
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const prefix = remoteDir === '/' ? '/' : `${remoteDir.replace(/\/$/, '')}/`;
    const entries: RemoteFileEntry[] = [];
    for (const [p, meta] of fsMap.entries()) {
      if (p === remoteDir) continue;
      if (p.startsWith(prefix)) {
        const rest = p.slice(prefix.length);
        if (!rest.includes('/')) {
          entries.push({
            name: rest,
            path: p,
            isDir: meta.isDir,
            size: meta.isDir ? 0 : meta.binary ? 128 : meta.content.length,
            mode: meta.mode,
            modTime: '2026-11-27T21:00:00Z',
          });
        }
      }
    }
    return entries.sort((a, b) => (a.isDir === b.isDir ? a.name.localeCompare(b.name) : a.isDir ? -1 : 1));
  },

  async readTextPreview(hostId: string, remotePath: string): Promise<TextPreview> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<TextPreview>(
        'SFTPService.ReadTextPreview',
        { hostId, remotePath },
        [hostId, remotePath],
      );
    }
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const item = fsMap.get(remotePath);
    if (!item) throw new Error(`File not found: ${remotePath}`);
    if (item.binary) {
      return { path: remotePath, size: 128, content: '', isBinary: true, tooLarge: false };
    }
    return { path: remotePath, size: item.content.length, content: item.content, isBinary: false, tooLarge: false };
  },

  async saveTextFile(
    hostId: string,
    remotePath: string,
    content: string,
    createBackup: boolean,
  ): Promise<SaveFileResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SaveFileResult>(
        'SFTPService.SaveTextFile',
        { hostId, remotePath, content, createBackup },
        [hostId, remotePath, content, createBackup],
      );
    }
    if (remotePath.startsWith('/readonly')) {
      throw new Error('permission denied');
    }
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const existing = fsMap.get(remotePath);
    let backupPath = '';
    if (createBackup && existing && !existing.isDir) {
      backupPath = `${remotePath}.bak`;
      fsMap.set(backupPath, { ...existing });
    }
    fsMap.set(remotePath, { content, isDir: false, mode: existing?.mode ?? '0644' });
    const host = standalone.hosts.find((h) => h.id === hostId);
    if (host) {
      host.zeroWrite = false;
      host.mutatingOps += 1;
    }
    return { path: remotePath, backupPath, bytes: content.length };
  },

  async uploadFile(hostId: string, remotePath: string, file: File): Promise<void> {
    if (detectRuntimeMode() === 'http') {
      const base = getHttpApiBase();
      const fd = new FormData();
      fd.append('file', file);
      const res = await fetch(
        `${base}/api/sftp/upload?hostId=${encodeURIComponent(hostId)}&path=${encodeURIComponent(remotePath)}`,
        { method: 'POST', headers: getHttpAuthHeaders(), body: fd },
      );
      if (!res.ok) {
        const err = (await res.json().catch(() => ({}))) as { error?: { message?: string } };
        throw new Error(err.error?.message || `Upload HTTP ${res.status}`);
      }
      return;
    }
    const buf = await file.arrayBuffer();
    const bytes = new Uint8Array(buf);
    let bin = '';
    for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
    const b64 = btoa(bin);
    if (detectRuntimeMode() === 'wails') {
      await callBackend('SFTPService.UploadBase64', { hostId, remotePath, base64Data: b64 }, [
        hostId,
        remotePath,
        b64,
      ]);
      return;
    }
    if (remotePath.startsWith('/readonly')) throw new Error('permission denied');
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const transferId = `sftp-up-${Date.now().toString(36)}`;
    const fileName = remotePath.split('/').filter(Boolean).pop() || file.name || 'file';
    emitStandalone('sftp:progress', {
      transferId,
      hostId,
      direction: 'upload',
      remotePath,
      fileName,
      bytesSent: Math.floor(bytes.length / 2),
      totalBytes: bytes.length,
      percent: 50,
      done: false,
    } satisfies SftpProgressEvent);
    fsMap.set(remotePath, { content: new TextDecoder().decode(bytes), isDir: false, mode: '0644' });
    emitStandalone('sftp:progress', {
      transferId,
      hostId,
      direction: 'upload',
      remotePath,
      fileName,
      bytesSent: bytes.length,
      totalBytes: bytes.length,
      percent: 100,
      done: true,
    } satisfies SftpProgressEvent);
  },

  async downloadFileBytes(hostId: string, remotePath: string): Promise<Blob> {
    if (detectRuntimeMode() === 'http') {
      const base = getHttpApiBase();
      const res = await fetch(
        `${base}/api/sftp/download?hostId=${encodeURIComponent(hostId)}&path=${encodeURIComponent(remotePath)}`,
        { headers: getHttpAuthHeaders() },
      );
      if (!res.ok) throw new Error(`Download HTTP ${res.status}`);
      return res.blob();
    }
    if (detectRuntimeMode() === 'wails') {
      const b64 = await callBackend<string>('SFTPService.DownloadBase64', { hostId, remotePath }, [
        hostId,
        remotePath,
      ]);
      const bin = atob(b64);
      const arr = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) arr[i] = bin.charCodeAt(i);
      return new Blob([arr]);
    }
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const item = fsMap.get(remotePath);
    if (!item) throw new Error(`File not found: ${remotePath}`);
    const blob = new Blob([item.content], { type: 'application/octet-stream' });
    const fileName = remotePath.split('/').filter(Boolean).pop() || 'file';
    emitStandalone('sftp:progress', {
      transferId: `sftp-dl-${Date.now().toString(36)}`,
      hostId,
      direction: 'download',
      remotePath,
      fileName,
      bytesSent: blob.size,
      totalBytes: blob.size,
      percent: 100,
      done: true,
    } satisfies SftpProgressEvent);
    return blob;
  },

  async mkdir(hostId: string, remoteDir: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SFTPService.Mkdir', { hostId, remoteDir }, [hostId, remoteDir]);
      return;
    }
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    fsMap.set(remoteDir, { content: '', isDir: true, mode: '0755' });
  },

  async remove(hostId: string, remotePath: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SFTPService.Remove', { hostId, remotePath }, [hostId, remotePath]);
      return;
    }
    if (remotePath.startsWith('/readonly')) throw new Error('permission denied');
    standalone.sftpFiles.get(hostId)?.delete(remotePath);
  },

  async rename(hostId: string, oldPath: string, newPath: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SFTPService.Rename', { hostId, oldPath, newPath }, [
        hostId,
        oldPath,
        newPath,
      ]);
      return;
    }
    if (oldPath.startsWith('/readonly') || newPath.startsWith('/readonly')) {
      throw new Error('permission denied');
    }
    const fsMap = standalone.sftpFiles.get(hostId);
    const cur = fsMap?.get(oldPath);
    if (fsMap && cur) {
      fsMap.delete(oldPath);
      fsMap.set(newPath, cur);
    }
  },

  async chmod(hostId: string, remotePath: string, modeOctal: string): Promise<RemoteFileEntry> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<RemoteFileEntry>(
        'SFTPService.Chmod',
        { hostId, remotePath, modeOctal },
        [hostId, remotePath, modeOctal],
      );
    }
    const cleanMode = modeOctal.trim();
    if (!/^0?[0-7]{3}$/.test(cleanMode)) {
      throw new Error('modeOctal must match ^0?[0-7]{3}$ (SUID/SGID forbidden)');
    }
    const cleanPath = remotePath.trim();
    if (!cleanPath || cleanPath === '/' || cleanPath.includes('..')) {
      throw new Error('invalid remotePath for chmod');
    }
    if (cleanPath.startsWith('/readonly')) {
      throw new Error('permission denied');
    }
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const cur = fsMap.get(cleanPath);
    if (!cur) throw new Error(`File not found: ${cleanPath}`);
    const normalizedMode = cleanMode.length === 3 ? `0${cleanMode}` : cleanMode;
    cur.mode = normalizedMode;
    fsMap.set(cleanPath, cur);
    return {
      name: cleanPath.split('/').filter(Boolean).pop() || cleanPath,
      path: cleanPath,
      isDir: cur.isDir,
      size: cur.content.length,
      mode: normalizedMode,
      modTime: new Date().toISOString(),
    };
  },
};

function syncStandaloneApprovalPart(sessionId: string, state: AgentHITLState) {
  const msgs = standalone.agentMessages.get(sessionId);
  if (!msgs) return;
  for (let i = msgs.length - 1; i >= 0; i--) {
    const parts = msgs[i].parts;
    let changed = false;
    for (const p of parts) {
      if (p.type === 'approval-request' && p.approvalId === state.approvalId) {
        p.approvalStatus = state.status;
        if (state.riskTier) p.riskTier = state.riskTier;
        if (typeof state.canGrantSessionHost === 'boolean') {
          p.canGrantSessionHost = state.canGrantSessionHost;
        }
        if (state.editedCommand) p.editedCommand = state.editedCommand;
        if (state.mode) p.mode = state.mode;
        if (state.failPolicy) p.failPolicy = state.failPolicy;
        if (state.matrix) p.matrix = state.matrix;
        changed = true;
      }
    }
    if (changed) break;
  }
}

function syncStandaloneSecretPromptPart(sessionId: string, state: SecretPromptState) {
  const msgs = standalone.agentMessages.get(sessionId);
  if (!msgs) return;
  for (let i = msgs.length - 1; i >= 0; i--) {
    const parts = msgs[i].parts;
    let changed = false;
    for (const p of parts) {
      if (p.type === 'secret-input-request' && p.secretPrompt?.requestId === state.requestId) {
        p.secretPrompt = { ...state };
        changed = true;
      }
    }
    if (changed) break;
  }
}

function maskHintAscii(secret: string): string {
  const s = secret.trim();
  if (s.length <= 4) return '****';
  const head = s.slice(0, 2).replace(/[^\x20-\x7e]/g, '*');
  const tail = s.slice(-2).replace(/[^\x20-\x7e]/g, '*');
  return `${head}****${tail}`;
}

function normalizeAirlockPreview(raw: AirlockPreviewResult): AirlockPreviewResult {
  const hits = Array.isArray(raw.hits)
    ? raw.hits.map((h) => ({
        ...h,
        hint: (h.hint || '****').replace(/[^\x20-\x7e]/g, '*'),
      }))
    : [];
  return {
    ...raw,
    hits,
    hasSecrets: Boolean(raw.hasSecrets),
    hasSuspicious: Boolean(raw.hasSuspicious),
  };
}

function hasPublicIPv4Standalone(text: string): string {
  const m = text.match(/\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})\b/g);
  if (!m) return '';
  for (const ip of m) {
    const octets = ip.split('.').map(Number);
    if (octets.length !== 4) continue;
    const [a, b] = octets;
    if (a === 10 || a === 127 || a === 0) continue;
    if (a === 192 && b === 168) continue;
    if (a === 172 && b >= 16 && b <= 31) continue;
    return ip;
  }
  return '';
}

export interface PreviewPromptAirlockOptions {
  promoteSuspicious?: boolean;
}

export function previewPromptAirlockStandalone(
  raw: string,
  options?: PreviewPromptAirlockOptions,
): AirlockPreviewResult {
  if (!raw || !raw.trim()) {
    return { displayText: raw, llmText: raw, hits: [], hasSecrets: false, hasSuspicious: false };
  }
  const promoteSuspicious = Boolean(options?.promoteSuspicious);
  const spans: Array<{ start: number; end: number; kind: string; confidence: 'high' | 'suspicious' }> = [];
  const hostHint = hasPublicIPv4Standalone(raw);
  const isAlreadyToken = (val: string): boolean =>
    !val ||
    val.startsWith('vault://') ||
    val === '[REDACTED_SECRET]' ||
    /^\{\{[A-Z0-9_]+\}\}$/.test(val);

  const addSpan = (start: number, end: number, kind: string, confidence: 'high' | 'suspicious') => {
    if (start < 0 || end <= start) return;
    for (const s of spans) {
      if (start < s.end && end > s.start) return;
    }
    spans.push({ start, end, kind, confidence });
  };

  // 1. PEM private keys
  const pemRe = /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----/g;
  for (const m of raw.matchAll(pemRe)) {
    if (m.index !== undefined) {
      addSpan(m.index, m.index + m[0].length, 'ssh_private_key', 'high');
    }
  }

  // 2. Named CJK / English passwords & keys
  const namedRe =
    /(?:(?:root\s*|ssh\s*|登录|初始|默认|服务器|主机)?(?:密码|密碼|口令|私钥密码|密钥|私钥)|(?:password|passwd|passphrase|pwd|pass|secret|api[_-]?key|token))["']?[ \t]*(?:[:：=][ \t]*|[为為是][ \t]*[:：]?[ \t]*|[ \t]+)(?:"([^"\r\n]{4,128})"|'([^'\r\n]{4,128})'|([^\s"'`，。；：、]{4,96}))/gi;
  for (const m of raw.matchAll(namedRe)) {
    const val = m[1] || m[2] || m[3] || '';
    if (isAlreadyToken(val)) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 2b. sshpass -p <password>
  const sshpassRe = /\bsshpass\s+-p\s*(?:"([^"\r\n]+)"|'([^'\r\n]+)'|([^\s"'`，。；：、]+))/gi;
  for (const m of raw.matchAll(sshpassRe)) {
    const val = m[1] || m[2] || m[3] || '';
    if (isAlreadyToken(val)) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 2c. Two-line VPS panel copy-paste labels (e.g. "密码\nHk9#mP2$vL8q")
  const twoLineRe =
    /(?:^|\r?\n)[ \t]*(?:(?:root\s*|ssh\s*|登录|初始|默认|服务器|主机|系统|面板)?(?:密码|密碼|口令)|(?:initial\s+|root\s+|ssh\s+)?(?:password|passwd|passphrase))[ \t]*[:：]?[ \t]*\r?\n[ \t]*([^\s"'`，。；：、]{4,96})/gi;
  for (const m of raw.matchAll(twoLineRe)) {
    const val = m[1] || '';
    if (isAlreadyToken(val) || val.includes(':') || val.includes('：')) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 3. Bare VPS tuple: IP [port] user pass
  const bareRe =
    /\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})(?:(?:\s+|[:/])\d{2,5})?(?:\s+|[:/])(root|ubuntu|debian|centos|alpine|admin|ec2-user)(?:\s+|[:/])([^\s"'`，。；：、]{6,96})/gi;
  for (const m of raw.matchAll(bareRe)) {
    const val = m[3] || '';
    if (isAlreadyToken(val)) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 4. Suspicious unlabeled high-entropy token adjacent to a public IPv4
  if (hostHint) {
    const tokRe = /[^\s，。；：、“”‘’（）【】]+/g;
    for (const m of raw.matchAll(tokRe)) {
      const tok = m[0];
      const start = m.index ?? 0;
      const end = start + tok.length;
      if (tok.length < 8 || tok.length > 64 || !/^[\x21-\x7e]+$/.test(tok)) continue;
      if (tok.includes('=') || tok.includes('://') || tok.startsWith('/') || tok.startsWith('@')) continue;
      if (/^\d+\.\d+\.\d+\.\d+(?::\d+)?$/.test(tok)) continue;
      if (/^\d+-\d+$/.test(tok) || isAlreadyToken(tok)) continue;
      let hasUpper = false;
      let hasLower = false;
      let hasDigit = false;
      let hasSym = false;
      for (const ch of tok) {
        if (ch >= 'A' && ch <= 'Z') hasUpper = true;
        else if (ch >= 'a' && ch <= 'z') hasLower = true;
        else if (ch >= '0' && ch <= '9') hasDigit = true;
        else if (ch !== '-' && ch !== '_' && ch !== '.') hasSym = true;
      }
      if (!hasSym && /^[A-Za-z0-9]+(?:[-_.][A-Za-z0-9]+)+$/.test(tok)) continue;
      const classes = Number(hasUpper) + Number(hasLower) + Number(hasDigit) + Number(hasSym);
      if (classes >= 3 && (hasSym || tok.length >= 12)) {
        addSpan(start, end, 'secret', 'suspicious');
      }
    }
  }

  spans.sort((a, b) => a.start - b.start);
  let displayText = '';
  let llmText = '';
  let cursor = 0;
  const hits: AirlockHit[] = [];
  let hasSecrets = false;
  let hasSuspicious = false;
  let passSeq = 0;
  let keySeq = 0;
  let tokenSeq = 0;
  const placeholderBySecret = new Map<string, string>();
  const nextPlaceholder = (kind: string, val: string): string => {
    const existing = placeholderBySecret.get(val);
    if (existing) return existing;
    let ph: string;
    if (kind === 'ssh_private_key') {
      keySeq += 1;
      ph = `{{SSH_PRIVATE_KEY_${keySeq}}}`;
    } else if (kind === 'ssh_password') {
      passSeq += 1;
      ph = `{{SSH_PASSWORD_${passSeq}}}`;
    } else {
      tokenSeq += 1;
      ph = `{{SECRET_TOKEN_${tokenSeq}}}`;
    }
    placeholderBySecret.set(val, ph);
    return ph;
  };

  for (const sp of spans) {
    const val = raw.slice(sp.start, sp.end);
    const promoted = sp.confidence === 'suspicious' && promoteSuspicious;
    const effectiveConfidence: 'high' | 'suspicious' = promoted ? 'high' : sp.confidence;
    const effectiveKind = promoted ? 'ssh_password' : sp.kind;
    if (effectiveConfidence === 'high') {
      const placeholder = nextPlaceholder(effectiveKind, val);
      hits.push({
        kind: effectiveKind,
        confidence: 'high',
        hint: maskHintAscii(val),
        length: Array.from(val).length,
        ...(hostHint ? { hostHint } : {}),
        placeholder,
      });
      hasSecrets = true;
      displayText += raw.slice(cursor, sp.start) + '••••••••';
      llmText += raw.slice(cursor, sp.start) + placeholder;
      cursor = sp.end;
    } else {
      hits.push({
        kind: effectiveKind,
        confidence: 'suspicious',
        hint: maskHintAscii(val),
        length: Array.from(val).length,
        ...(hostHint ? { hostHint } : {}),
      });
      hasSuspicious = true;
    }
  }
  displayText += raw.slice(cursor);
  llmText += raw.slice(cursor);

  return {
    displayText,
    llmText,
    hits,
    hasSecrets,
    hasSuspicious,
  };
}

export const AgentApi = {
  async probeMagpie(): Promise<MagpieStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<MagpieStatus>('AgentService.ProbeMagpie', {}, []);
    }
    emitStandalone('agent:providers', { magpie: standalone.magpieStatus });
    return { ...standalone.magpieStatus };
  },

  async previewPromptSecrets(raw: string): Promise<AirlockPreviewResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<AirlockPreviewResult>(
        'AgentService.PreviewPromptSecrets',
        { raw },
        [raw],
      );
      return normalizeAirlockPreview(res);
    }
    return previewPromptAirlockStandalone(raw);
  },

  async syncModelsDev(): Promise<ModelsDevCatalog> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ModelsDevCatalog>('AgentService.SyncModelsDev', {}, []);
    }
    standalone.agentCatalog = {
      ...standalone.agentCatalog,
      source: 'online',
      syncedAt: new Date().toISOString(),
    };
    emitStandalone('agent:providers', { catalog: standalone.agentCatalog });
    return standalone.agentCatalog;
  },

  async listCatalogProviders(): Promise<ModelsDevCatalog> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ModelsDevCatalog>('AgentService.ListCatalogProviders', {}, []);
    }
    return standalone.agentCatalog;
  },

  async searchModels(query = '', providerId = ''): Promise<CatalogModel[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<CatalogModel[] | null>(
          'AgentService.SearchModels',
          { query, providerId },
          [query, providerId],
        )) ?? []
      );
    }
    const q = query.trim().toLowerCase();
    const pf = providerId.trim().toLowerCase();
    const out: CatalogModel[] = [];
    for (const p of standalone.agentCatalog.providers) {
      if (pf && p.id.toLowerCase() !== pf) continue;
      for (const m of p.models) {
        if (!q || m.id.toLowerCase().includes(q) || m.name.toLowerCase().includes(q) || p.name.toLowerCase().includes(q)) {
          out.push(m);
        }
      }
    }
    return out;
  },

  async listCapabilities(): Promise<CapabilityMeta[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<CapabilityMeta[] | null>('AgentService.ListCapabilities', {}, [])) ?? [];
    }
    const c = standalone.settings.agent.capabilities;
    return [
      { key: 'uiNav', toolNames: ['ui_nav'], enabled: c.uiNav, riskTier: 'low', manualOnly: true },
      { key: 'settingsPatch', toolNames: ['settings_patch'], enabled: c.settingsPatch, riskTier: 'tiered', manualOnly: true },
      { key: 'vpsRead', toolNames: ['vps_facts_read', 'probe_doh', 'probe_telemetry_read', 'vps_direct_nic_probe'], enabled: c.vpsRead, riskTier: 'read-only', manualOnly: true },
      { key: 'vpsManage', toolNames: ['vps_create_host', 'vps_update_host', 'vps_rotate_credential', 'probe_hub_manage', 'terminal_snippet_manage'], enabled: c.vpsManage, riskTier: 'medium', manualOnly: true },
      { key: 'vaultInput', toolNames: ['vault_request_secret'], enabled: c.vaultInput, riskTier: 'zero-trust', manualOnly: true },
      { key: 'logSearch', toolNames: ['logs_search'], enabled: c.logSearch, riskTier: 'read-only', manualOnly: true },
      { key: 'workflowEdit', toolNames: ['workflow_draft', 'workflow_save', 'workflow_update', 'workflow_distill_from_chat', 'workflow_preview_plan', 'custom_node_list', 'custom_node_save', 'custom_node_manage'], enabled: c.workflowEdit, riskTier: 'medium', manualOnly: true },
      { key: 'workflowDispatch', toolNames: ['workflow_run', 'multihost_exec', 'workflow_test_step'], enabled: c.workflowDispatch, riskTier: 'high', manualOnly: true },
      { key: 'sshExec', toolNames: ['ssh_exec'], enabled: c.sshExec, riskTier: 'high', manualOnly: true },
      { key: 'sftpTransfer', toolNames: ['sftp_read', 'sftp_write', 'sftp_chmod'], enabled: c.sftpTransfer, riskTier: 'high', manualOnly: true },
      { key: 'apiConnectors', toolNames: ['doc_fetch', 'connector_register', 'connector_http_call', 'connector_save_skill'], enabled: c.apiConnectors, riskTier: 'manual-only', manualOnly: true },
      { key: 'subscriptionRead', toolNames: ['sub_overview_read', 'sub_preview_compile', 'sub_route_test'], enabled: c.subscriptionRead ?? true, riskTier: 'read-only', manualOnly: true },
      { key: 'subscriptionManage', toolNames: ['sub_source_manage', 'sub_node_manage', 'sub_routing_save', 'sub_profile_publish'], enabled: c.subscriptionManage ?? true, riskTier: 'high', manualOnly: true },
    ];
  },

  async listSessions(filter: {
    category?: string;
    query?: string;
    includeArchived?: boolean;
    onlyArchived?: boolean;
  } = {}): Promise<AgentSession[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<AgentSession[] | null>('AgentService.ListSessions', filter, [filter])) ?? []
      );
    }
    const cat = filter.category && filter.category !== 'all' ? filter.category : '';
    const q = (filter.query ?? '').trim().toLowerCase();
    return standalone.agentSessions
      .filter((s) => {
        if (filter.onlyArchived && !s.archived) return false;
        if (!filter.onlyArchived && !filter.includeArchived && s.archived) return false;
        if (cat && s.category !== cat) return false;
        if (q) {
          const msgs = standalone.agentMessages.get(s.id) ?? [];
          const hitTitle = s.title.toLowerCase().includes(q);
          const hitBody = msgs.some((m) => m.plainText.toLowerCase().includes(q));
          if (!hitTitle && !hitBody) return false;
        }
        return true;
      })
      .sort((a, b) => Number(b.pinned) - Number(a.pinned) || b.updatedAt.localeCompare(a.updatedAt));
  },

  async createSession(input: {
    title: string;
    category?: AgentSessionCategory;
    hostIds?: string[];
  }): Promise<AgentSession> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSession>('AgentService.CreateSession', input, [input]);
    }
    const now = new Date().toISOString();
    const sess: AgentSession = {
      id: `sess-${Date.now().toString(36)}`,
      title: scrubStandalone(input.title || 'New Agent Session'),
      category: input.category ?? 'manual',
      pinned: false,
      archived: false,
      unread: false,
      hostIds: input.hostIds ?? [],
      messageCount: 0,
      createdAt: now,
      updatedAt: now,
    };
    standalone.agentSessions = [sess, ...standalone.agentSessions];
    standalone.agentMessages.set(sess.id, []);
    emitStandalone('agent:session', { action: 'created', session: sess });
    return sess;
  },

  async openOrResumeSetupSession(input: OpenSetupSessionInput): Promise<OpenSetupSessionResult> {
    const normalizedMode = input.mode === 'deploy' ? 'setup' : input.mode || 'setup';
    const payload: OpenSetupSessionInput = {
      targetKind: input.targetKind,
      targetId: input.targetId,
      mode: normalizedMode,
      locale: input.locale || standalone.settings.ui.locale || 'zh-CN',
    };
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<OpenSetupSessionResult>(
        'AgentService.OpenOrResumeSetupSession',
        payload,
        [payload],
      );
    }

    const setupKey = `setup:${payload.targetKind}:${payload.targetId}`;
    const inbox = buildStandaloneSetupInbox();
    const item =
      payload.targetKind === 'connector'
        ? inbox.items.find((it) => it.id === payload.targetId)
        : undefined;
    const isZh = (payload.locale || 'zh-CN').toLowerCase().startsWith('zh');
    const displayName =
      payload.targetKind === 'probe_panel'
        ? isZh
          ? '探针监控面板'
          : 'Probe Monitor Panel'
        : item
          ? isZh
            ? item.name || item.nameEn || item.id
            : item.nameEn || item.name || item.id
          : payload.targetId;
    const title = isZh ? `[配置] ${displayName}` : `[Setup] ${displayName}`;
    const now = new Date().toISOString();

    const makeCardMsg = (sessionId: string, seq: number): UIMessage => {
      const greeting =
        payload.targetKind === 'probe_panel'
          ? isZh
            ? `已打开「${displayName}」配置会话，下方可直接选择符合选机护栏的部署位置或继续追问。`
            : `Opened "${displayName}" setup session. Pick an eligible deploy target below or ask anything in chat.`
          : isZh
            ? `已打开「${displayName}」配置会话，按下方步骤粘贴密钥即可本地加密验通，也可直接在此追问。`
            : `Opened "${displayName}" setup session. Follow the steps below to verify your key locally or ask questions here.`;
      const callId = `tc-setup-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
      const parts: UIMessagePart[] = [
        { type: 'text', text: greeting },
        {
          type: 'tool-result',
          toolCallId: callId,
          toolName: 'setup_wizard_card',
          status: 'ok',
          readOnly: true,
          result: {
            targetKind: payload.targetKind,
            targetId: payload.targetId,
            mode: normalizedMode,
            status: 'active',
            ...(item ? { item } : {}),
            probePanel: inbox.probePanel,
          },
        },
      ];
      return {
        id: `msg-setup-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`,
        sessionId,
        seq,
        role: 'assistant',
        parts,
        plainText: greeting,
        createdAt: now,
      };
    };

    const existing = standalone.agentSessions.find(
      (s) => !s.archived && s.category === 'setup' && s.setupKey === setupKey,
    );

    if (existing) {
      const msgs = standalone.agentMessages.get(existing.id) ?? [];
      let latestActiveMatches = false;
      for (let i = msgs.length - 1; i >= 0; i -= 1) {
        const cardPart = msgs[i].parts.find(
          (p) => p.type === 'tool-result' && p.toolName === 'setup_wizard_card',
        );
        if (cardPart && cardPart.result && typeof cardPart.result === 'object') {
          const r = cardPart.result as Record<string, unknown>;
          const isCompleted = r.status === 'completed' || Boolean(r.completed);
          if (
            !isCompleted &&
            r.targetKind === payload.targetKind &&
            r.targetId === payload.targetId &&
            (r.mode || 'setup') === normalizedMode
          ) {
            latestActiveMatches = true;
          }
          break;
        }
      }
      if (!latestActiveMatches) {
        const updatedPrevMsgs = msgs.map((m) => {
          if (m.role !== 'assistant') return m;
          let changed = false;
          const nextParts = m.parts.map((p) => {
            if (
              p.type === 'tool-result' &&
              p.toolName === 'setup_wizard_card' &&
              p.result &&
              typeof p.result === 'object'
            ) {
              const r = p.result as Record<string, unknown>;
              if (r.status === 'active') {
                changed = true;
                return { ...p, result: { ...r, status: 'superseded' } };
              }
            }
            return p;
          });
          return changed ? { ...m, parts: nextParts } : m;
        });
        const nextMsgs = [...updatedPrevMsgs, makeCardMsg(existing.id, updatedPrevMsgs.length + 1)];
        standalone.agentMessages.set(existing.id, nextMsgs);
        existing.messageCount = nextMsgs.length;
        existing.updatedAt = now;
        emitStandalone('agent:session_updated', {
          sessionId: existing.id,
          title: existing.title,
          updatedAt: now,
          source: 'agent',
        } satisfies AgentSessionUpdatedPayload);
      }
      const detail = await AgentApi.getSession(existing.id);
      return {
        sessionId: existing.id,
        created: false,
        resumed: true,
        setupKey,
        session: detail,
      };
    }

    const sess: AgentSession = {
      id: `sess-setup-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 5)}`,
      title,
      category: 'setup',
      setupKey,
      pinned: false,
      archived: false,
      unread: false,
      hostIds: [],
      messageCount: 1,
      createdAt: now,
      updatedAt: now,
    };
    const initMsg = makeCardMsg(sess.id, 1);
    standalone.agentSessions = [sess, ...standalone.agentSessions];
    standalone.agentMessages.set(sess.id, [initMsg]);
    emitStandalone('agent:session', { action: 'created', session: sess });
    const detail = await AgentApi.getSession(sess.id);
    return {
      sessionId: sess.id,
      created: true,
      resumed: false,
      setupKey,
      session: detail,
    };
  },

  async getSession(sessionId: string): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>('AgentService.GetSession', { sessionId }, [sessionId]);
    }
    const sess = standalone.agentSessions.find((s) => s.id === sessionId);
    if (!sess) throw new Error(`Session not found: ${sessionId}`);
    const msgs = standalone.agentMessages.get(sessionId) ?? [];
    let activeRunId = '';
    for (const [rid, meta] of standalone.activeRunMeta.entries()) {
      if (meta.sessionId === sessionId && standalone.activeRuns.has(rid)) {
        activeRunId = rid;
        break;
      }
    }
    return {
      session: { ...sess, messageCount: msgs.length },
      messages: msgs.map((m) => ({ ...m, parts: [...m.parts] })),
      ...(activeRunId ? { activeRunId } : {}),
    };
  },

  async updateSession(input: {
    sessionId: string;
    title?: string;
    pinned?: boolean;
    archived?: boolean;
    unread?: boolean;
  }): Promise<AgentSession> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSession>('AgentService.UpdateSession', input, [input]);
    }
    const idx = standalone.agentSessions.findIndex((s) => s.id === input.sessionId);
    if (idx < 0) throw new Error(`Session not found: ${input.sessionId}`);
    const cur = standalone.agentSessions[idx];
    const next: AgentSession = {
      ...cur,
      title: input.title !== undefined ? scrubStandalone(input.title) : cur.title,
      pinned: input.pinned !== undefined ? input.pinned : cur.pinned,
      archived: input.archived !== undefined ? input.archived : cur.archived,
      unread: input.unread !== undefined ? input.unread : cur.unread,
      updatedAt: new Date().toISOString(),
    };
    standalone.agentSessions[idx] = next;
    emitStandalone('agent:session', { action: 'updated', session: next });
    return next;
  },

  async renameSession(sessionId: string, title: string): Promise<AgentSession> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSession>(
        'AgentService.RenameSession',
        { sessionId, title },
        [sessionId, title],
      );
    }
    const cleaned = title
      .replace(/[\r\n\t\x00-\x1f\x7f]+/g, ' ')
      .replace(/\s+/g, ' ')
      .trim();
    if (!cleaned) {
      throw new Error('Session title cannot be empty');
    }
    const clamped = Array.from(cleaned).slice(0, 80).join('');
    const idx = standalone.agentSessions.findIndex((s) => s.id === sessionId);
    if (idx < 0) throw new Error(`Session not found: ${sessionId}`);
    const cur = standalone.agentSessions[idx];
    const next: AgentSession = {
      ...cur,
      title: scrubStandalone(clamped),
      updatedAt: new Date().toISOString(),
    };
    standalone.agentSessions[idx] = next;
    emitStandalone('agent:session_updated', {
      sessionId: next.id,
      title: next.title,
      updatedAt: next.updatedAt,
      source: 'user',
    } satisfies AgentSessionUpdatedPayload);
    emitStandalone('agent:session', { action: 'updated', session: next });
    return next;
  },

  async deleteSession(sessionId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('AgentService.DeleteSession', { sessionId }, [sessionId]);
      return;
    }
    standalone.agentSessions = standalone.agentSessions.filter((s) => s.id !== sessionId);
    standalone.agentMessages.delete(sessionId);
    emitStandalone('agent:session', { action: 'deleted', sessionId });
  },

  async forkSession(sessionId: string, messageId: string, newTitle = ''): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>(
        'AgentService.ForkSession',
        { sessionId, messageId, newTitle },
        [sessionId, messageId, newTitle],
      );
    }
    const src = await AgentApi.getSession(sessionId);
    const idx = src.messages.findIndex((m) => m.id === messageId);
    const sliced = idx >= 0 ? src.messages.slice(0, idx + 1) : src.messages;
    const now = new Date().toISOString();
    const forked: AgentSession = {
      ...src.session,
      id: `sess-fork-${Date.now().toString(36)}`,
      title: newTitle || `${src.session.title} (Fork)`,
      parentSessionId: src.session.id,
      forkMessageId: messageId,
      pinned: false,
      messageCount: sliced.length,
      createdAt: now,
      updatedAt: now,
    };
    standalone.agentSessions = [forked, ...standalone.agentSessions];
    standalone.agentMessages.set(
      forked.id,
      sliced.map((m, i) => ({ ...m, id: `msg-fork-${i}-${Date.now()}`, sessionId: forked.id })),
    );
    emitStandalone('agent:session', { action: 'forked', session: forked });
    return AgentApi.getSession(forked.id);
  },

  async rewindSession(sessionId: string, fromMessageId: string): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>(
        'AgentService.RewindSession',
        { sessionId, fromMessageId },
        [sessionId, fromMessageId],
      );
    }
    const detail = await AgentApi.getSession(sessionId);
    const msgs = detail.messages;
    const idx = msgs.findIndex((m) => m.id === fromMessageId);
    if (idx < 0) {
      throw new Error(`message not found: ${fromMessageId}`);
    }
    const kept = msgs.slice(0, idx);
    const now = new Date().toISOString();
    standalone.agentMessages.set(sessionId, kept);
    const sIdx = standalone.agentSessions.findIndex((s) => s.id === sessionId);
    if (sIdx >= 0) {
      standalone.agentSessions[sIdx] = {
        ...standalone.agentSessions[sIdx],
        messageCount: kept.length,
        updatedAt: now,
        compactedSummary: kept.length === 0 ? '' : standalone.agentSessions[sIdx].compactedSummary,
      };
    }
    emitStandalone('agent:session', { action: 'rewound', sessionId });
    return AgentApi.getSession(sessionId);
  },

  async compactSession(sessionId: string): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>('AgentService.CompactSession', { sessionId }, [sessionId]);
    }
    const detail = await AgentApi.getSession(sessionId);
    const msgs = detail.messages;
    const kept = msgs.slice(-4);
    const summary = `Compacted ${Math.max(0, msgs.length - kept.length)} older messages.`;
    const idx = standalone.agentSessions.findIndex((s) => s.id === sessionId);
    if (idx >= 0) {
      standalone.agentSessions[idx] = {
        ...standalone.agentSessions[idx],
        compactedSummary: summary,
        messageCount: kept.length,
      };
    }
    standalone.agentMessages.set(sessionId, kept);
    return AgentApi.getSession(sessionId);
  },

  async exportSession(sessionId: string, format: 'md' | 'json'): Promise<AgentExportResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentExportResult>('AgentService.ExportSession', { sessionId, format }, [
        sessionId,
        format,
      ]);
    }
    const detail = await AgentApi.getSession(sessionId);
    if (format === 'json') {
      return {
        sessionId,
        format: 'json',
        filename: `routehelm-session-${sessionId}.json`,
        content: scrubStandalone(JSON.stringify(detail, null, 2)),
      };
    }
    const lines = [`# ${detail.session.title}`, '', `- Category: ${detail.session.category}`, ''];
    for (const m of detail.messages) {
      lines.push(`## ${m.role.toUpperCase()}`, '', scrubStandalone(m.plainText), '');
    }
    return {
      sessionId,
      format: 'md',
      filename: `routehelm-session-${sessionId}.md`,
      content: scrubStandalone(lines.join('\n')),
    };
  },

  async markSessionRead(sessionId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('AgentService.MarkSessionRead', { sessionId }, [sessionId]);
      return;
    }
    const s = standalone.agentSessions.find((item) => item.id === sessionId);
    if (s) s.unread = false;
  },

  async unreadCronCount(): Promise<number> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<number>('AgentService.UnreadCronCount', {}, []);
    }
    return standalone.agentSessions.filter((s) => s.category === 'cron_report' && s.unread && !s.archived).length;
  },

  async listPendingHitl(): Promise<AgentHITLState[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<AgentHITLState[] | null>('AgentService.ListPendingHITL', {}, [])) ?? [];
    }
    return Array.from(standalone.agentHitl.values()).filter((h) => h.status === 'pending');
  },

  async sendMessage(input: SendMessageInput): Promise<SendMessageAck> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SendMessageAck>('AgentService.SendMessage', input, [input]);
    }
    const airlock = previewPromptAirlockStandalone(input.prompt.trim(), {
      promoteSuspicious: Boolean(input.sealSuspicious),
    });
    const highHits = airlock.hits.filter((h) => h.confidence === 'high');
    const prompt = scrubStandalone(airlock.hasSecrets ? airlock.displayText : input.prompt.trim());
    const hostIds = Array.from(
      new Set([
        ...(input.hostIds ?? []),
        ...(input.contextRefs ?? []).map((r) => r.hostId).filter((v): v is string => Boolean(v)),
      ]),
    );
    let sessId = input.sessionId ?? '';
    if (!sessId) {
      const created = await AgentApi.createSession({
        title: prompt.slice(0, 42) || 'Agent Session',
        category: input.category ?? (hostIds.length > 1 ? 'multihost' : 'manual'),
        hostIds,
      });
      sessId = created.id;
    }

    if (input.interrupt) {
      for (const [prevRunId, meta] of Array.from(standalone.activeRunMeta.entries())) {
        if (meta.sessionId !== sessId) continue;
        if (meta.timer !== null) clearTimeout(meta.timer);
        standalone.activeRuns.delete(prevRunId);
        standalone.activeRunMeta.delete(prevRunId);
        emitStandalone('agent:stream', {
          sessionId: sessId,
          runId: prevRunId,
          messageId: meta.messageId,
          eventType: 'aborted',
          stopReason: 'aborted',
        });
      }
    }

    const existing = standalone.agentMessages.get(sessId) ?? [];
    const retryTargetIdx = input.retryFromMessageId
      ? existing.findIndex((m) => m.id === input.retryFromMessageId && m.role === 'assistant')
      : -1;
    const uniqueSuffix = Math.random().toString(36).slice(2, 6);
    const userMsg: UIMessage = {
      id: `msg-u-${Date.now().toString(36)}-${uniqueSuffix}`,
      sessionId: sessId,
      seq: existing.length + 1,
      role: 'user',
      parts: [
        {
          type: 'text',
          text: prompt,
          ...(highHits.length > 0 ? { airlockHits: highHits } : {}),
        },
      ],
      plainText: prompt,
      contextRefs: input.contextRefs,
      createdAt: new Date().toISOString(),
    };
    const runId = `run-${Date.now().toString(36)}-${uniqueSuffix}`;
    const assistantId =
      retryTargetIdx >= 0
        ? existing[retryTargetIdx].id
        : `msg-a-${Date.now().toString(36)}-${uniqueSuffix}`;
    const modelId = input.modelId || standalone.settings.agent.routing.primary;
    const providerId = input.providerId || standalone.settings.agent.routing.primary;

    const assistantParts: UIMessagePart[] = [
      {
        type: 'tool-call',
        toolCallId: 'tc-read-1',
        toolName: 'vps.facts.read',
        args: { hostId: hostIds[0] || 'jp-tokyo-01' },
        status: 'ok',
        durationMs: 210,
        readOnly: true,
      },
      {
        type: 'tool-result',
        toolCallId: 'tc-read-1',
        toolName: 'vps.facts.read',
        result: { hostId: hostIds[0] || 'jp-tokyo-01', rttMs: 38, zeroWrite: true },
        durationMs: 210,
        readOnly: true,
      },
    ];

    const lower = prompt.toLowerCase();
    const isSlashInit = lower === '/init' || lower.startsWith('/init ');
    const wantsMutate =
      !isSlashInit &&
      (lower.includes('restart') ||
        lower.includes('sing-box') ||
        lower.includes('canary') ||
        lower.includes('重启') ||
        hostIds.length > 1);

    if (isSlashInit) {
      const initInbox = buildStandaloneSetupInbox();
      assistantParts.length = 0;
      assistantParts.push({
        type: 'tool-result',
        toolCallId: `tc-init-${Date.now().toString(36)}`,
        toolName: 'system_init_check',
        status: 'ok',
        durationMs: 12,
        readOnly: true,
        result: initInbox,
      });
      assistantParts.push({
        type: 'text',
        text: initInbox.llmReady
          ? `已完成只读配置体检（待处理 ${initInbox.pendingCount} 项），可直接点击下方清单卡片在右侧打开专用配置向导。`
          : '尚未配置 AI 模型 API（前置条件）。请先前往「设置 -> AI 助手」配置模型 API Key。',
      });
    } else if (wantsMutate) {
      const targets = hostIds.length > 0 ? hostIds : ['jp-tokyo-01'];
      const matrix: MultiHostHostStatus[] = targets.map((hid) => ({
        hostId: hid,
        hostName: standalone.hosts.find((h) => h.id === hid)?.name ?? hid,
        status: 'pending',
        exitCode: 0,
        durationMs: 0,
      }));
      const approvalId = `hitl-${Date.now().toString(36)}`;
      const kind = targets.length > 1 ? 'workflow_multihost' : 'ssh_exec';
      const cmd = 'systemctl restart sing-box';
      const hitlState: AgentHITLState = {
        approvalId,
        runId,
        sessionId: sessId,
        kind,
        status: 'pending',
        summary: `${kind === 'workflow_multihost' ? 'Multi-host canary' : 'SSH exec'}: ${cmd}`,
        command: cmd,
        hostIds: targets,
        mode: targets.length > 1 ? 'canary' : 'serial',
        failPolicy: 'stop_on_error',
        matrix,
      };
      standalone.agentHitl.set(approvalId, hitlState);
      assistantParts.push({
        type: 'approval-request',
        approvalId,
        approvalKind: kind,
        summary: hitlState.summary,
        risk: 'high',
        approvalStatus: 'pending',
        command: cmd,
        hostIds: targets,
        mode: hitlState.mode,
        failPolicy: hitlState.failPolicy,
        matrix,
      });
    } else {
      assistantParts.push({
        type: 'text',
        text: `Analyzed ${hostIds.length || 1} host context(s) safely in read-only mode.`,
      });
    }

    const assistantMsg: UIMessage = {
      id: assistantId,
      sessionId: sessId,
      seq: retryTargetIdx >= 0 ? existing[retryTargetIdx].seq : existing.length + 2,
      role: 'assistant',
      parts: assistantParts,
      plainText: assistantParts.find((p) => p.type === 'text')?.text ?? 'Awaiting confirmation.',
      providerId,
      modelId,
      latencyMs: 320,
      createdAt: new Date().toISOString(),
    };

    if (retryTargetIdx >= 0) {
      const nextList = [...existing];
      nextList[retryTargetIdx] = assistantMsg;
      standalone.agentMessages.set(sessId, nextList);
    } else {
      standalone.agentMessages.set(sessId, [...existing, userMsg, assistantMsg]);
    }
    const sessObj = standalone.agentSessions.find((s) => s.id === sessId);
    if (sessObj) {
      sessObj.messageCount = (standalone.agentMessages.get(sessId) ?? []).length;
      sessObj.updatedAt = new Date().toISOString();
    }

    standalone.activeRuns.add(runId);
    emitStandalone('agent:stream', {
      sessionId: sessId,
      runId,
      messageId: assistantId,
      eventType: 'start',
      providerId,
      modelId,
    });
    const timer = setTimeout(() => {
      if (!standalone.activeRuns.has(runId)) return;
      standalone.activeRuns.delete(runId);
      standalone.activeRunMeta.delete(runId);
      for (const p of assistantParts) {
        emitStandalone('agent:stream', {
          sessionId: sessId,
          runId,
          messageId: assistantId,
          eventType: 'part',
          part: p,
        });
      }
      emitStandalone('agent:stream', {
        sessionId: sessId,
        runId,
        messageId: assistantId,
        eventType: 'finish',
        providerId,
        modelId,
        latencyMs: 320,
        stopReason: wantsMutate ? 'waiting_hitl' : 'stop',
        truncated: false,
      });
    }, 10);
    standalone.activeRunMeta.set(runId, { sessionId: sessId, messageId: assistantId, timer });

    return { sessionId: sessId, runId, messageId: userMsg.id };
  },

  async stopRun(runId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('AgentService.StopRun', { runId }, [runId]);
      return;
    }
    const meta = standalone.activeRunMeta.get(runId);
    if (meta?.timer !== null && meta?.timer !== undefined) {
      clearTimeout(meta.timer);
    }
    standalone.activeRuns.delete(runId);
    standalone.activeRunMeta.delete(runId);
    if (meta) {
      emitStandalone('agent:stream', {
        sessionId: meta.sessionId,
        runId,
        messageId: meta.messageId,
        eventType: 'aborted',
        stopReason: 'aborted',
      });
    }
  },

  async approveHitl(
    approvalId: string,
    editedCommand = '',
    mode: MultiHostExecMode | '' = '',
    failPolicy: MultiHostFailPolicy | '' = '',
  ): Promise<AgentHITLState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentHITLState>(
        'AgentService.ApproveHITL',
        { approvalId, editedCommand, mode, failPolicy },
        [approvalId, editedCommand, mode, failPolicy],
      );
    }
    const cur = standalone.agentHitl.get(approvalId);
    if (!cur) throw new Error(`HITL approval not found: ${approvalId}`);
    if (editedCommand && !editedCommand.trim()) {
      throw new Error('Command cannot be empty');
    }
    const nextMatrix = (cur.matrix ?? []).map((row, idx) => {
      if (cur.mode === 'canary' && !cur.canaryPending && (cur.matrix?.length ?? 0) > 1) {
        return idx === 0
          ? { ...row, status: 'pass' as const, exitCode: 0, durationMs: 140, logExcerpt: 'sing-box check passed' }
          : { ...row, status: 'waiting_confirm' as const };
      }
      return { ...row, status: 'pass' as const, exitCode: 0, durationMs: 140, logExcerpt: 'ok' };
    });
    const canaryPending =
      cur.mode === 'canary' && !cur.canaryPending && (cur.matrix?.length ?? 0) > 1;
    const next: AgentHITLState = {
      ...cur,
      editedCommand: editedCommand.trim() || cur.editedCommand,
      mode: mode || cur.mode,
      failPolicy: failPolicy || cur.failPolicy,
      status: canaryPending ? 'pending' : 'completed',
      canaryPending,
      matrix: nextMatrix,
    };
    standalone.agentHitl.set(approvalId, next);
    syncStandaloneApprovalPart(cur.sessionId, next);
    emitStandalone('agent:hitl', next);
    return next;
  },

  async rejectHitl(approvalId: string, reason = 'rejected'): Promise<AgentHITLState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentHITLState>('AgentService.RejectHITL', { approvalId, reason }, [
        approvalId,
        reason,
      ]);
    }
    const cur = standalone.agentHitl.get(approvalId);
    if (!cur) throw new Error(`HITL approval not found: ${approvalId}`);
    const next: AgentHITLState = { ...cur, status: 'rejected' };
    standalone.agentHitl.set(approvalId, next);
    syncStandaloneApprovalPart(cur.sessionId, next);
    emitStandalone('agent:hitl', next);
    return next;
  },

  async approveHitlWithScope(
    approvalId: string,
    editedCommand = '',
    grantSessionHost = false,
  ): Promise<AgentHITLState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentHITLState>(
        'AgentService.ApproveHITLWithScope',
        { approvalId, editedCommand, grantSessionHost },
        [approvalId, editedCommand, grantSessionHost],
      );
    }
    const cur = standalone.agentHitl.get(approvalId);
    if (!cur) throw new Error(`HITL approval not found: ${approvalId}`);
    if (editedCommand && !editedCommand.trim()) {
      throw new Error('Command cannot be empty');
    }
    // L2 safeguards can never grant session-scoped bypass even in standalone mode.
    const effectiveGrant = Boolean(
      grantSessionHost && cur.riskTier === 'L1' && cur.canGrantSessionHost,
    );
    const next = await AgentApi.approveHitl(approvalId, editedCommand);
    if (effectiveGrant) {
      LogsApi.publishLocal(
        'agent_audit',
        'info',
        'agent.hitl',
        `Session L1 grant enabled for host=${cur.hostIds?.[0] || 'single'}`,
      );
    }
    return next;
  },

  async approveHitlBatch(
    approvalIds: string[],
    grantSessionHost = false,
  ): Promise<AgentHITLState[]> {
    const ids = approvalIds.map((id) => id.trim()).filter(Boolean);
    if (ids.length === 0) return [];
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<AgentHITLState[] | null>(
          'AgentService.ApproveHITLBatch',
          { approvalIds: ids, grantSessionHost },
          [ids, grantSessionHost],
        )) ?? []
      );
    }
    const results: AgentHITLState[] = [];
    for (const id of ids) {
      const res = await AgentApi.approveHitlWithScope(id, '', grantSessionHost);
      results.push(res);
    }
    return results;
  },

  async rejectHitlBatch(
    approvalIds: string[],
    reason = 'rejected',
  ): Promise<AgentHITLState[]> {
    const ids = approvalIds.map((id) => id.trim()).filter(Boolean);
    if (ids.length === 0) return [];
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<AgentHITLState[] | null>(
          'AgentService.RejectHITLBatch',
          { approvalIds: ids, reason },
          [ids, reason],
        )) ?? []
      );
    }
    const results: AgentHITLState[] = [];
    for (const id of ids) {
      const res = await AgentApi.rejectHitl(id, reason);
      results.push(res);
    }
    return results;
  },

  async retryMultiHost(approvalId: string, hostId: string): Promise<AgentHITLState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentHITLState>(
        'AgentService.RetryMultiHost',
        { approvalId, hostId },
        [approvalId, hostId],
      );
    }
    const cur = standalone.agentHitl.get(approvalId);
    if (!cur) throw new Error(`HITL approval not found: ${approvalId}`);
    const nextMatrix = (cur.matrix ?? []).map((row) =>
      row.hostId === hostId ? { ...row, status: 'pass' as const, exitCode: 0, error: '' } : row,
    );
    const next: AgentHITLState = { ...cur, matrix: nextMatrix };
    standalone.agentHitl.set(approvalId, next);
    syncStandaloneApprovalPart(cur.sessionId, next);
    emitStandalone('agent:hitl', next);
    return next;
  },

  async listPendingSecretPrompts(): Promise<SecretPromptState[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<SecretPromptState[] | null>('AgentService.ListPendingSecretPrompts', {}, [])) ?? []
      );
    }
    return Array.from(standalone.agentSecretPrompts.values()).filter(
      (p) => p.status === 'awaiting_secret_input',
    );
  },

  async resolveSecretInput(
    sessionId: string,
    requestId: string,
    payload: ResolveSecretInputPayload,
  ): Promise<SecretPromptState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SecretPromptState>(
        'AgentService.ResolveSecretInput',
        { sessionId, requestId, payload },
        [sessionId, requestId, payload],
      );
    }
    const cur = standalone.agentSecretPrompts.get(requestId);
    const base: SecretPromptState = cur ?? {
      requestId,
      runId: `run-${Date.now().toString(36)}`,
      sessionId,
      kind: 'generic_secret',
      status: 'awaiting_secret_input',
      label: payload.label || 'Secret',
      vaultPrefix: 'vault://secret/',
      allowExisting: true,
    };

    if (payload.action === 'cancel') {
      const cancelled: SecretPromptState = { ...base, status: 'cancelled' };
      standalone.agentSecretPrompts.set(requestId, cancelled);
      syncStandaloneSecretPromptPart(base.sessionId, cancelled);
      emitStandalone('agent:secret_prompt', cancelled);
      return cancelled;
    }

    let vaultRef = payload.existingRef?.trim() || '';
    let hostId = base.hostId || base.hostDraft?.hostId;

    if (base.kind === 'host_create') {
      const draft = { ...(base.hostDraft ?? {}), ...(payload.hostDraft ?? {}) };
      const res = await HostsApi.create({
        name: draft.name || draft.host || 'New Host',
        host: draft.host || '',
        port: draft.port || 22,
        username: draft.username || 'root',
        authKind: payload.credMode === 'existing' ? undefined : payload.credMode || 'ssh_password',
        secret: payload.credMode === 'existing' ? undefined : payload.secret,
        passphrase: payload.credMode === 'ssh_private_key' ? payload.passphrase : undefined,
        credRef: payload.credMode === 'existing' ? vaultRef : undefined,
        role: draft.role || 'direct',
        tags: draft.tags,
        provider: draft.provider,
        region: draft.region,
        expireDate: draft.expireDate,
        monthlyBwGb: draft.monthlyBwGb,
        networkMode: draft.networkMode,
        portRange: draft.portRange,
        internalIp: draft.internalIp,
        notes: draft.notes,
      });
      vaultRef = res.host.credRef;
      hostId = res.host.id;
    } else if (base.kind === 'host_credential_update' && hostId) {
      const existing = standalone.hosts.find((h) => h.id === hostId);
      if (!existing) throw new Error(`Host not found: ${hostId}`);
      const updated = await HostsApi.update({
        id: existing.id,
        name: existing.name,
        host: existing.host,
        port: existing.port,
        username: existing.username,
        credMode:
          payload.credMode === 'existing'
            ? 'existing'
            : payload.credMode === 'ssh_private_key'
              ? 'ssh_private_key'
              : 'ssh_password',
        secret: payload.secret,
        passphrase: payload.passphrase,
        credRef: vaultRef || undefined,
      });
      vaultRef = updated.credRef;
    } else if (base.kind === 'connector_secret') {
      const cd = base.connectorDraft;
      if (!vaultRef) {
        const meta = await VaultApi.create({
          scope: 'connector',
          label: `${cd?.name || base.label || 'API Connector'} Key`,
          kind: 'api_key',
          secret: payload.secret || '',
        });
        vaultRef = meta.ref;
      }
      if (cd?.name && cd?.baseUrl && cd.allowedHosts?.length) {
        await ConnectorsApi.upsert({
          id: cd.connectorId,
          name: cd.name,
          baseUrl: cd.baseUrl,
          allowedHosts: cd.allowedHosts,
          authType: cd.authType || 'bearer',
          authDescription: cd.authDescription,
          defaultHeaders: cd.defaultHeaders,
          secretMode: 'existing',
          secretRef: vaultRef,
          secretPaths: cd.secretPaths,
          enabled: true,
          notes: cd.notes,
        });
      }
    } else if (!vaultRef) {
      const scope = base.vaultPrefix.replace(/^vault:\/\//, '').replace(/\/$/, '') || 'secret';
      const meta = await VaultApi.create({
        scope,
        label: payload.label || base.label || 'Agent Secret',
        kind: base.kind === 'api_key' ? 'llm_api_key' : base.kind,
        secret: payload.secret || '',
        passphrase: payload.passphrase,
      });
      vaultRef = meta.ref;
    }

    const completed: SecretPromptState = {
      ...base,
      status: 'completed',
      vaultRef,
      hostId,
    };
    standalone.agentSecretPrompts.set(requestId, completed);
    syncStandaloneSecretPromptPart(base.sessionId, completed);
    emitStandalone('agent:secret_prompt', completed);
    return completed;
  },
};

export const FlowApi = {
  async listTemplates(): Promise<FlowTemplateMeta[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<FlowTemplateMeta[] | null>('FlowService.ListTemplates', {}, [])) ?? [];
      return list.map((tpl) => ({
        ...tpl,
        effects: Array.isArray(tpl.effects) ? tpl.effects : [],
      }));
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowListTemplates();
  },

  async checkLocalPreflight(): Promise<LocalPreflightResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<LocalPreflightResult>('FlowService.CheckLocalPreflight', {}, []);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowCheckLocalPreflight();
  },

  async listFlows(): Promise<FlowListItemDTO[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<FlowListItemDTO[] | null>('FlowService.ListFlows', {}, [])) ?? [];
      return list.map(normalizeFlowListItem);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowListFlows().map(normalizeFlowListItem);
  },

  async getFlow(slug: string): Promise<FlowFullDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowFullDTO(
        await callBackend<FlowFullDTO>('FlowService.GetFlow', { slug }, [slug]),
      );
    }
    const rt = await loadStandaloneRuntime();
    return normalizeFlowFullDTO(rt.standaloneFlowGetFlow(slug));
  },

  async createFlow(req: CreateFlowRequest): Promise<FlowFullDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowFullDTO(
        await callBackend<FlowFullDTO>('FlowService.CreateFlow', req, [req]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const created = normalizeFlowFullDTO(rt.standaloneFlowCreateFlow(req));
    emitStandalone('flow:updated', {
      slug: created.detail.summary.slug,
      action: 'created',
      codeDigest: created.detail.summary.codeDigest,
    });
    return created;
  },

  async updateFlowMeta(req: UpdateFlowMetaRequest): Promise<FlowFullDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowFullDTO(
        await callBackend<FlowFullDTO>('FlowService.UpdateFlowMeta', req, [req]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const updated = normalizeFlowFullDTO(rt.standaloneFlowUpdateMeta(req));
    emitStandalone('flow:updated', {
      slug: updated.detail.summary.slug,
      action: 'updated',
      codeDigest: updated.detail.summary.codeDigest,
    });
    return updated;
  },

  async deleteFlow(slug: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('FlowService.DeleteFlow', { slug }, [slug]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneFlowDelete(slug);
    emitStandalone('flow:updated', { slug, action: 'deleted' });
  },

  async readFlowFile(slug: string, relPath: string): Promise<string> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('FlowService.ReadFlowFile', { slug, relPath }, [slug, relPath]);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowReadFile(slug, relPath);
  },

  async writeFlowFile(req: WriteFlowFileRequest): Promise<FlowFullDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowFullDTO(
        await callBackend<FlowFullDTO>('FlowService.WriteFlowFile', req, [req]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const updated = normalizeFlowFullDTO(rt.standaloneFlowWriteFile(req));
    emitStandalone('flow:updated', {
      slug: updated.detail.summary.slug,
      action: 'file_written',
      codeDigest: updated.detail.summary.codeDigest,
    });
    return updated;
  },

  async undoLastAIChange(slug: string): Promise<FlowFullDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowFullDTO(
        await callBackend<FlowFullDTO>('FlowService.UndoLastAIChange', { slug }, [slug]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const restored = normalizeFlowFullDTO(rt.standaloneFlowUndoLastAIChange(slug));
    emitStandalone('flow:updated', {
      slug: restored.detail.summary.slug,
      action: 'undo',
      codeDigest: restored.detail.summary.codeDigest,
    });
    return restored;
  },

  async openFlowDir(slug: string): Promise<string> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('FlowService.OpenFlowDir', { slug }, [slug]);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowOpenDir(slug);
  },

  async importFlowZip(req: ImportFlowZipRequest): Promise<ImportFlowZipResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<ImportFlowZipResult>('FlowService.ImportFlowZip', req, [req]);
      return {
        preview: {
          ...raw.preview,
          declaredEffects: Array.isArray(raw.preview?.declaredEffects)
            ? raw.preview.declaredEffects
            : [],
          files: Array.isArray(raw.preview?.files) ? raw.preview.files : [],
        },
        flow: raw.flow ? normalizeFlowFullDTO(raw.flow) : null,
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneFlowImportZip(req);
    if (res.flow) {
      emitStandalone('flow:updated', {
        slug: res.flow.detail.summary.slug,
        action: 'imported',
        codeDigest: res.flow.detail.summary.codeDigest,
      });
    }
    return res;
  },

  async exportFlowZip(slug: string): Promise<ExportFlowZipResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ExportFlowZipResult>('FlowService.ExportFlowZip', { slug }, [slug]);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowExportZip(slug);
  },

  async updateBinding(binding: FlowBinding): Promise<FlowBinding> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<FlowBinding>('FlowService.UpdateBinding', binding, [binding]);
      return normalizeFlowBinding(res) ?? binding;
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneFlowUpdateBinding(binding);
    emitStandalone('flow:updated', { slug: saved.slug, action: 'binding_updated' });
    return saved;
  },

  async updateSchedule(sched: FlowSchedule): Promise<FlowSchedule> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<FlowSchedule>('FlowService.UpdateSchedule', sched, [sched]);
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneFlowUpdateSchedule(sched);
    emitStandalone('flow:updated', {
      slug: saved.slug,
      action: 'schedule_updated',
      scheduleId: saved.id,
    });
    return saved;
  },

  async deleteSchedule(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('FlowService.DeleteSchedule', { id }, [id]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneFlowDeleteSchedule(id);
    emitStandalone('flow:updated', { action: 'schedule_deleted', scheduleId: id });
  },

  async getTrustDiff(slug: string): Promise<TrustDiffReport> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeTrustDiffReport(
        await callBackend<TrustDiffReport>('FlowService.GetTrustDiff', { slug }, [slug]),
      );
    }
    const rt = await loadStandaloneRuntime();
    return normalizeTrustDiffReport(rt.standaloneFlowGetTrustDiff(slug));
  },

  async trustFlow(slug: string, expectedDigest = ''): Promise<FlowTrust> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<FlowTrust>(
        'FlowService.TrustFlow',
        { slug, expectedDigest },
        [slug, expectedDigest],
      );
    }
    const rt = await loadStandaloneRuntime();
    const tr = rt.standaloneFlowTrust(slug, expectedDigest);
    emitStandalone('flow:updated', { slug, action: 'trusted', codeDigest: tr.codeDigest });
    return tr;
  },

  async setFlowTrustMode(
    slug: string,
    mode: 'digest' | 'agent_managed',
  ): Promise<FlowTrust> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<FlowTrust>(
        'FlowService.SetFlowTrustMode',
        { slug, mode },
        [slug, mode],
      );
    }
    const rt = await loadStandaloneRuntime();
    const tr = rt.standaloneFlowSetTrustMode(slug, mode);
    emitStandalone('flow:updated', {
      slug,
      action: 'trust_mode_updated',
      trustMode: tr.trustMode || mode,
    });
    return tr;
  },

  async runFlow(req: RunFlowRequest): Promise<RunFlowResponse> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeRunFlowResponse(
        await callBackend<RunFlowResponse>('FlowService.RunFlow', req, [req]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const res = normalizeRunFlowResponse(rt.standaloneFlowRun(req));
    if (res.result?.run) {
      emitStandalone('flow:run', {
        eventType: 'flow:run_finished',
        runId: res.result.run.id,
        slug: res.result.run.slug,
        status: res.result.run.status,
        summary: res.result.run.summary,
      });
    }
    return res;
  },

  async resolveFlowChoice(req: ResolveFlowChoiceRequest): Promise<RunFlowResponse> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeRunFlowResponse(
        await callBackend<RunFlowResponse>('FlowService.ResolveFlowChoice', req, [req]),
      );
    }
    const hostId = req.hostId || standalone.hosts[0]?.id || 'jp-tokyo-01';
    const hostName = standalone.hosts.find((h) => h.id === hostId)?.name || hostId;
    const hostIp = standalone.hosts.find((h) => h.id === hostId)?.host || '203.0.113.42';
    const now = new Date().toISOString();
    const resolvedRunId = `${req.runId || 'flr-choice'}-resumed`;
    const slug = req.slug || 'vps-onboarding';
    const choiceStepId = req.stepId || '03-reconcile-singbox';
    const hostFacts = {
      os: 'Debian GNU/Linux 12',
      arch: 'x86_64',
      serviceManager: 'systemd',
      bbrStatus: 'bbr',
      publicIp: hostIp,
    };
    const priorSteps: FlowRunStepRecord[] = [
      {
        runId: req.runId || 'flr-choice',
        slug,
        hostId,
        stepId: '01-inspect',
        stepIndex: 0,
        kind: 'script',
        status: 'succeeded',
        summary: 'Debian 12 | x86_64 | systemd | BBR',
        output: hostFacts,
        durationMs: 240,
        startedAt: now,
        finishedAt: now,
      },
      {
        runId: req.runId || 'flr-choice',
        slug,
        hostId,
        stepId: '02-ip-quality',
        stepIndex: 1,
        kind: 'script',
        status: 'succeeded',
        summary: 'Native ISP | Risk 12/100',
        output: { asn: 'AS20473 Native ISP', fraudScore: 12, riskLevel: 'low' },
        durationMs: 780,
        startedAt: now,
        finishedAt: now,
      },
    ];
    const resolvedSteps: FlowRunStepRecord[] = [
      {
        runId: resolvedRunId,
        slug,
        hostId,
        stepId: choiceStepId,
        stepIndex: 2,
        kind: 'app',
        status: 'succeeded',
        summary:
          req.choice === 'reinstall'
            ? 'Backed up existing config and provisioned VLESS-Reality + AnyTLS'
            : 'Reused existing active sing-box protocol',
        output: {
          reconcileState: req.choice === 'reinstall' ? 'reinstalled_with_backup' : 'reused',
          reusedExisting: req.choice !== 'reinstall',
          version: '1.14.2',
          configPath: '/etc/sing-box/config.json',
          protocolSummary:
            req.choice === 'reinstall'
              ? 'VLESS+Reality (:24443), AnyTLS (:24444)'
              : 'VLESS+Reality (:20443)',
        },
        durationMs: 420,
        startedAt: now,
        finishedAt: now,
      },
    ];
    if (!req.onlyStepId) {
      resolvedSteps.push({
        runId: resolvedRunId,
        slug,
        hostId,
        stepId: '04-speedtest',
        stepIndex: 3,
        kind: 'app',
        status: 'succeeded',
        summary: 'VLESS-Reality 612 Mbps | TTFB 39ms',
        output: {
          recommendedProto: 'vless-reality',
          protocols: [
            {
              protocol: 'vless-reality',
              port: req.choice === 'reinstall' ? 24443 : 20443,
              reachable: true,
              ttfbMs: 39,
              singleMbps: 245,
              multiMbps: 612,
              recommended: true,
            },
          ],
        },
        durationMs: 1280,
        startedAt: now,
        finishedAt: now,
      });
    }
    const res: RunFlowResponse = normalizeRunFlowResponse({
      result: {
        run: {
          id: resolvedRunId,
          slug,
          flowName: '4-Step Host Onboarding',
          triggerSource: 'manual',
          status: 'succeeded',
          codeDigest: 'sha256-runbook',
          hostIds: [hostId],
          summary: `Completed (${req.choice})`,
          startedAt: now,
          finishedAt: now,
          createdAt: now,
        },
        reusedPrior: true,
        hosts: {
          [hostId]: {
            hostId,
            hostName,
            status: 'succeeded',
            priorSteps,
            hostFacts,
            steps: resolvedSteps,
          },
        },
      },
    });
    if (req.sessionId && req.messageId && req.toolCallId) {
      const msgs = standalone.agentMessages.get(req.sessionId);
      if (msgs) {
        const nextMsgs = msgs.map((m) => {
          if (m.id !== req.messageId) return m;
          return {
            ...m,
            parts: m.parts.map((p) =>
              p.type === 'tool-result' && p.toolCallId === req.toolCallId
                ? { ...p, result: res.result, status: 'ok' as const }
                : p,
            ),
          };
        });
        standalone.agentMessages.set(req.sessionId, nextMsgs);
      }
      emitStandalone('agent:stream', {
        sessionId: req.sessionId,
        runId: '',
        messageId: req.messageId,
        eventType: 'part',
        part: {
          type: 'tool-result',
          toolCallId: req.toolCallId,
          toolName: 'flow_run',
          result: res,
          status: 'ok',
        },
      });
    }
    return res;
  },

  async resumeCanary(runId: string, approve: boolean): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('FlowService.ResumeCanary', { runId, approve }, [runId, approve]);
      return;
    }
    emitStandalone('flow:run', {
      eventType: 'flow:run_finished',
      runId,
      status: approve ? 'passed' : 'aborted',
    });
  },

  async cancelRun(runId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('FlowService.CancelRun', { runId }, [runId]);
      return;
    }
    emitStandalone('flow:run', { eventType: 'flow:run_finished', runId, status: 'canceled' });
  },

  async listRuns(slug = '', limit = 30): Promise<FlowRunRecord[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<FlowRunRecord[] | null>('FlowService.ListRuns', { slug, limit }, [
          slug,
          limit,
        ])) ?? [];
      return list.map(normalizeFlowRunRecord);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowListRuns(slug, limit).map(normalizeFlowRunRecord);
  },

  async getRunDetail(runId: string): Promise<FlowRunDetailDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowRunDetail(
        await callBackend<FlowRunDetailDTO>('FlowService.GetRunDetail', { runId }, [runId]),
      );
    }
    const rt = await loadStandaloneRuntime();
    return normalizeFlowRunDetail(rt.standaloneFlowGetRunDetail(runId));
  },

  async listHostRuns(hostId: string, limit = 30): Promise<FlowRunRecord[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<FlowRunRecord[] | null>(
          'FlowService.ListHostRuns',
          { hostId, limit },
          [hostId, limit],
        )) ?? [];
      return list.map(normalizeFlowRunRecord);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowListHostRuns(hostId, limit).map(normalizeFlowRunRecord);
  },
};

export const UpdaterApi = {
  async getStatus(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.GetStatus', {}, []);
    }
    const u = standalone.settings.updater;
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      channel: u.channel,
      checkInterval: u.checkInterval,
      downloadPolicy: u.downloadPolicy,
      proxyMode: u.proxyMode,
      skippedVersion: u.skippedVersion,
      installOnQuit: u.installOnQuit,
    };
    return { ...standalone.updaterStatus };
  },

  async checkNow(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.CheckNow', {}, []);
    }
    const u = standalone.settings.updater;
    const latest = u.channel === 'beta' ? 'v2.2.0-beta.1' : 'v2.1.0';
    const skipped = Boolean(u.skippedVersion && u.skippedVersion === latest);
    const size = 40265318;
    const sameStaged =
      standalone.updaterStatus.verified &&
      standalone.updaterStatus.latestVersion === latest &&
      Boolean(standalone.updaterStatus.stagedPath);
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      currentVersion: '1.0.0',
      latestVersion: latest,
      channel: u.channel,
      checkInterval: u.checkInterval,
      downloadPolicy: u.downloadPolicy,
      proxyMode: u.proxyMode,
      state: sameStaged ? 'staged' : 'available',
      updateAvailable: !skipped,
      skipped,
      skippedVersion: u.skippedVersion,
      changelog: `RouteHelm ${latest} (${u.channel})\n- Resumable updater with Ed25519 + SHA-256 verification\n- Active task protection for SSH, SFTP, Workflow & pending approvals`,
      publishedAt: '2026-11-28T00:00:00Z',
      assetSize: size,
      totalBytes: size,
      downloadedBytes: sameStaged ? size : 0,
      progressPercent: sameStaged ? 100 : 0,
      verified: sameStaged,
      verifyStatus: sameStaged ? 'pass' : '',
      stagedPath: sameStaged ? standalone.updaterStatus.stagedPath : '',
      lastCheckedAt: new Date().toISOString(),
      lastError: '',
      installOnQuit: u.installOnQuit,
    };
    LogsApi.publishLocal(
      'system',
      'info',
      'updater.manifest',
      `latest=${latest} policy=${u.downloadPolicy} channel=${u.channel}`,
    );
    emitStandalone('updater:event', standalone.updaterStatus);
    if (u.downloadPolicy === 'auto-download' && !skipped) {
      return UpdaterApi.startDownload();
    }
    return { ...standalone.updaterStatus };
  },

  async startDownload(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.StartDownload', {}, []);
    }
    const cur = standalone.updaterStatus;
    const latest = cur.latestVersion || (standalone.settings.updater.channel === 'beta' ? 'v2.2.0-beta.1' : 'v2.1.0');
    const size = cur.assetSize || 40265318;
    standalone.updaterStatus = {
      ...cur,
      latestVersion: latest,
      state: 'staged',
      assetSize: size,
      totalBytes: size,
      downloadedBytes: size,
      progressPercent: 100,
      verifyStatus: 'pass',
      verified: true,
      stagedPath: `updates/staging/${latest}/routehelm-windows-amd64.exe`,
      lastError: '',
    };
    LogsApi.publishLocal('system', 'info', 'updater.verify', `SHA-256 + Ed25519 verify PASS for ${latest}`);
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async cancelDownload(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.CancelDownload', {}, []);
    }
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      state: 'available',
      downloadedBytes: 0,
      progressPercent: 0,
      verified: false,
      verifyStatus: '',
      stagedPath: '',
    };
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async skipVersion(version?: string): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.SkipVersion', { version: version ?? '' }, [version ?? '']);
    }
    const ver = version === undefined ? (standalone.updaterStatus.latestVersion || 'v2.1.0') : version;
    standalone.settings.updater.skippedVersion = ver;
    const isSkipped = Boolean(ver && standalone.updaterStatus.latestVersion === ver);
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      skippedVersion: ver,
      skipped: isSkipped,
      updateAvailable: Boolean(standalone.updaterStatus.latestVersion && !isSkipped),
    };
    emitStandalone('settings:updated', standalone.settings);
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async setInstallOnQuit(enabled: boolean): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.SetInstallOnQuit', { enabled }, [enabled]);
    }
    standalone.settings.updater.installOnQuit = enabled;
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      installOnQuit: enabled,
      pendingChoice: enabled ? 'install_on_quit' : '',
    };
    emitStandalone('settings:updated', standalone.settings);
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async checkRestartGuard(): Promise<QuitGuardStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<QuitGuardStatus>('UpdaterService.CheckRestartGuard', {}, []);
    }
    return ShellApi.canQuit();
  },

  async prepareInstall(choice: GuardChoice = ''): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.PrepareInstall', { choice }, [choice]);
    }
    const guard = await ShellApi.canQuit();
    if (!guard.allowed && !choice) {
      standalone.updaterStatus = {
        ...standalone.updaterStatus,
        state: 'waiting_guard',
        guardStatus: guard,
      };
      emitStandalone('updater:event', standalone.updaterStatus);
      const err = new Error('restart blocked by active operations') as Error & { details?: unknown };
      err.details = standalone.updaterStatus;
      throw err;
    }
    if (choice === 'install_on_quit') {
      return UpdaterApi.setInstallOnQuit(true);
    }
    if (choice === 'wait_completion' && !guard.allowed) {
      standalone.updaterStatus = {
        ...standalone.updaterStatus,
        state: 'waiting_guard',
        pendingChoice: 'wait_completion',
        guardStatus: guard,
      };
      emitStandalone('updater:event', standalone.updaterStatus);
      return { ...standalone.updaterStatus };
    }
    const snap = await UpdaterApi.createSnapshot(choice === 'force_snapshot_restart' ? 'pre_upgrade_force' : 'pre_upgrade');
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      state: 'applied',
      activeSnapshotId: snap.id,
      restartPending: true,
      guardStatus: undefined,
    };
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async cancelWait(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.CancelWait', {}, []);
    }
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      state: standalone.updaterStatus.verified ? 'staged' : 'available',
      pendingChoice: '',
    };
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async createSnapshot(reason = 'manual'): Promise<BackupSnapshotInfo> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<BackupSnapshotInfo>('UpdaterService.CreateSnapshot', { reason }, [reason]);
    }
    const id = `${new Date().toISOString().replace(/[-:.]/g, '').slice(0, 15)}Z-${standalone.updaterStatus.currentVersion}-${Math.random().toString(16).slice(2, 10)}`;
    const snap: BackupSnapshotInfo = {
      id,
      createdAt: new Date().toISOString(),
      version: standalone.updaterStatus.currentVersion,
      reason,
      dir: `backups/${id}`,
      settingsSha256: 'sha256-standalone-settings',
      dbSha256: 'sha256-standalone-db',
      files: ['settings.json', 'routehelm.db', 'snapshot.json'],
    };
    standalone.snapshots = [snap, ...standalone.snapshots];
    standalone.updaterStatus = { ...standalone.updaterStatus, activeSnapshotId: id };
    emitStandalone('updater:event', standalone.updaterStatus);
    return snap;
  },

  async listSnapshots(): Promise<BackupSnapshotInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<BackupSnapshotInfo[] | null>('UpdaterService.ListSnapshots', {}, [])) ?? [];
    }
    return standalone.snapshots.map((s) => ({ ...s }));
  },

  async rollbackSnapshot(snapshotId: string): Promise<BackupSnapshotInfo> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<BackupSnapshotInfo>('UpdaterService.RollbackSnapshot', { snapshotId }, [snapshotId]);
    }
    const found = standalone.snapshots.find((s) => s.id === snapshotId) ?? standalone.snapshots[0];
    if (!found) throw new Error(`Snapshot not found: ${snapshotId}`);
    standalone.updaterStatus = { ...standalone.updaterStatus, activeSnapshotId: found.id };
    emitStandalone('updater:event', standalone.updaterStatus);
    return found;
  },
};

export const CLOUDFLARE_PREFILLED_TOKEN_URL =
  'https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=%5B%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%2C%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_scripts%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_routes%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22d1%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22account_settings%22%2C%22type%22%3A%22read%22%7D%5D&accountId=%2A&zoneId=all&name=RouteHelm';

export async function openExternalURL(url: string): Promise<void> {
  const clean = (url || '').trim();
  if (!/^https?:\/\//i.test(clean)) return;
  if (detectRuntimeMode() === 'wails') {
    try {
      const rt = await import('@wailsio/runtime');
      if (rt?.Browser && typeof rt.Browser.OpenURL === 'function') {
        await rt.Browser.OpenURL(clean);
        return;
      }
    } catch {
      // fall through to window.open fallback
    }
  }
  if (typeof window !== 'undefined' && typeof window.open === 'function') {
    window.open(clean, '_blank', 'noopener,noreferrer');
  }
}

export const SubscriptionsApi = {
  async listSources(): Promise<SubscriptionSource[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<SubscriptionSource[] | null>('SubscriptionService.ListSources', {}, [])) ??
        []
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListSources();
  },

  async saveSource(input: SaveSourceInput): Promise<SubscriptionSource> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SubscriptionSource>('SubscriptionService.SaveSource', input, [input]);
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneSaveSource(input);
    emitStandalone('subscription:updated', { entity: 'source', id: saved.id });
    return saved;
  },

  async deleteSource(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('SubscriptionService.DeleteSource', { id }, [id]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneDeleteSource(id);
    emitStandalone('subscription:updated', { entity: 'source', id });
  },

  async syncSource(id: string): Promise<SyncSourceResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SyncSourceResult>('SubscriptionService.SyncSource', { id }, [id]);
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneSyncSource(id);
    emitStandalone('subscription:updated', { entity: 'sync', id });
    return res;
  },

  async listNodes(filter?: SubscriptionNodeFilter): Promise<ProxyNode[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const f = filter ?? {};
      const list =
        (await callBackend<ProxyNode[] | null>('SubscriptionService.ListNodes', f, [f])) ?? [];
      return list.map(normalizeProxyNode);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListNodes(filter);
  },

  async saveNode(node: ProxyNode): Promise<ProxyNode> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeProxyNode(
        await callBackend<ProxyNode>('SubscriptionService.SaveNode', node, [node]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneSaveNode(node);
    emitStandalone('subscription:updated', { entity: 'node', id: saved.id });
    return saved;
  },

  async updateNodeTier(
    id: string,
    tier: NodeTier,
    confirmStrict = false,
  ): Promise<ProxyNode> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeProxyNode(
        await callBackend<ProxyNode>(
          'SubscriptionService.UpdateNodeTier',
          { id, tier, confirmStrict },
          [id, tier, confirmStrict],
        ),
      );
    }
    const rt = await loadStandaloneRuntime();
    const updated = rt.standaloneUpdateNodeTier(id, tier, confirmStrict);
    emitStandalone('subscription:updated', { entity: 'node', id });
    return updated;
  },

  async setHostPrimaryNode(hostId: string, nodeId: string): Promise<ProxyNode[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<ProxyNode[] | null>(
          'SubscriptionService.SetHostPrimaryNode',
          { hostId, nodeId },
          [hostId, nodeId],
        )) ?? [];
      return list.map(normalizeProxyNode);
    }
    const rt = await loadStandaloneRuntime();
    const list = rt.standaloneSetHostPrimaryNode(hostId, nodeId);
    emitStandalone('subscription:updated', { entity: 'node', id: nodeId });
    return list;
  },

  async deleteNode(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('SubscriptionService.DeleteNode', { id }, [id]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneDeleteNode(id);
    emitStandalone('subscription:updated', { entity: 'node', id });
  },

  async importNodesFromText(input: ImportNodesInput): Promise<ImportNodesResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<ImportNodesResult>(
        'SubscriptionService.ImportNodesFromText',
        input,
        [input],
      );
      return {
        ...res,
        nodes: Array.isArray(res.nodes) ? res.nodes.map(normalizeProxyNode) : [],
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneImportNodesFromText(input);
    emitStandalone('subscription:updated', { entity: 'import' });
    return res;
  },

  async listRoutingProfiles(): Promise<RoutingProfile[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<RoutingProfile[] | null>(
          'SubscriptionService.ListRoutingProfiles',
          {},
          [],
        )) ?? [];
      return list.map(normalizeRoutingProfile);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListRoutingProfiles();
  },

  async saveRoutingProfile(profile: RoutingProfile): Promise<RoutingProfile> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeRoutingProfile(
        await callBackend<RoutingProfile>(
          'SubscriptionService.SaveRoutingProfile',
          profile,
          [profile],
        ),
      );
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneSaveRoutingProfile(profile);
    emitStandalone('subscription:updated', { entity: 'routing', id: saved.id });
    return saved;
  },

  async deleteRoutingProfile(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('SubscriptionService.DeleteRoutingProfile', { id }, [id]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneDeleteRoutingProfile(id);
    emitStandalone('subscription:updated', { entity: 'routing', id });
  },

  async listSubscriptionProfiles(): Promise<SubscriptionProfile[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<SubscriptionProfile[] | null>(
          'SubscriptionService.ListSubscriptionProfiles',
          {},
          [],
        )) ?? [];
      return list.map(normalizeSubscriptionProfile);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListSubscriptionProfiles();
  },

  async saveSubscriptionProfile(profile: SubscriptionProfile): Promise<SubscriptionProfile> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeSubscriptionProfile(
        await callBackend<SubscriptionProfile>(
          'SubscriptionService.SaveSubscriptionProfile',
          profile,
          [profile],
        ),
      );
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneSaveSubscriptionProfile(profile);
    emitStandalone('subscription:updated', { entity: 'profile', id: saved.id });
    return saved;
  },

  async deleteSubscriptionProfile(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('SubscriptionService.DeleteSubscriptionProfile', { id }, [id]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneDeleteSubscriptionProfile(id);
    emitStandalone('subscription:updated', { entity: 'profile', id });
  },

  async previewCompile(profileId: string): Promise<CompilePreviewResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeCompilePreview(
        await callBackend<CompilePreviewResult>(
          'SubscriptionService.PreviewCompile',
          { profileId },
          [profileId],
        ),
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standalonePreviewCompile(profileId);
  },

  async publishSubscription(profileId: string): Promise<PublishResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<PublishResult>(
        'SubscriptionService.PublishSubscription',
        { profileId },
        [profileId],
      );
      return {
        ...res,
        profile: normalizeSubscriptionProfile(res.profile),
        ...(res.preview ? { preview: normalizeCompilePreview(res.preview) } : {}),
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standalonePublishSubscription(profileId);
    emitStandalone('subscription:published', { profileId, log: res.log });
    return res;
  },

  async initPublishHost(hostId: string, confirmed = false): Promise<PublishHostProbeResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<PublishHostProbeResult>(
        'SubscriptionService.InitPublishHost',
        { hostId, confirmed },
        [hostId, confirmed],
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneInitPublishHost(hostId, confirmed);
  },

  async rotatePublishToken(profileId: string): Promise<PublishResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<PublishResult>(
        'SubscriptionService.RotatePublishToken',
        { profileId },
        [profileId],
      );
      return {
        ...res,
        profile: normalizeSubscriptionProfile(res.profile),
        ...(res.preview ? { preview: normalizeCompilePreview(res.preview) } : {}),
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneRotatePublishToken(profileId);
    emitStandalone('subscription:published', { profileId, log: res.log });
    return res;
  },

  async revokeSubscription(profileId: string): Promise<PublishResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<PublishResult>(
        'SubscriptionService.RevokeSubscription',
        { profileId },
        [profileId],
      );
      return {
        ...res,
        profile: normalizeSubscriptionProfile(res.profile),
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneRevokeSubscription(profileId);
    emitStandalone('subscription:published', { profileId, log: res.log });
    return res;
  },

  async exportLocalSubscription(profileId: string): Promise<PublishResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<PublishResult>(
        'SubscriptionService.ExportLocalSubscription',
        { profileId },
        [profileId],
      );
      return {
        ...res,
        profile: normalizeSubscriptionProfile(res.profile),
        ...(res.preview ? { preview: normalizeCompilePreview(res.preview) } : {}),
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneExportLocalSubscription(profileId);
    emitStandalone('subscription:published', { profileId, log: res.log });
    return res;
  },

  async revealPublishURL(profileId: string): Promise<RevealedPublishURL> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<RevealedPublishURL>(
        'SubscriptionService.RevealPublishURL',
        { profileId },
        [profileId],
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneRevealPublishURL(profileId);
  },

  async listPublishLogs(profileId = '', limit = 30): Promise<PublishLog[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<PublishLog[] | null>(
          'SubscriptionService.ListPublishLogs',
          { profileId, limit },
          [profileId, limit],
        )) ?? []
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListPublishLogs(profileId, limit);
  },

  async simulateRoute(
    input: SimulateRouteInput,
    draftOverride?: RoutingProfile,
  ): Promise<SimulateRouteResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const payload: SimulateRouteInput = {
        routingProfileId: input.routingProfileId,
        target: input.target,
        ...(input.queryType ? { queryType: input.queryType } : {}),
      };
      return normalizeSimulateRouteResult(
        await callBackend<SimulateRouteResult>(
          'SubscriptionService.SimulateRoute',
          payload,
          [payload],
        ),
      );
    }
    const rt = await import('./subscription-standalone');
    return rt.standaloneSimulateRoute(input, draftOverride);
  },

  async testProfileConnectivity(profileId: string): Promise<ProfileConnectivityResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeProfileConnectivityResult(
        await callBackend<ProfileConnectivityResult>(
          'SubscriptionService.TestProfileConnectivity',
          { profileId },
          [profileId],
        ),
      );
    }
    const rt = await import('./subscription-standalone');
    return rt.standaloneTestProfileConnectivity(profileId);
  },
};

export const ProbeApi = {
  async getMonitorSnapshot(): Promise<MonitorSnapshotDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeMonitorSnapshot(
        await callBackend<MonitorSnapshotDTO>('ProbeService.GetMonitorSnapshot', {}, []),
      );
    }
    const rt = await import('./probe-standalone');
    return rt.standaloneGetMonitorSnapshot();
  },

  async refreshMonitor(): Promise<MonitorSnapshotDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeMonitorSnapshot(
        await callBackend<MonitorSnapshotDTO>('ProbeService.RefreshMonitor', {}, []),
      );
    }
    const rt = await import('./probe-standalone');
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
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneSaveHubConfig(cfg);
    standalone.settings = { ...standalone.settings, probeHub: saved };
    emitStandalone('settings:updated', standalone.settings);
    emitStandalone('probe:telemetry', {
      status: rt.standaloneGetHubStatus(),
      frames: rt.standaloneGetAllTelemetry(),
      eventType: 'status_change',
    });
    return saved;
  },

  async deployCloudflareHub(
    req: DeployCloudflareHubRequest,
  ): Promise<DeployCloudflareHubResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<DeployCloudflareHubResult>(
        'ProbeService.DeployCloudflareHub',
        req,
        [req],
      );
      return {
        ...res,
        ...(res.status ? { status: normalizeProbeHubStatus(res.status) } : {}),
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneDeployCloudflareHub(req);
    emitStandalone('probe:telemetry', {
      status: rt.standaloneGetHubStatus(),
      frames: rt.standaloneGetAllTelemetry(),
      eventType: 'status_change',
    });
    return res;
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
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneDeployCFServerMonitor(req);
    standalone.settings = { ...standalone.settings, probeHub: rt.standaloneGetProbeHubConfig() };
    emitStandalone('settings:updated', standalone.settings);
    emitStandalone('probe:telemetry', {
      status: rt.standaloneGetHubStatus(),
      frames: rt.standaloneGetAllTelemetry(),
      eventType: 'status_change',
    });
    return res;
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
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneConnectCFServerMonitor(req);
    standalone.settings = { ...standalone.settings, probeHub: rt.standaloneGetProbeHubConfig() };
    emitStandalone('settings:updated', standalone.settings);
    emitStandalone('probe:telemetry', {
      status: rt.standaloneGetHubStatus(),
      frames: rt.standaloneGetAllTelemetry(),
      eventType: 'status_change',
    });
    return res;
  },

  async clearDeployCFToken(): Promise<ClearDeployCFTokenResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ClearDeployCFTokenResult>('ProbeService.ClearDeployCFToken', {}, []);
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneClearDeployCFToken();
    standalone.settings = { ...standalone.settings, probeHub: rt.standaloneGetProbeHubConfig() };
    emitStandalone('settings:updated', standalone.settings);
    emitStandalone('probe:telemetry', {
      status: rt.standaloneGetHubStatus(),
      frames: rt.standaloneGetAllTelemetry(),
      eventType: 'status_change',
    });
    return res;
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
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneApplyCFSMTheme(req);
    if (res.defaultSaved) {
      standalone.settings = { ...standalone.settings, probeHub: rt.standaloneGetProbeHubConfig() };
      emitStandalone('settings:updated', standalone.settings);
    }
    return res;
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

export function subscribeEvent<T = unknown>(
  eventName: string,
  cb: (payload: T) => void,
): () => void {
  return LogsApi.subscribe(
    (ev, data) => {
      if (ev === eventName) {
        cb(data as T);
      }
    },
    { events: [eventName] },
  );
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
