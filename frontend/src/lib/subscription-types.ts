// Shared Contract Lock: Nodes & Subscriptions (节点与订阅)
// Aligned 1:1 with Go internal/subscription/** and SubscriptionService RPCs.

export type NodeSourceType = 'self_hosted' | 'subscription' | 'manual';

export type ProxyProtocol =
  | 'vless'
  | 'anytls'
  | 'hysteria2'
  | 'trojan'
  | 'shadowsocks'
  | 'vmess'
  | 'tuic'
  | 'http'
  | 'socks';

export type NodeTier = 'strict' | 'quality' | 'proxy' | 'download' | 'disabled';

/** HARD SECURITY RULE: external subscription sources can NEVER default to 'strict'. */
export type SourceDefaultTier = 'proxy' | 'download';

export type NodeStatus = 'active' | 'degraded' | 'dead' | 'disabled';

export type BuiltinRoutingSlot = 'strict' | 'quality' | 'proxy' | 'download' | 'direct' | 'block';

export type RoutingSlot = BuiltinRoutingSlot | (string & {});

export type PolicyGroupRole = 'strict' | 'quality' | 'proxy' | 'download' | 'custom' | 'relay';

export type TargetFormat = 'singbox_mobile' | 'singbox_desktop' | 'clash_mihomo' | 'uri_list';

export type PublishMode = 'cloudflare_worker' | 'sftp_static' | 'local_export';

export type NodeSelectionMode = 'rule' | 'manual';

export type RemoteQuotaHeaderMode = 'auto' | 'tightest' | 'off' | (string & {});

export type PublishAction = 'publish' | 'rotate' | 'revoke' | 'local_export';

export type PublishStatus = 'succeeded' | 'failed';

export type RoutingRuleMatchType =
  | 'domain'
  | 'domain_suffix'
  | 'domain_keyword'
  | 'ip_cidr'
  | 'geosite'
  | 'geoip'
  | 'process_name'
  | 'process_path';

export type RouteQueryType = 'A' | 'AAAA' | 'HTTPS' | 'QUIC';

export type RouteTargetKind = 'domain' | 'ipv4' | 'ipv6' | 'process';

export type RouteMatchedLayer = 'L0' | 'L1' | 'L2' | 'FINAL';

export const DETOUR_RELAY_GROUP_SENTINEL = '__relay_group__';
export const RELAY_SELECTOR_TAG = '中转';
export const GLOBAL_SELECTOR_TAG = '全局';

export const NODE_SOURCE_TYPES: NodeSourceType[] = ['self_hosted', 'subscription', 'manual'];

export const PROXY_PROTOCOLS: ProxyProtocol[] = [
  'vless',
  'anytls',
  'hysteria2',
  'trojan',
  'shadowsocks',
  'vmess',
  'tuic',
  'http',
  'socks',
];

export const NODE_TIERS: NodeTier[] = ['strict', 'quality', 'proxy', 'download', 'disabled'];

export const SAFE_SOURCE_DEFAULT_TIERS: SourceDefaultTier[] = ['proxy', 'download'];

export const ROUTING_SLOTS: BuiltinRoutingSlot[] = [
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

export function isPlaintextResidentialProtocol(proto: string): boolean {
  const p = proto.trim().toLowerCase();
  return p === 'http' || p === 'https' || p === 'socks' || p === 'socks5' || p === 'socks5h';
}

export function normalizeDetourNodeId(raw?: string | null): string {
  const s = (raw ?? '').trim();
  if (!s) return '';
  const low = s.toLowerCase();
  if (low === 'none' || low === '__none__' || low === 'direct' || s === '直连') {
    return '';
  }
  if (
    low === DETOUR_RELAY_GROUP_SENTINEL ||
    low === 'relay_group' ||
    low === 'relay' ||
    low === '__relay__' ||
    s === RELAY_SELECTOR_TAG
  ) {
    return DETOUR_RELAY_GROUP_SENTINEL;
  }
  return s;
}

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
  totalNodeCount?: number;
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
  multiplier?: string;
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
  selectionMode?: NodeSelectionMode;
  sourceTypes?: NodeSourceType[];
  sourceIds?: string[];
  includeNodeIds?: string[];
  excludeNodeIds?: string[];
  includeExternalSubscriptions?: boolean;
  tiers?: NodeTier[];
  regions?: string[];
  protocols?: ProxyProtocol[];
  activeOnly?: boolean;
  primaryPerHostOnly?: boolean;
}

