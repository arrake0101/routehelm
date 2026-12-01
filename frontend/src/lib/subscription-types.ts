// Wave 20 Shared Contract Lock: Nodes & Subscriptions (节点与订阅)
// Aligned 1:1 with Go internal/subscription/** and SubscriptionService RPCs.

export type NodeSourceType = 'self_hosted' | 'subscription' | 'manual';

export type ProxyProtocol =
  | 'vless'
  | 'anytls'
  | 'hysteria2'
  | 'trojan'
  | 'shadowsocks'
  | 'vmess'
  | 'tuic';

export type NodeTier = 'strict' | 'quality' | 'proxy' | 'download' | 'disabled';

/** HARD SECURITY RULE: external subscription sources can NEVER default to 'strict'. */
export type SourceDefaultTier = 'proxy' | 'download';

export type NodeStatus = 'active' | 'degraded' | 'dead' | 'disabled';

export type RoutingSlot = 'strict' | 'quality' | 'proxy' | 'download' | 'direct' | 'block';

export type TargetFormat = 'singbox_mobile' | 'singbox_desktop' | 'clash_mihomo' | 'uri_list';

export type PublishMode = 'sftp_static' | 'local_export';

export type PublishAction = 'publish' | 'rotate' | 'revoke' | 'local_export';

export type PublishStatus = 'succeeded' | 'failed';

export type RoutingRuleMatchType =
  | 'domain'
  | 'domain_suffix'
  | 'domain_keyword'
  | 'ip_cidr'
  | 'geosite'
  | 'geoip'
  | 'process_name';

export type RouteQueryType = 'A' | 'AAAA' | 'HTTPS';

export type RouteTargetKind = 'domain' | 'ipv4' | 'ipv6' | 'process';

export type RouteMatchedLayer = 'L0' | 'L1' | 'L2' | 'FINAL';

export const NODE_SOURCE_TYPES: NodeSourceType[] = ['self_hosted', 'subscription', 'manual'];

export const PROXY_PROTOCOLS: ProxyProtocol[] = [
  'vless',
  'anytls',
  'hysteria2',
  'trojan',
  'shadowsocks',
  'vmess',
  'tuic',
];

export const NODE_TIERS: NodeTier[] = ['strict', 'quality', 'proxy', 'download', 'disabled'];

export const SAFE_SOURCE_DEFAULT_TIERS: SourceDefaultTier[] = ['proxy', 'download'];

export const ROUTING_SLOTS: RoutingSlot[] = [
  'strict',
  'quality',
  'proxy',
  'download',
  'direct',
  'block',
];

export const TARGET_FORMATS: TargetFormat[] = [
  'singbox_mobile',
  'singbox_desktop',
  'clash_mihomo',
  'uri_list',
];

export const DEFAULT_SOURCE_EXCLUDE_REGEX = '剩余流量|到期|官网|重置|套餐|过期';

export const OFFICIAL_ROUTING_PROFILE_ID = 'rp_official_tiered';

export interface SubscriptionSource {
  id: string;
  name: string;
  urlSecretRef: string;
  userAgent: string;
  syncCron?: string;
  filterIncludeRegex?: string;
  filterExcludeRegex?: string;
  namePrefix?: string;
  defaultTier: SourceDefaultTier;
  uploadBytes: number;
  downloadBytes: number;
  totalBytes: number;
  expireAt?: string;
  lastSyncedAt?: string;
  lastError?: string;
  nodeCount?: number;
  createdAt?: string;
  updatedAt?: string;
}

export interface SaveSourceInput {
  id?: string;
  name: string;
  /** Transient plaintext URL on create or URL rotation; stored into Vault as urlSecretRef and never persisted in SQLite. */
  url?: string;
  urlSecretRef?: string;
  userAgent?: string;
  syncCron?: string;
  filterIncludeRegex?: string;
  filterExcludeRegex?: string;
  namePrefix?: string;
  defaultTier: SourceDefaultTier;
}

export interface SyncSourceResult {
  source: SubscriptionSource;
  formatDetected: string;
  addedCount: number;
  updatedCount: number;
  removedCount: number;
  filteredOutCount: number;
  preservedTierCount: number;
  totalNodes: number;
  warnings?: string[];
}

