import type { LocaleInfo } from '../i18n';
import type { MonitorSnapshotDTO } from '../probe-types';
import type { ProxyRuntimeStatus } from '../proxy-types';
import type { ConnectorEndpoint, Settings, SetupInboxStatus, ThemePreset } from '../settings-schema';

export interface BootstrapCronSession {
  scheduleId: string;
  slug: string;
  name: string;
  cronExpr: string;
  kind: string;
}

export interface ShellBootstrapState {
  settings: Settings;
  effectiveLocale: string;
  catalog: Record<string, string>;
  locales: LocaleInfo[];
  recentLogs: LogEntry[];
  themePresets: ThemePreset[];
  credentials?: CredentialMeta[];
  unreadCronCount?: number;
  cronSessions?: BootstrapCronSession[];
  updaterStatus?: UpdaterStatus | null;
  setupInbox?: SetupInboxStatus | null;
  proxyStatus?: ProxyRuntimeStatus | null;
  monitorSnapshot?: MonitorSnapshotDTO | null;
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
  targetHost?: string;
  targetPort?: number;
  resolvedIp?: string;
  tunBypassVerified?: boolean;
  errorCode?: string;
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
  resetHostKey?: boolean;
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

export interface LogSubscribeOptions {
  /** Optional topic whitelist so subscribers never wake on unrelated high-freq streams (e.g. ssh:data / probe:telemetry). */
  events?: readonly string[];
}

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

export interface PreviewPromptAirlockOptions {
  promoteSuspicious?: boolean;
}