export interface PolicyGroupSpec {
  id: string;
  name: string;
  nameEn?: string;
  description?: string;
  descriptionEn?: string;
  role: PolicyGroupRole;
  defaultNodeId?: string;
  strictNoExternalSub?: boolean;
}

export interface RoutingBaseline {
  blockAAAA: boolean;
  blockHttpsSvcb: boolean;
  mobileMtu: number;
  dnsSplitBySlot: boolean;
  enableFakeIp?: boolean;
  ecsEvaluate?: boolean;
  predefinedNoErrorAaaa?: boolean;
  rejectQuic?: boolean;
  ruleSetBootstrapDirect?: boolean;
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
  excludeRuleSetTags?: string[];
  ruleSetUrls?: string[];
  domains?: string[];
  processNames?: string[];
}

export interface ScenarioPreset {
  id: string;
  name: string;
  nameEn?: string;
  description?: string;
  descriptionEn?: string;
  enabled: boolean;
  slot: RoutingSlot;
  domains?: string[];
  processNames?: string[];
  ipCidrs?: string[];
  ruleSetTags?: string[];
  excludeRuleSetTags?: string[];
  sniffExcludeDomains?: string[];
}

export interface RoutingProfile {
  id: string;
  name: string;
  nameEn?: string;
  isBuiltin: boolean;
  description?: string;
  descriptionEn?: string;
  policyGroups?: PolicyGroupSpec[];
  l0Baseline: RoutingBaseline;
  scenarioPresets?: ScenarioPreset[];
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
  regionAutoGroups?: boolean;
  remoteQuotaHeaderMode?: RemoteQuotaHeaderMode;
  injectRemoteQuotaNodes?: boolean;
  publishMode: PublishMode;
  publishHostId?: string;
  publicBaseUrl?: string;
  remoteDir?: string;
  fileSlug: string;
  cloudflareConnectorId?: string;
  cloudflareWorkerName?: string;
  cloudflareCustomDomain?: string;
  publishVersion?: number;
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
  strictLocked?: boolean;
  validatorMode: 'sing-box' | 'mihomo' | 'builtin' | string;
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
  shadowrocketImportUrl?: string;
  deployMode?: PublishMode | string;
  targetFormat?: TargetFormat | string;
  profileName?: string;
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
  targetGroupName?: string;
  dnsRouteNote: string;
  hopChain?: string[];
  mobileStrippedProcess?: boolean;
  mobileFallbackNote?: string;
  candidateNodeCount: number;
  candidateSample: string[];
}

export interface GroupConnectivityCheck {
  groupId: string;
  groupName: string;
  groupNameEn?: string;
  role: PolicyGroupRole | string;
  selectedNode?: string;
  protocol?: ProxyProtocol | string;
  viaRelayGroup?: boolean;
  relayNode?: string;
  reachable: boolean;
  latencyMs: number;
  endpoint?: string;
  message?: string;
}