export interface ProxyNode {
  id: string;
  name: string;
  sourceType: NodeSourceType;
  hostId?: string;
  subscriptionId?: string;
  stableFingerprint: string;
  protocol: ProxyProtocol;
  server: string;
  port: number;
  configJson: string;
  secretRef: string;
  detourNodeId?: string;
  tier: NodeTier;
  tierLocked: boolean;
  isPrimary: boolean;
  region?: string;
  tags: string[];
  ipQualitySummary?: string;
  rttMs: number;
  throughputMbps: number;
  status: NodeStatus;
  lastTestedAt?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface SubscriptionNodeFilter {
  sourceTypes?: NodeSourceType[];
  tiers?: NodeTier[];
  regions?: string[];
  protocols?: ProxyProtocol[];
  activeOnly?: boolean;
  primaryPerHostOnly?: boolean;
}

export interface RoutingBaseline {
  blockAAAA: boolean;
  blockHttpsSvcb: boolean;
  mobileMtu: number;
  dnsSplitBySlot: boolean;
}

export interface RoutingRule {
  id: string;
  enabled: boolean;
  matchType: RoutingRuleMatchType;
  values: string[];
  slot: RoutingSlot;
  comment?: string;
}

export interface RuleSetPreset {
  id: string;
  name: string;
  nameEn?: string;
  description?: string;
  descriptionEn?: string;
  enabled: boolean;
  slot: RoutingSlot;
  ruleSetTags: string[];
  ruleSetUrls?: string[];
}

export interface RoutingProfile {
  id: string;
  name: string;
  nameEn?: string;
  isBuiltin: boolean;
  description?: string;
  descriptionEn?: string;
  l0Baseline: RoutingBaseline;
  l1CustomRules: RoutingRule[];
  l2RuleSets: RuleSetPreset[];
  finalSlot: RoutingSlot;
  customTemplatePath?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface SubscriptionProfile {
  id: string;
  name: string;
  targetFormat: TargetFormat;
  routingProfileId: string;
  nodeFilter: SubscriptionNodeFilter;
  strictGuard: boolean;
  publishMode: PublishMode;
  publishHostId?: string;
  publicBaseUrl?: string;
  remoteDir?: string;
  fileSlug: string;
  tokenSecretRef?: string;
  lastPublishedAt?: string;
  lastSha256?: string;
  lastError?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface PublishLog {
  id: string;
  profileId: string;
  action: PublishAction;
  status: PublishStatus;
  nodeCount: number;
  sha256?: string;
  verifyStatus?: string;
  verifyMessage?: string;
  errorText?: string;
  createdAt: string;
}

export interface CompileGateResult {
  name: string;
  passed: boolean;
  message: string;
  severity?: 'error' | 'warn' | 'info';
}

export interface CompilePreviewResult {
  profileId: string;
  targetFormat: TargetFormat;
  ok: boolean;
  strictGuardPassed: boolean;
  validatorMode: 'sing-box' | 'builtin' | string;
  validatorMessage?: string;
  gates: CompileGateResult[];
  nodeCount: number;
  slotCounts: Record<string, number>;
  addedTags?: string[];
  removedTags?: string[];
  sha256: string;
  redactedPreview: string;
  errors?: string[];
  warnings?: string[];
}

export interface PublishResult {
  profile: SubscriptionProfile;
  log: PublishLog;
  preview?: CompilePreviewResult;
  maskedUrl?: string;
  remotePath?: string;
  localPath?: string;
  verifyStatus?: string;
  verifyMessage?: string;
}

export interface PublishHostProbeResult {
  hostId: string;
  detectedServer: 'caddy' | 'nginx' | 'none' | string;
  caddyInstalled: boolean;
  nginxInstalled: boolean;
  recommendedRemoteDir: string;
  ready: boolean;
  installedNow?: boolean;
  requiresConfirm?: boolean;
  summary: string;
  warnings?: string[];
}

export interface RevealedPublishURL {
  subscribeUrl: string;
  singboxImportUrl: string;
  clashImportUrl?: string;
  fileName: string;
  sha256?: string;
}

export interface SimulateRouteInput {
  routingProfileId: string;
  target: string;
  queryType?: RouteQueryType;
}

export interface SimulateRouteResult {
  routingProfileId: string;
  target: string;
  targetKind: RouteTargetKind;
  queryType: RouteQueryType | string;
  matchedLayer: RouteMatchedLayer;
  matchedRule: string;
  matchedRuleId?: string;
  matchedPresetId?: string;
  targetSlot: RoutingSlot;
  dnsRouteNote: string;
  candidateNodeCount: number;
  candidateSample: string[];
}

export interface ImportNodesInput {
  rawText: string;
  defaultTier?: SourceDefaultTier;
  namePrefix?: string;
}

export interface ImportNodesResult {
  formatDetected: string;
  importedCount: number;
  skippedCount: number;
  nodes: ProxyNode[];
  warnings?: string[];
}

/** Normalize Go-serialized ProxyNode so nil slices never arrive as null in UI code. */
export function normalizeProxyNode(raw: ProxyNode): ProxyNode {
  return {
    ...raw,
    tags: Array.isArray(raw.tags) ? raw.tags : [],
    rttMs: typeof raw.rttMs === 'number' ? raw.rttMs : 0,
    throughputMbps: typeof raw.throughputMbps === 'number' ? raw.throughputMbps : 0,
  };
}

/** Normalize Go-serialized RoutingProfile so nil slices/objects never crash UI code. */
export function normalizeRoutingProfile(raw: RoutingProfile): RoutingProfile {
  return {
    ...raw,
    l0Baseline: {
      blockAAAA: Boolean(raw.l0Baseline?.blockAAAA),
      blockHttpsSvcb: Boolean(raw.l0Baseline?.blockHttpsSvcb),
      mobileMtu:
        typeof raw.l0Baseline?.mobileMtu === 'number' && raw.l0Baseline.mobileMtu > 0
          ? raw.l0Baseline.mobileMtu
          : 1400,
      dnsSplitBySlot: raw.l0Baseline?.dnsSplitBySlot !== false,
    },
    l1CustomRules: Array.isArray(raw.l1CustomRules)
      ? raw.l1CustomRules.map((r) => ({
          ...r,
          values: Array.isArray(r.values) ? r.values : [],
        }))
      : [],
    l2RuleSets: Array.isArray(raw.l2RuleSets)
      ? raw.l2RuleSets.map((rs) => ({
          ...rs,
          ruleSetTags: Array.isArray(rs.ruleSetTags) ? rs.ruleSetTags : [],
          ...(rs.ruleSetUrls !== undefined
            ? { ruleSetUrls: Array.isArray(rs.ruleSetUrls) ? rs.ruleSetUrls : [] }
            : {}),
        }))
      : [],
    finalSlot: raw.finalSlot || 'proxy',
  };
}

/** Normalize Go-serialized SubscriptionProfile so nil filter slices never crash UI code. */
export function normalizeSubscriptionProfile(raw: SubscriptionProfile): SubscriptionProfile {
  const f = raw.nodeFilter ?? {};
  return {
    ...raw,
    nodeFilter: {
      ...(Array.isArray(f.sourceTypes) ? { sourceTypes: f.sourceTypes } : {}),
      ...(Array.isArray(f.tiers) ? { tiers: f.tiers } : {}),
      ...(Array.isArray(f.regions) ? { regions: f.regions } : {}),
      ...(Array.isArray(f.protocols) ? { protocols: f.protocols } : {}),
      activeOnly: f.activeOnly !== false,
      primaryPerHostOnly: Boolean(f.primaryPerHostOnly),
    },
    strictGuard: raw.strictGuard !== false,
    publishMode: raw.publishMode || 'sftp_static',
  };
}

/** Normalize Go-serialized CompilePreviewResult so nil slices/maps never crash UI code. */
export function normalizeCompilePreview(raw: CompilePreviewResult): CompilePreviewResult {
  return {
    ...raw,
    gates: Array.isArray(raw.gates) ? raw.gates : [],
    slotCounts: raw.slotCounts && typeof raw.slotCounts === 'object' ? raw.slotCounts : {},
    addedTags: Array.isArray(raw.addedTags) ? raw.addedTags : [],
    removedTags: Array.isArray(raw.removedTags) ? raw.removedTags : [],
    errors: Array.isArray(raw.errors) ? raw.errors : [],
    warnings: Array.isArray(raw.warnings) ? raw.warnings : [],
  };
}

/** Normalize Go-serialized SimulateRouteResult so nil candidateSample never arrives as null. */
export function normalizeSimulateRouteResult(raw: SimulateRouteResult): SimulateRouteResult {
  return {
    ...raw,
    candidateNodeCount: typeof raw.candidateNodeCount === 'number' ? raw.candidateNodeCount : 0,
    candidateSample: Array.isArray(raw.candidateSample) ? raw.candidateSample : [],
  };
}

/** Format traffic bytes in strict ASCII units (B / KB / MB / GB / TB). */
export function formatTrafficBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  return `${val >= 100 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
}