export interface ProfileConnectivityResult {
  profileId: string;
  profileName: string;
  targetFormat: TargetFormat | string;
  ok: boolean;
  compileOk: boolean;
  validatorMode: string;
  nodeCount: number;
  reachableGroups: number;
  totalGroups: number;
  durationMs: number;
  summary: string;
  groups: GroupConnectivityCheck[];
  warnings?: string[];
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

export function defaultOfficialPolicyGroups(): PolicyGroupSpec[] {
  return [
    {
      id: 'proxy',
      name: '日常',
      nameEn: 'Daily',
      description: '普通海外网站默认兜底出口',
      descriptionEn: 'Default outbound for general global sites',
      role: 'proxy',
    },
    {
      id: 'strict',
      name: 'Claude',
      nameEn: 'Claude',
      description: '严选独立出口防风控，禁止外部机场订阅混入',
      descriptionEn: 'Dedicated anti-risk exit; external subscriptions blocked',
      role: 'strict',
      strictNoExternalSub: true,
    },
    {
      id: 'quality',
      name: 'AI',
      nameEn: 'AI',
      description: 'ChatGPT / Gemini / Cursor 等主流 AI 平台',
      descriptionEn: 'ChatGPT / Gemini / Cursor & mainstream AI services',
      role: 'quality',
    },
    {
      id: 'download',
      name: '下载',
      nameEn: 'Download',
      description: 'GitHub / Docker / 模型权重与大体积下载',
      descriptionEn: 'GitHub / Docker / model weights & bulk downloads',
      role: 'download',
    },
    {
      id: 'relay',
      name: '中转',
      nameEn: 'Relay',
      description: '为静态住宅与链式节点提供共用加密前置跳板',
      descriptionEn: 'Shared encrypted transit hop for static residential & chained nodes',
      role: 'relay',
    },
  ];
}

export function defaultOfficialScenarioPresets(): ScenarioPreset[] {
  return [
    {
      id: 'sc_remote_desktop',
      name: '远程桌面强制直连 (ToDesk / 向日葵 / RustDesk)',
      nameEn: 'Remote Desktop Direct (ToDesk / Sunlogin / RustDesk)',
      description: '远控域名与桌面主进程强制走本机网卡直连，避免代理中转掉帧（移动端自动剥离进程规则）',
      descriptionEn:
        'Force remote desktop domains and desktop processes direct to avoid relay lag (process rules auto-stripped on mobile)',
      enabled: true,
      slot: 'direct',
      domains: ['todesk.com', 'oray.com', 'oray.net', 'sunlogin.oray.com', 'rustdesk.com'],
      processNames: ['ToDesk.exe', 'ToDesk_Service.exe', 'SunloginClient.exe', 'rustdesk.exe'],
      sniffExcludeDomains: ['todesk.com', 'oray.com', 'oray.net', 'rustdesk.com'],
    },
    {
      id: 'sc_wechat_meeting',
      name: '国内即时通讯与会议直连 (微信 / 腾讯会议 / 飞书)',
      nameEn: 'Domestic IM & Conferencing Direct (WeChat / Tencent Meeting / Feishu)',
      description: '即时通讯、音视频会议与 Apple 推送走直连并开启协议嗅探豁免，防止长连接断流',
      descriptionEn:
        'Direct routing and sniff bypass for WeChat, Tencent Meeting, Feishu, and Apple Push',
      enabled: true,
      slot: 'direct',
      domains: [
        'weixin.qq.com',
        'wechat.com',
        'qpic.cn',
        'wemeet.qq.com',
        'meeting.tencent.com',
        'feishu.cn',
        'larksuite.com',
        'push.apple.com',
      ],
      processNames: ['Weixin.exe', 'WeChat.exe', 'wemeetapp.exe', 'Feishu.exe'],
      sniffExcludeDomains: [
        'weixin.qq.com',
        'wechat.com',
        'wemeet.qq.com',
        'feishu.cn',
        'push.apple.com',
        'telegram.org',
        't.me',
      ],
    },
    {
      id: 'sc_cn_mirrors',
      name: '国内开发镜像源直连 (npmmirror / 清华 TUNA / 中科大)',
      nameEn: 'Domestic Dev Mirrors Direct (npmmirror / TUNA / USTC)',
      description: '国内软件包与容器镜像源走本机直连跑满本地带宽，不消耗海外代理流量',
      descriptionEn: 'Route Mainland China package mirrors direct at full local ISP speed',
      enabled: true,
      slot: 'direct',
      domains: [
        'registry.npmmirror.com',
        'npmmirror.com',
        'mirrors.tuna.tsinghua.edu.cn',
        'mirrors.ustc.edu.cn',
        'mirrors.aliyun.com',
        'rsproxy.cn',
        'pub.flutter-io.cn',
        'storage.flutter-io.cn',
        'goproxy.cn',
      ],
    },
    {
      id: 'sc_claude',
      name: 'Claude 独立防风控通道',
      nameEn: 'Claude Dedicated Anti-Risk Channel',
      description: 'Anthropic / Claude 网页、API 与桌面客户端固定走严选槽位并豁免嗅探',
      descriptionEn: 'Pin Anthropic / Claude web, API, and desktop app to Strict group with sniff bypass',
      enabled: true,
      slot: 'strict',
      domains: ['claude.ai', 'anthropic.com', 'claude.com', 'claudeusercontent.com'],
      processNames: ['claude.exe', 'Claude.exe'],
      ruleSetTags: ['geosite-anthropic'],
      sniffExcludeDomains: ['claude.ai', 'anthropic.com', 'claudeusercontent.com'],
    },
    {
      id: 'sc_ai_split',
      name: '主流 AI 自动剥离模型大文件下载',
      nameEn: 'Mainstream AI with Model Weight Split',
      description:
        'OpenAI / Gemini / Cursor / Grok / HuggingFace 网页走 AI 组，自动排除 *.hf.co 模型权重交由下载组',
      descriptionEn:
        'Route OpenAI, Gemini, Cursor, Grok, and HuggingFace web via AI group while offloading *.hf.co weights to Download',
      enabled: true,
      slot: 'quality',
      domains: [
        'openai.com',
        'chatgpt.com',
        'oaistatic.com',
        'oaiusercontent.com',
        'gemini.google.com',
        'aistudio.google.com',
        'generativelanguage.googleapis.com',
        'cursor.sh',
        'cursor.com',
        'cursorapi.com',
        'perplexity.ai',
        'x.ai',
        'grok.com',
        'huggingface.co',
      ],
      ruleSetTags: ['geosite-openai', 'geosite-google-gemini'],
      excludeRuleSetTags: ['scene-download'],
    },
    {
      id: 'sc_dev_dl',
      name: '代码仓库与大体积下载 (GitHub / Docker / HF 权重 / Steam)',
      nameEn: 'Code Registries & Bulk Downloads (GitHub / Docker / HF Weights / Steam)',
      description:
        'GitHub Release/Objects、Docker/GHCR、PyPI/npm/Crates、*.hf.co 权重与 Steam 下载走下载组',
      descriptionEn:
        'Offload GitHub releases, Docker/GHCR, PyPI, npm, Crates, *.hf.co model weights, and Steam CDN to Download group',
      enabled: true,
      slot: 'download',
      domains: [
        'hf.co',
        'cdn-lfs.huggingface.co',
        'objects.githubusercontent.com',
        'release-assets.githubusercontent.com',
        'ghcr.io',
        'registry-1.docker.io',
        'production.cloudflare.docker.com',
        'files.pythonhosted.org',
        'pypi.org',
        'registry.npmjs.org',
        'static.crates.io',
        'crates.io',
        'steamcontent.com',
        'steampipe.akamaized.net',
      ],
      ruleSetTags: ['geosite-github', 'geosite-docker', 'geosite-python', 'geosite-npm'],
    },
    {
      id: 'sc_cn_base',
      name: '中国大陆域名与 IP 库兜底直连',
      nameEn: 'Mainland China Geosite & GeoIP Direct',
      description: 'geosite-cn 与 geoip-cn 全量大陆站点与 IP 段走本机直连',
      descriptionEn: 'Route Mainland China domains (geosite-cn) and IPs (geoip-cn) direct',
      enabled: true,
      slot: 'direct',
      ruleSetTags: ['geosite-cn', 'geoip-cn'],
    },
  ];
}

/** Normalize Go-serialized ProxyNode so nil slices never arrive as null in UI code. */
export function normalizeProxyNode(raw: ProxyNode): ProxyNode {
  const protoRaw = (raw.protocol || 'vless').toLowerCase();
  const normalizedProto = (
    protoRaw === 'socks5' || protoRaw === 'socks5h'
      ? 'socks'
      : protoRaw === 'https'
        ? 'http'
        : protoRaw === 'hy2'
          ? 'hysteria2'
          : protoRaw === 'ss'
            ? 'shadowsocks'
            : protoRaw
  ) as ProxyProtocol;
  return {
    ...raw,
    protocol: normalizedProto,
    detourNodeId: normalizeDetourNodeId(raw.detourNodeId),
    tags: Array.isArray(raw.tags) ? raw.tags : [],
    rttMs: typeof raw.rttMs === 'number' ? raw.rttMs : 0,
    throughputMbps: typeof raw.throughputMbps === 'number' ? raw.throughputMbps : 0,
  };
}

/** Normalize Go-serialized RoutingProfile so nil slices/objects never crash UI code. */
export function normalizeRoutingProfile(raw: RoutingProfile): RoutingProfile {
  const groups =
    Array.isArray(raw.policyGroups) && raw.policyGroups.length > 0
      ? raw.policyGroups.map((g) => ({
          ...g,
          role: (g.role || 'custom') as PolicyGroupRole,
          defaultNodeId: g.defaultNodeId || '',
          strictNoExternalSub: Boolean(g.strictNoExternalSub),
        }))
      : defaultOfficialPolicyGroups();

  const scenarios =
    Array.isArray(raw.scenarioPresets) && raw.scenarioPresets.length > 0
      ? raw.scenarioPresets.map((s) => ({
          ...s,
          domains: Array.isArray(s.domains) ? s.domains : [],
          processNames: Array.isArray(s.processNames) ? s.processNames : [],
          ipCidrs: Array.isArray(s.ipCidrs) ? s.ipCidrs : [],
          ruleSetTags: Array.isArray(s.ruleSetTags) ? s.ruleSetTags : [],
          excludeRuleSetTags: Array.isArray(s.excludeRuleSetTags) ? s.excludeRuleSetTags : [],
          sniffExcludeDomains: Array.isArray(s.sniffExcludeDomains) ? s.sniffExcludeDomains : [],
        }))
      : defaultOfficialScenarioPresets();

  return {
    ...raw,
    policyGroups: groups,
    l0Baseline: {
      blockAAAA: Boolean(raw.l0Baseline?.blockAAAA),
      blockHttpsSvcb: Boolean(raw.l0Baseline?.blockHttpsSvcb),
      mobileMtu:
        typeof raw.l0Baseline?.mobileMtu === 'number' && raw.l0Baseline.mobileMtu > 0
          ? raw.l0Baseline.mobileMtu
          : 1400,
      dnsSplitBySlot: raw.l0Baseline?.dnsSplitBySlot !== false,
      enableFakeIp: Boolean(raw.l0Baseline?.enableFakeIp),
      ecsEvaluate: Boolean(raw.l0Baseline?.ecsEvaluate),
      predefinedNoErrorAaaa: Boolean(raw.l0Baseline?.predefinedNoErrorAaaa),
      rejectQuic: Boolean(raw.l0Baseline?.rejectQuic),
      ruleSetBootstrapDirect: Boolean(raw.l0Baseline?.ruleSetBootstrapDirect),
    },
    scenarioPresets: scenarios,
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
          ...(rs.excludeRuleSetTags !== undefined
            ? { excludeRuleSetTags: Array.isArray(rs.excludeRuleSetTags) ? rs.excludeRuleSetTags : [] }
            : {}),
          ...(rs.ruleSetUrls !== undefined
            ? { ruleSetUrls: Array.isArray(rs.ruleSetUrls) ? rs.ruleSetUrls : [] }
            : {}),
          ...(rs.domains !== undefined
            ? { domains: Array.isArray(rs.domains) ? rs.domains : [] }
            : {}),
          ...(rs.processNames !== undefined
            ? { processNames: Array.isArray(rs.processNames) ? rs.processNames : [] }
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
      ...(f.selectionMode ? { selectionMode: f.selectionMode } : {}),
      ...(Array.isArray(f.sourceTypes) ? { sourceTypes: f.sourceTypes } : {}),
      ...(Array.isArray(f.sourceIds) ? { sourceIds: f.sourceIds } : {}),
      ...(Array.isArray(f.includeNodeIds) ? { includeNodeIds: f.includeNodeIds } : {}),
      ...(Array.isArray(f.excludeNodeIds) ? { excludeNodeIds: f.excludeNodeIds } : {}),
      ...(f.includeExternalSubscriptions !== undefined
        ? { includeExternalSubscriptions: Boolean(f.includeExternalSubscriptions) }
        : {}),
      ...(Array.isArray(f.tiers) ? { tiers: f.tiers } : {}),
      ...(Array.isArray(f.regions) ? { regions: f.regions } : {}),
      ...(Array.isArray(f.protocols) ? { protocols: f.protocols } : {}),
      activeOnly: f.activeOnly !== false,
      primaryPerHostOnly: Boolean(f.primaryPerHostOnly),
    },
    strictGuard: raw.strictGuard !== false,
    regionAutoGroups: Boolean(raw.regionAutoGroups),
    remoteQuotaHeaderMode: raw.remoteQuotaHeaderMode || 'auto',
    injectRemoteQuotaNodes: Boolean(raw.injectRemoteQuotaNodes),
    publishMode: raw.publishMode || 'sftp_static',
    cloudflareConnectorId: raw.cloudflareConnectorId || 'cloudflare',
    cloudflareWorkerName: raw.cloudflareWorkerName || 'routehelm-sub',
    cloudflareCustomDomain: raw.cloudflareCustomDomain || '',
    publishVersion: typeof raw.publishVersion === 'number' ? raw.publishVersion : 0,
  };
}

export interface NodeAssemblyPreview {
  activePool: ProxyNode[];
  ruleCandidates: ProxyNode[];
  assembled: ProxyNode[];
  excludedIds: Set<string>;
  autoDependencyIds: Set<string>;
  hasExternalSubscription: boolean;
  includedSourceIds: string[];
}

/**
 * Compute assembled nodes for a SubscriptionNodeFilter, mirroring backend rule/manual +
 * external-subscription opt-in + fixed detour dependency protection semantics.
 */
export function computeNodeAssembly(
  allNodes: ProxyNode[],
  filter: SubscriptionNodeFilter,
): NodeAssemblyPreview {
  const activePool =
    filter.activeOnly !== false
      ? allNodes.filter(
          (n) => n.status !== 'dead' && n.status !== 'disabled' && n.tier !== 'disabled',
        )
      : allNodes.slice();

  const excludeSet = new Set(filter.excludeNodeIds ?? []);
  const includeSet = new Set(filter.includeNodeIds ?? []);
  const mode: NodeSelectionMode = filter.selectionMode === 'manual' ? 'manual' : 'rule';

  let ruleCandidates: ProxyNode[] = [];
  let selected: ProxyNode[] = [];

  if (mode === 'manual') {
    ruleCandidates = activePool;
    selected = activePool.filter((n) => includeSet.has(n.id));
  } else {
    let list = activePool.slice();
    const hasExplicitSelection =
      filter.selectionMode === 'rule' ||
      filter.sourceTypes !== undefined ||
      (filter.sourceIds && filter.sourceIds.length > 0) ||
      filter.includeExternalSubscriptions !== undefined;

    if (hasExplicitSelection) {
      const hasExplicitSourceTypes = filter.sourceTypes !== undefined;
      const allowSelfHosted = hasExplicitSourceTypes
        ? filter.sourceTypes!.includes('self_hosted')
        : true;
      const allowManual = hasExplicitSourceTypes
        ? filter.sourceTypes!.includes('manual')
        : true;
      const sourceIdSet = new Set(filter.sourceIds ?? []);
      const allowAllSubscriptions =
        (hasExplicitSourceTypes && filter.sourceTypes!.includes('subscription')) ||
        filter.includeExternalSubscriptions === true;

      list = list.filter((n) => {
        if (n.sourceType === 'self_hosted') return allowSelfHosted;
        if (n.sourceType === 'manual') return allowManual;
        if (n.sourceType === 'subscription') {
          if (sourceIdSet.size > 0) {
            return Boolean(n.subscriptionId && sourceIdSet.has(n.subscriptionId));
          }
          return allowAllSubscriptions;
        }
        return false;
      });
    }

    if (filter.tiers && filter.tiers.length > 0) {
      list = list.filter((n) => filter.tiers!.includes(n.tier));
    }
    if (filter.protocols && filter.protocols.length > 0) {
      list = list.filter((n) => filter.protocols!.includes(n.protocol));
    }
    if (filter.regions && filter.regions.length > 0) {
      list = list.filter((n) => Boolean(n.region && filter.regions!.includes(n.region)));
    }
    if (filter.primaryPerHostOnly) {
      const seenHosts = new Set<string>();
      const primaryByHost = new Map<string, string>();
      for (const n of list) {
        if (n.sourceType === 'self_hosted' && n.hostId && n.isPrimary) {
          primaryByHost.set(n.hostId, n.id);
        }
      }
      list = list.filter((n) => {
        if (n.sourceType !== 'self_hosted' || !n.hostId) return true;
        const preferred = primaryByHost.get(n.hostId);
        if (preferred) return n.id === preferred;
        if (seenHosts.has(n.hostId)) return false;
        seenHosts.add(n.hostId);
        return true;
      });
    }

    ruleCandidates = list;
    selected = list.filter((n) => !excludeSet.has(n.id));

    if (includeSet.size > 0) {
      const selectedIds = new Set(selected.map((n) => n.id));
      for (const n of activePool) {
        if (includeSet.has(n.id) && !selectedIds.has(n.id) && !excludeSet.has(n.id)) {
          selected.push(n);
          selectedIds.add(n.id);
        }
      }
    }
  }

  // Fixed detour auto-dependency protection
  const byId = new Map(allNodes.map((n) => [n.id, n]));
  const assembledIds = new Set(selected.map((n) => n.id));
  const autoDependencyIds = new Set<string>();
  const queue = selected.slice();
  while (queue.length > 0) {
    const cur = queue.shift()!;
    const detour = normalizeDetourNodeId(cur.detourNodeId);
    if (!detour || detour === DETOUR_RELAY_GROUP_SENTINEL) continue;
    if (assembledIds.has(detour)) continue;
    const dep = byId.get(detour);
    if (dep && dep.status !== 'dead' && dep.status !== 'disabled') {
      selected.push(dep);
      assembledIds.add(dep.id);
      autoDependencyIds.add(dep.id);
      queue.push(dep);
    }
  }

  const includedSourceIdSet = new Set<string>();
  let hasExternalSubscription = false;
  for (const n of selected) {
    if (n.sourceType === 'subscription') {
      hasExternalSubscription = true;
      if (n.subscriptionId) includedSourceIdSet.add(n.subscriptionId);
    }
  }

  return {
    activePool,
    ruleCandidates,
    assembled: selected,
    excludedIds: excludeSet,
    autoDependencyIds,
    hasExternalSubscription,
    includedSourceIds: Array.from(includedSourceIdSet),
  };
}

/** Normalize Go-serialized CompilePreviewResult so nil slices/maps never crash UI code. */
export function normalizeCompilePreview(raw: CompilePreviewResult): CompilePreviewResult {
  return {
    ...raw,
    strictLocked: Boolean(raw.strictLocked),
    gates: Array.isArray(raw.gates) ? raw.gates : [],
    slotCounts: raw.slotCounts && typeof raw.slotCounts === 'object' ? raw.slotCounts : {},
    addedTags: Array.isArray(raw.addedTags) ? raw.addedTags : [],
    removedTags: Array.isArray(raw.removedTags) ? raw.removedTags : [],
    errors: Array.isArray(raw.errors) ? raw.errors : [],
    warnings: Array.isArray(raw.warnings) ? raw.warnings : [],
  };
}

/** Normalize Go-serialized SimulateRouteResult so nil slices never arrive as null. */
export function normalizeSimulateRouteResult(raw: SimulateRouteResult): SimulateRouteResult {
  return {
    ...raw,
    hopChain: Array.isArray(raw.hopChain) ? raw.hopChain : [],
    candidateNodeCount: typeof raw.candidateNodeCount === 'number' ? raw.candidateNodeCount : 0,
    candidateSample: Array.isArray(raw.candidateSample) ? raw.candidateSample : [],
  };
}

/** Normalize Go-serialized ProfileConnectivityResult so nil slices never crash UI code. */
export function normalizeProfileConnectivityResult(
  raw: ProfileConnectivityResult,
): ProfileConnectivityResult {
  return {
    ...raw,
    nodeCount: typeof raw.nodeCount === 'number' ? raw.nodeCount : 0,
    reachableGroups: typeof raw.reachableGroups === 'number' ? raw.reachableGroups : 0,
    totalGroups: typeof raw.totalGroups === 'number' ? raw.totalGroups : 0,
    durationMs: typeof raw.durationMs === 'number' ? raw.durationMs : 0,
    groups: Array.isArray(raw.groups)
      ? raw.groups.map((g) => ({
          ...g,
          latencyMs: typeof g.latencyMs === 'number' ? g.latencyMs : 0,
        }))
      : [],
    warnings: Array.isArray(raw.warnings) ? raw.warnings : [],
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
