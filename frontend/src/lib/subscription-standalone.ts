import {
  DEFAULT_SOURCE_EXCLUDE_REGEX,
  DETOUR_RELAY_GROUP_SENTINEL,
  GLOBAL_SELECTOR_TAG,
  OFFICIAL_ROUTING_PROFILE_ID,
  RELAY_SELECTOR_TAG,
  computeNodeAssembly,
  defaultOfficialPolicyGroups,
  defaultOfficialScenarioPresets,
  isPlaintextResidentialProtocol,
  normalizeCompilePreview,
  normalizeDetourNodeId,
  normalizeProfileConnectivityResult,
  normalizeProxyNode,
  normalizeRoutingProfile,
  normalizeSimulateRouteResult,
  normalizeSubscriptionProfile,
  type CompileGateResult,
  type CompilePreviewResult,
  type GroupConnectivityCheck,
  type ImportNodesInput,
  type ImportNodesResult,
  type NodeTier,
  type PolicyGroupSpec,
  type ProfileConnectivityResult,
  type ProxyNode,
  type ProxyProtocol,
  type PublishHostProbeResult,
  type PublishLog,
  type PublishResult,
  type RevealedPublishURL,
  type RouteQueryType,
  type RouteTargetKind,
  type RoutingProfile,
  type RoutingSlot,
  type SaveSourceInput,
  type SimulateRouteInput,
  type SimulateRouteResult,
  type SourceDefaultTier,
  type SubscriptionNodeFilter,
  type SubscriptionProfile,
  type SubscriptionSource,
  type SyncSourceResult,
  type TargetFormat,
} from './subscription-types';

const GIB = 1024 * 1024 * 1024;

interface StandaloneSubscriptionState {
  sources: SubscriptionSource[];
  nodes: ProxyNode[];
  routingProfiles: RoutingProfile[];
  subscriptionProfiles: SubscriptionProfile[];
  publishLogs: PublishLog[];
  publishTokens: Map<string, string>;
}

function deepClone<T>(v: T): T {
  return JSON.parse(JSON.stringify(v)) as T;
}

function pseudoSha256(seed: string): string {
  let h1 = 0x811c9dc5;
  let h2 = 0x9e3779b9;
  for (let i = 0; i < seed.length; i++) {
    const ch = seed.charCodeAt(i);
    h1 = Math.imul(h1 ^ ch, 0x01000193) >>> 0;
    h2 = Math.imul(h2 ^ (ch + i), 0x85ebca6b) >>> 0;
  }
  const part = `${h1.toString(16).padStart(8, '0')}${h2.toString(16).padStart(8, '0')}`;
  return `${part}${part}${part}${part}`.slice(0, 64);
}

function randomTokenHex(len = 32): string {
  const bytes = new Uint8Array(Math.ceil(len / 2));
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i++) {
      bytes[i] = Math.floor(Math.random() * 256);
    }
  }
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0'))
    .join('')
    .slice(0, len);
}

function createOfficialTieredRoutingProfile(): RoutingProfile {
  const groups = defaultOfficialPolicyGroups().map((g) => {
    if (g.role === 'proxy') return { ...g, defaultNodeId: 'node-jp-vless' };
    if (g.role === 'strict') return { ...g, defaultNodeId: 'node-jp-vless' };
    if (g.role === 'quality') return { ...g, defaultNodeId: 'node-us-vless' };
    if (g.role === 'download') return { ...g, defaultNodeId: 'node-sub-hk' };
    if (g.role === 'relay') return { ...g, defaultNodeId: 'node-jp-vless' };
    return g;
  });

  return {
    id: OFFICIAL_ROUTING_PROFILE_ID,
    name: '官方分级推荐方案',
    nameEn: 'Official Tiered Routing',
    isBuiltin: true,
    description:
      '移动端自动锁定 MTU 1400 · Claude 独立防风控 · 主流 AI 自动剥离模型权重 · 远控直连 · 国内直连',
    descriptionEn:
      'Locks mobile MTU 1400 · Claude isolated to Strict · AI weight split · Remote desktop direct · CN Direct',
    policyGroups: groups,
    l0Baseline: {
      blockAAAA: true,
      blockHttpsSvcb: true,
      mobileMtu: 1400,
      dnsSplitBySlot: true,
      enableFakeIp: true,
      ecsEvaluate: true,
      predefinedNoErrorAaaa: true,
      rejectQuic: true,
      ruleSetBootstrapDirect: true,
    },
    scenarioPresets: defaultOfficialScenarioPresets(),
    l1CustomRules: [
      {
        id: 'rule-claude-custom',
        enabled: true,
        matchType: 'domain_suffix',
        values: ['anthropic.com', 'claude.ai'],
        slot: 'strict',
        comment: 'Anthropic / Claude strict isolation',
      },
    ],
    l2RuleSets: [
      {
        id: 'l2-claude-strict',
        name: 'Claude / Anthropic → 严选',
        nameEn: 'Claude / Anthropic -> Strict',
        description: '严格仅使用自建纯净 IP 节点，禁止降级或混入第三方节点',
        descriptionEn: 'Strictly pinned to verified self-hosted clean IPs only',
        enabled: true,
        slot: 'strict',
        ruleSetTags: ['geosite-anthropic'],
      },
      {
        id: 'l2-ai-social-quality',
        name: 'OpenAI / Gemini / Google / X / Telegram → 优质',
        nameEn: 'OpenAI / Gemini / Google / X / Telegram -> Quality',
        description: '主流 AI 服务与高频外网社交走优质稳定线路',
        descriptionEn: 'Primary AI services and social platforms via Quality nodes',
        enabled: true,
        slot: 'quality',
        ruleSetTags: [
          'geosite-openai',
          'geosite-google-gemini',
          'geosite-google',
          'geosite-twitter',
          'geosite-telegram',
        ],
        excludeRuleSetTags: ['scene-download'],
      },
      {
        id: 'l2-dev-download',
        name: 'GitHub / Docker / HF / PyPI / npm → 下载',
        nameEn: 'GitHub / Docker / HF / PyPI / npm -> Download',
        description: '镜像拉取、依赖包与大模型权重分流至大带宽下载组',
        descriptionEn: 'Container images, packages, and weights offloaded to Download nodes',
        enabled: true,
        slot: 'download',
        ruleSetTags: [
          'geosite-github',
          'geosite-docker',
          'geosite-huggingface',
          'geosite-pypi',
          'geosite-npm',
        ],
      },
      {
        id: 'l2-cn-direct',
        name: '中国大陆域名与 IP → 直连',
        nameEn: 'Mainland China Domains & IPs -> Direct',
        description: '国内网站与本地局域网直连不绕路',
        descriptionEn: 'Direct egress for domestic services and LAN subnets',
        enabled: true,
        slot: 'direct',
        ruleSetTags: ['geosite-cn', 'geoip-cn'],
      },
    ],
    finalSlot: 'proxy',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-01T00:00:00Z',
  };
}

function createInitialStandaloneState(): StandaloneSubscriptionState {
  const now = '2026-12-01T02:00:00Z';
  const mobileToken = 'demo9f2a7c4b1e8d6a3c5f0e2d4b8a1c';
  const desktopToken = 'demo4e1c8b7a2f9d3e6a1b5c8f0d2a4e';
  const sources: SubscriptionSource[] = [
    {
      id: 'sub-src-demo-01',
      name: '亚太高速多线订阅',
      urlSecretRef: 'vault://sub/src_demo_01',
      userAgent: 'auto',
      syncCron: '0 */6 * * *',
      filterIncludeRegex: '',
      filterExcludeRegex: DEFAULT_SOURCE_EXCLUDE_REGEX,
      namePrefix: 'EXT-',
      defaultTier: 'proxy',
      uploadBytes: 42 * GIB,
      downloadBytes: 188 * GIB,
      totalBytes: 500 * GIB,
      expireAt: '2027-06-30T00:00:00Z',
      lastSyncedAt: now,
      lastError: '',
      nodeCount: 2,
      totalNodeCount: 16,
      createdAt: now,
      updatedAt: now,
    },
  ];
  const nodes: ProxyNode[] = [
    {
      id: 'node-jp-vless',
      name: 'JP-Tokyo-01 · VLESS Vision',
      sourceType: 'self_hosted',
      hostId: 'jp-tokyo-01',
      stableFingerprint: 'fp-self-jp-tokyo-01-vless-11443',
      protocol: 'vless',
      server: '203.0.113.42',
      port: 11443,
      configJson: JSON.stringify({
        type: 'vless',
        server: '203.0.113.42',
        server_port: 11443,
        flow: 'xtls-rprx-vision',
        tls: { enabled: true, server_name: 'www.apple.com' },
      }),
      secretRef: 'vault://node/jp_tokyo_01_vless',
      tier: 'strict',
      tierLocked: true,
      isPrimary: true,
      region: 'JP',
      tags: ['self-hosted', 'vision'],
      ipQualitySummary: 'Native JP · Risk 18',
      rttMs: 38,
      throughputMbps: 412,
      status: 'active',
      lastTestedAt: now,
      createdAt: now,
      updatedAt: now,
    },
    {
      id: 'node-jp-anytls',
      name: 'JP-Tokyo-01 · AnyTLS',
      sourceType: 'self_hosted',
      hostId: 'jp-tokyo-01',
      stableFingerprint: 'fp-self-jp-tokyo-01-anytls-10443',
      protocol: 'anytls',
      server: '203.0.113.42',
      port: 10443,
      configJson: JSON.stringify({
        type: 'anytls',
        server: '203.0.113.42',
        server_port: 10443,
        tls: { enabled: true, server_name: 'www.apple.com' },
      }),
      secretRef: 'vault://node/jp_tokyo_01_anytls',
      tier: 'strict',
      tierLocked: true,
      isPrimary: false,
      region: 'JP',
      tags: ['self-hosted', 'backup'],
      ipQualitySummary: 'Native JP · Risk 18',
      rttMs: 42,
      throughputMbps: 340,
      status: 'active',
      lastTestedAt: now,
      createdAt: now,
      updatedAt: now,
    },
    {
      id: 'node-us-vless',
      name: 'US-LAX-03 · VLESS Vision',
      sourceType: 'self_hosted',
      hostId: 'us-lax-03',
      stableFingerprint: 'fp-self-us-lax-03-vless-11443',
      protocol: 'vless',
      server: '192.0.2.88',
      port: 11443,
      configJson: JSON.stringify({
        type: 'vless',
        server: '192.0.2.88',
        server_port: 11443,
        flow: 'xtls-rprx-vision',
      }),
      secretRef: 'vault://node/us_lax_03_vless',
      tier: 'quality',
      tierLocked: false,
      isPrimary: true,
      region: 'US',
      tags: ['self-hosted', 'landing'],
      ipQualitySummary: 'Native US · Risk 12',
      rttMs: 142,
      throughputMbps: 265,
      status: 'active',
      lastTestedAt: now,
      createdAt: now,
      updatedAt: now,
    },
    {
      id: 'node-sub-sg',
      name: 'EXT-SG-Edge-01',
      sourceType: 'subscription',
      subscriptionId: 'sub-src-demo-01',
      stableFingerprint: 'fp-sub-sg-edge-01-hy2-443',
      protocol: 'hysteria2',
      server: 'sg-edge.example.net',
      port: 443,
      configJson: JSON.stringify({
        type: 'hysteria2',
        server: 'sg-edge.example.net',
        server_port: 443,
      }),
      secretRef: 'vault://node/sub_sg_edge_01',
      tier: 'proxy',
      tierLocked: false,
      isPrimary: false,
      region: 'SG',
      multiplier: '1.5x',
      tags: ['ext', 'hy2'],
      rttMs: 68,
      throughputMbps: 520,
      status: 'active',
      lastTestedAt: now,
      createdAt: now,
      updatedAt: now,
    },
    {
      id: 'node-sub-hk',
      name: 'EXT-HK-Download-02',
      sourceType: 'subscription',
      subscriptionId: 'sub-src-demo-01',
      stableFingerprint: 'fp-sub-hk-dl-02-trojan-443',
      protocol: 'trojan',
      server: 'hk-dl.example.net',
      port: 443,
      configJson: JSON.stringify({
        type: 'trojan',
        server: 'hk-dl.example.net',
        server_port: 443,
      }),
      secretRef: 'vault://node/sub_hk_dl_02',
      tier: 'download',
      tierLocked: false,
      isPrimary: false,
      region: 'HK',
      tags: ['ext', 'bulk'],
      rttMs: 31,
      throughputMbps: 890,
      status: 'active',
      lastTestedAt: now,
      createdAt: now,
      updatedAt: now,
    },
  ];
  const initSha = pseudoSha256('sp-mobile-main-initial');
  const subscriptionProfiles: SubscriptionProfile[] = [
    {
      id: 'sp-mobile-main',
      name: '手机主力',
      targetFormat: 'singbox_mobile',
      routingProfileId: OFFICIAL_ROUTING_PROFILE_ID,
      nodeFilter: {
        selectionMode: 'rule',
        sourceTypes: ['self_hosted', 'manual'],
        sourceIds: [],
        excludeNodeIds: [],
        includeExternalSubscriptions: false,
        activeOnly: true,
        primaryPerHostOnly: true,
      },
      strictGuard: true,
      publishMode: 'sftp_static',
      publishHostId: 'jp-tokyo-01',
      publicBaseUrl: 'https://sub.example.com',
      remoteDir: '/var/www/routehelm-sub',
      fileSlug: 'mobile-main',
      cloudflareConnectorId: 'cloudflare',
      cloudflareWorkerName: 'routehelm-sub',
      publishVersion: 1,
      tokenSecretRef: 'vault://sub_publish/sp_mobile_main',
      lastPublishedAt: now,
      lastSha256: initSha,
      createdAt: now,
      updatedAt: now,
    },
    {
      id: 'sp-desktop-win',
      name: 'Windows 桌面',
      targetFormat: 'singbox_desktop',
      routingProfileId: OFFICIAL_ROUTING_PROFILE_ID,
      nodeFilter: {
        activeOnly: true,
        primaryPerHostOnly: false,
      },
      strictGuard: true,
      publishMode: 'sftp_static',
      publishHostId: 'jp-tokyo-01',
      publicBaseUrl: 'https://sub.example.com',
      remoteDir: '/var/www/routehelm-sub',
      fileSlug: 'win-desktop',
      tokenSecretRef: 'vault://sub_publish/sp_desktop_win',
      createdAt: now,
      updatedAt: now,
    },
  ];
  const publishLogs: PublishLog[] = [
    {
      id: 'plog-init-01',
      profileId: 'sp-mobile-main',
      action: 'publish',
      status: 'succeeded',
      nodeCount: 4,
      sha256: initSha,
      verifyStatus: 'pass',
      verifyMessage: 'HTTP 200 OK · SHA-256 verified',
      createdAt: now,
    },
  ];
  const publishTokens = new Map<string, string>([
    ['sp-mobile-main', mobileToken],
    ['sp-desktop-win', desktopToken],
  ]);
  return {
    sources,
    nodes,
    routingProfiles: [createOfficialTieredRoutingProfile()],
    subscriptionProfiles,
    publishLogs,
    publishTokens,
  };
}

let state: StandaloneSubscriptionState | null = null;

function getState(): StandaloneSubscriptionState {
  if (!state) {
    state = createInitialStandaloneState();
  }
  return state;
}

export function resetStandaloneSubscriptionState(): void {
  state = createInitialStandaloneState();
}

function recalcSourceCounts(st: StandaloneSubscriptionState): void {
  for (const src of st.sources) {
    src.nodeCount = st.nodes.filter((n) => n.subscriptionId === src.id).length;
  }
}

export function standaloneListSources(): SubscriptionSource[] {
  const st = getState();
  recalcSourceCounts(st);
  return deepClone(st.sources);
}

export function standaloneSaveSource(input: SaveSourceInput): SubscriptionSource {
  const st = getState();
  const name = input.name.trim();
  if (!name) throw new Error('source name is required');
  if (input.defaultTier !== 'proxy' && input.defaultTier !== 'download') {
    throw new Error(
      'external subscription defaultTier must be proxy or download (strict is forbidden)',
    );
  }
  const now = new Date().toISOString();
  const existing = input.id ? st.sources.find((s) => s.id === input.id) : undefined;
  if (existing) {
    existing.name = name;
    if (input.url && input.url.trim()) {
      existing.urlSecretRef = existing.urlSecretRef || `vault://sub/${existing.id}`;
    }
    existing.userAgent = input.userAgent?.trim() || existing.userAgent || 'auto';
    existing.syncCron = input.syncCron?.trim() ?? existing.syncCron ?? '';
    existing.filterIncludeRegex = input.filterIncludeRegex ?? existing.filterIncludeRegex ?? '';
    existing.filterExcludeRegex = input.filterExcludeRegex ?? existing.filterExcludeRegex ?? '';
    existing.namePrefix = input.namePrefix ?? existing.namePrefix ?? '';
    existing.defaultTier = input.defaultTier;
    existing.updatedAt = now;
    recalcSourceCounts(st);
    return deepClone(existing);
  }
  if (!input.url?.trim() && !input.urlSecretRef?.trim()) {
    throw new Error('subscription URL is required');
  }
  const id = `sub-src-${Date.now().toString(36)}-${Math.random().toString(16).slice(2, 6)}`;
  const created: SubscriptionSource = {
    id,
    name,
    urlSecretRef: input.urlSecretRef?.trim() || `vault://sub/${id.replace(/[^a-z0-9_]/gi, '_')}`,
    userAgent: input.userAgent?.trim() || 'auto',
    syncCron: input.syncCron?.trim() || '',
    filterIncludeRegex: input.filterIncludeRegex || '',
    filterExcludeRegex: input.filterExcludeRegex ?? DEFAULT_SOURCE_EXCLUDE_REGEX,
    namePrefix: input.namePrefix || '',
    defaultTier: input.defaultTier,
    uploadBytes: 0,
    downloadBytes: 0,
    totalBytes: 0,
    nodeCount: 0,
    createdAt: now,
    updatedAt: now,
  };
  st.sources.push(created);
  return deepClone(created);
}

export function standaloneDeleteSource(id: string): void {
  const st = getState();
  const idx = st.sources.findIndex((s) => s.id === id);
  if (idx < 0) throw new Error(`Subscription source not found: ${id}`);
  st.sources.splice(idx, 1);
  st.nodes = st.nodes.filter((n) => n.subscriptionId !== id);
}

export function standaloneSyncSource(id: string): SyncSourceResult {
  const st = getState();
  const src = st.sources.find((s) => s.id === id);
  if (!src) throw new Error(`Subscription source not found: ${id}`);
  const now = new Date().toISOString();
  const prefix = src.namePrefix || '';
  const sampleFp = `fp-sync-${src.id}-tw-01`;
  let addedCount = 0;
  let updatedCount = 0;
  let preservedTierCount = 0;
  const existingNodes = st.nodes.filter((n) => n.subscriptionId === src.id);
  for (const n of existingNodes) {
    if (n.tierLocked || n.tier !== src.defaultTier) {
      preservedTierCount += 1;
    }
    n.updatedAt = now;
    updatedCount += 1;
  }
  if (!st.nodes.some((n) => n.stableFingerprint === sampleFp)) {
    st.nodes.push({
      id: `node-sync-${Date.now().toString(36)}`,
      name: `${prefix}TW-Edge-03`,
      sourceType: 'subscription',
      subscriptionId: src.id,
      stableFingerprint: sampleFp,
      protocol: 'vless',
      server: 'tw-edge.example.net',
      port: 443,
      configJson: JSON.stringify({ type: 'vless', server: 'tw-edge.example.net', server_port: 443 }),
      secretRef: `vault://node/sync_${src.id}_tw03`,
      tier: src.defaultTier,
      tierLocked: false,
      isPrimary: false,
      region: 'TW',
      tags: ['synced'],
      rttMs: 49,
      throughputMbps: 310,
      status: 'active',
      lastTestedAt: now,
      createdAt: now,
      updatedAt: now,
    });
    addedCount += 1;
  }
  src.lastSyncedAt = now;
  src.lastError = '';
  src.updatedAt = now;
  if (src.totalBytes === 0) {
    src.uploadBytes = 18 * GIB;
    src.downloadBytes = 74 * GIB;
    src.totalBytes = 300 * GIB;
    src.expireAt = '2027-09-01T00:00:00Z';
  }
  recalcSourceCounts(st);
  return {
    source: deepClone(src),
    formatDetected: 'clash_yaml',
    addedCount,
    updatedCount,
    removedCount: 0,
    filteredOutCount: 2,
    preservedTierCount,
    totalNodes: src.nodeCount ?? 0,
    warnings: [],
  };
}

export function standaloneListNodes(filter?: SubscriptionNodeFilter): ProxyNode[] {
  const st = getState();
  const list = filter ? computeNodeAssembly(st.nodes, filter).assembled : st.nodes.slice();
  return deepClone(list).map(normalizeProxyNode);
}

export function standaloneSaveNode(node: ProxyNode): ProxyNode {
  const st = getState();
  const now = new Date().toISOString();
  const next = normalizeProxyNode({ ...node, updatedAt: now });
  if (
    isPlaintextResidentialProtocol(next.protocol) &&
    next.status !== 'disabled' &&
    next.tier !== 'disabled' &&
    !next.detourNodeId
  ) {
    throw new Error(
      'plaintext residential proxy node requires a detour relay (follow Relay group or choose an encrypted transit node)',
    );
  }
  const idx = st.nodes.findIndex((n) => n.id === next.id);
  if (idx >= 0) {
    st.nodes[idx] = next;
  } else {
    next.id = next.id || `node-${Date.now().toString(36)}`;
    next.createdAt = now;
    st.nodes.push(next);
  }
  return deepClone(next);
}

export function standaloneUpdateNodeTier(
  id: string,
  tier: NodeTier,
  confirmStrict: boolean,
): ProxyNode {
  const st = getState();
  const node = st.nodes.find((n) => n.id === id);
  if (!node) throw new Error(`Proxy node not found: ${id}`);
  if (tier === 'strict' && !confirmStrict) {
    throw new Error('Explicit confirmation (confirmStrict=true) is required to assign strict tier');
  }
  node.tier = tier;
  node.tierLocked = true;
  if (tier === 'disabled') {
    node.status = 'disabled';
  } else if (node.status === 'disabled') {
    node.status = 'active';
  }
  node.updatedAt = new Date().toISOString();
  return deepClone(normalizeProxyNode(node));
}

export function standaloneSetHostPrimaryNode(hostId: string, nodeId: string): ProxyNode[] {
  const st = getState();
  const target = st.nodes.find((n) => n.id === nodeId);
  if (!target) throw new Error(`Proxy node not found: ${nodeId}`);
  const effectiveHostId = hostId || target.hostId || '';
  const now = new Date().toISOString();
  for (const n of st.nodes) {
    if (n.hostId && n.hostId === effectiveHostId) {
      n.isPrimary = n.id === nodeId;
      n.updatedAt = now;
    }
  }
  return standaloneListNodes();
}

export function standaloneDeleteNode(id: string): void {
  const st = getState();
  const idx = st.nodes.findIndex((n) => n.id === id);
  if (idx < 0) throw new Error(`Proxy node not found: ${id}`);
  st.nodes.splice(idx, 1);
  // Clear detour references pointing to deleted node (for residential nodes, fall back to __relay_group__)
  for (const n of st.nodes) {
    if (n.detourNodeId === id) {
      n.detourNodeId = isPlaintextResidentialProtocol(n.protocol)
        ? DETOUR_RELAY_GROUP_SENTINEL
        : '';
    }
  }
  recalcSourceCounts(st);
}

function parseSingleUriLine(
  line: string,
  defaultTier: SourceDefaultTier,
  prefix: string,
): ProxyNode | null {
  const trimmed = line.trim();
  if (!trimmed || trimmed.startsWith('#')) return null;
  const schemeMatch = trimmed.match(/^([a-z0-9+.-]+):\/\//i);
  if (!schemeMatch) return null;
  const rawScheme = schemeMatch[1].toLowerCase();
  const protocolMap: Record<string, ProxyProtocol> = {
    vless: 'vless',
    anytls: 'anytls',
    hysteria2: 'hysteria2',
    hy2: 'hysteria2',
    trojan: 'trojan',
    ss: 'shadowsocks',
    shadowsocks: 'shadowsocks',
    vmess: 'vmess',
    tuic: 'tuic',
    http: 'http',
    https: 'http',
    socks: 'socks',
    socks5: 'socks',
    socks5h: 'socks',
  };
  const protocol = protocolMap[rawScheme];
  if (!protocol) return null;

  let server = 'imported.example.net';
  let port = protocol === 'http' ? 8080 : protocol === 'socks' ? 1080 : 443;
  let name = '';
  try {
    const normalizedUrl = trimmed
      .replace(/^hy2:\/\//i, 'http://')
      .replace(/^(vless|anytls|hysteria2|trojan|ss|shadowsocks|vmess|tuic|socks5h?):\/\//i, 'http://');
    const u = new URL(normalizedUrl);
    if (u.hostname) server = u.hostname;
    if (u.port) port = Number(u.port) || port;
    if (u.hash) name = decodeURIComponent(u.hash.slice(1)).trim();
  } catch {
    const hashIdx = trimmed.indexOf('#');
    if (hashIdx >= 0) {
      try {
        name = decodeURIComponent(trimmed.slice(hashIdx + 1)).trim();
      } catch {
        name = trimmed.slice(hashIdx + 1).trim();
      }
    }
  }
  const now = new Date().toISOString();
  const id = `node-man-${Date.now().toString(36)}-${Math.random().toString(16).slice(2, 6)}`;
  const protoLabel = protocol === 'socks' ? 'SOCKS5' : protocol.toUpperCase();
  const finalName = `${prefix}${name || `${protoLabel}-${server}:${port}`}`;
  const isResidential = isPlaintextResidentialProtocol(protocol);
  return {
    id,
    name: finalName,
    sourceType: 'manual',
    stableFingerprint: `fp-man-${pseudoSha256(`${protocol}:${server}:${port}:${finalName}`).slice(0, 16)}`,
    protocol,
    server,
    port,
    // Credentials strictly sealed in Vault; zero plaintext username/password in configJson
    configJson: JSON.stringify({ type: protocol, server, server_port: port }),
    secretRef: `vault://node/${id.replace(/[^a-z0-9_]/gi, '_')}`,
    ...(isResidential ? { detourNodeId: DETOUR_RELAY_GROUP_SENTINEL } : {}),
    tier: defaultTier,
    tierLocked: false,
    isPrimary: false,
    region: '',
    tags: isResidential ? ['manual', 'residential'] : ['manual'],
    rttMs: 0,
    throughputMbps: 0,
    status: 'active',
    createdAt: now,
    updatedAt: now,
  };
}

export function standaloneImportNodesFromText(input: ImportNodesInput): ImportNodesResult {
  const st = getState();
  const tier: SourceDefaultTier = input.defaultTier === 'download' ? 'download' : 'proxy';
  const prefix = input.namePrefix || '';
  const raw = input.rawText.trim();
  if (!raw) throw new Error('paste at least one URI or config snippet');
  const lines = raw
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);
  const imported: ProxyNode[] = [];
  let skippedCount = 0;
  for (const line of lines) {
    const parsed = parseSingleUriLine(line, tier, prefix);
    if (parsed) {
      st.nodes.push(parsed);
      imported.push(parsed);
    } else {
      skippedCount += 1;
    }
  }
  if (imported.length === 0) {
    throw new Error(
      'no supported proxy URIs found (vless, anytls, hysteria2, trojan, ss, vmess, tuic, http, socks5)',
    );
  }
  return {
    formatDetected: 'uri_list',
    importedCount: imported.length,
    skippedCount,
    nodes: deepClone(imported),
    warnings: [],
  };
}

export function standaloneListRoutingProfiles(): RoutingProfile[] {
  return deepClone(getState().routingProfiles).map(normalizeRoutingProfile);
}

export function standaloneSaveRoutingProfile(profile: RoutingProfile): RoutingProfile {
  const st = getState();
  if (!profile.name.trim()) throw new Error('routing profile name is required');
  const now = new Date().toISOString();
  const normalized = normalizeRoutingProfile({
    ...profile,
    id: profile.id || `rp-${Date.now().toString(36)}`,
    updatedAt: now,
    createdAt: profile.createdAt || now,
  });
  const idx = st.routingProfiles.findIndex((p) => p.id === normalized.id);
  if (idx >= 0) {
    st.routingProfiles[idx] = normalized;
  } else {
    st.routingProfiles.push(normalized);
  }
  return deepClone(normalized);
}

export function standaloneDeleteRoutingProfile(id: string): void {
  const st = getState();
  const target = st.routingProfiles.find((p) => p.id === id);
  if (!target) throw new Error(`Routing profile not found: ${id}`);
  if (target.isBuiltin) throw new Error('Built-in routing profile cannot be deleted');
  st.routingProfiles = st.routingProfiles.filter((p) => p.id !== id);
  for (const sp of st.subscriptionProfiles) {
    if (sp.routingProfileId === id) {
      sp.routingProfileId = OFFICIAL_ROUTING_PROFILE_ID;
    }
  }
}

export function standaloneListSubscriptionProfiles(): SubscriptionProfile[] {
  return deepClone(getState().subscriptionProfiles).map(normalizeSubscriptionProfile);
}

export function standaloneSaveSubscriptionProfile(
  profile: SubscriptionProfile,
): SubscriptionProfile {
  const st = getState();
  if (!profile.name.trim()) throw new Error('subscription profile name is required');
  const slug = (profile.fileSlug || 'sub')
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/\.{2,}/g, '.');
  if (!slug || slug.includes('/') || slug.includes('\\')) {
    throw new Error('invalid fileSlug');
  }
  const now = new Date().toISOString();
  const id = profile.id || `sp-${Date.now().toString(36)}`;
  const normalized = normalizeSubscriptionProfile({
    ...profile,
    id,
    fileSlug: slug,
    tokenSecretRef:
      profile.tokenSecretRef || `vault://sub_publish/${id.replace(/[^a-z0-9_]/gi, '_')}`,
    updatedAt: now,
    createdAt: profile.createdAt || now,
  });
  if (!st.publishTokens.has(id)) {
    st.publishTokens.set(id, randomTokenHex(32));
  }
  const idx = st.subscriptionProfiles.findIndex((p) => p.id === id);
  if (idx >= 0) {
    st.subscriptionProfiles[idx] = normalized;
  } else {
    st.subscriptionProfiles.push(normalized);
  }
  return deepClone(normalized);
}

export function standaloneDeleteSubscriptionProfile(id: string): void {
  const st = getState();
  st.subscriptionProfiles = st.subscriptionProfiles.filter((p) => p.id !== id);
  st.publishTokens.delete(id);
}

function selectRelayCandidates(nodes: ProxyNode[]): ProxyNode[] {
  return nodes.filter(
    (n) =>
      n.status !== 'dead' &&
      n.status !== 'disabled' &&
      n.tier !== 'disabled' &&
      !isPlaintextResidentialProtocol(n.protocol) &&
      !normalizeDetourNodeId(n.detourNodeId),
  );
}

function resolveDetourTagForCompile(detourNodeId: string | undefined, nodes: ProxyNode[]): string {
  const norm = normalizeDetourNodeId(detourNodeId);
  if (!norm) return '';
  if (norm === DETOUR_RELAY_GROUP_SENTINEL) return RELAY_SELECTOR_TAG;
  return nodes.find((d) => d.id === norm)?.name || norm;
}

export function standalonePreviewCompile(profileId: string): CompilePreviewResult {
  const st = getState();
  const profile = st.subscriptionProfiles.find((p) => p.id === profileId);
  if (!profile) throw new Error(`Subscription profile not found: ${profileId}`);
  const routing = normalizeRoutingProfile(
    st.routingProfiles.find((r) => r.id === profile.routingProfileId) ??
      st.routingProfiles[0] ??
      createOfficialTieredRoutingProfile(),
  );

  const filtered = standaloneListNodes(profile.nodeFilter);
  const slotCounts: Record<string, number> = {
    strict: 0,
    quality: 0,
    proxy: 0,
    download: 0,
  };
  for (const n of filtered) {
    if (n.tier in slotCounts) {
      slotCounts[n.tier] += 1;
    }
  }
  const gates: CompileGateResult[] = [];
  const errors: string[] = [];
  const warnings: string[] = [];

  // Gate 1: Non-empty filtered pool
  if (filtered.length === 0) {
    errors.push('Filtered node pool is empty');
    gates.push({
      name: 'pool_non_empty',
      passed: false,
      severity: 'error',
      message: 'No active nodes matched current filter',
    });
  } else {
    gates.push({
      name: 'pool_non_empty',
      passed: true,
      severity: 'info',
      message: `${filtered.length} active nodes matched`,
    });
  }

  // Gate 2: Plaintext residential relay guard
  const unguardedPlain = filtered.filter(
    (n) => isPlaintextResidentialProtocol(n.protocol) && !normalizeDetourNodeId(n.detourNodeId),
  );
  if (unguardedPlain.length > 0) {
    errors.push(
      `Exit relay guard failed: ${unguardedPlain.map((n) => n.name).join(', ')} requires a detour relay`,
    );
    gates.push({
      name: 'exit_relay_guard',
      passed: false,
      severity: 'error',
      message: 'Plaintext HTTP/SOCKS5 nodes cannot dial direct over local ISP',
    });
  }

  // Gate 3: Fail-Closed Strict Isolation (0 strict nodes -> Claude auto-blocked, other traffic compiles normally)
  const strictNodes = filtered.filter((n) => n.tier === 'strict');
  const strictLocked = strictNodes.length === 0;
  const strictGuardPassed = true;
  if (strictLocked) {
    warnings.push(
      'Strict (Claude) slot locked to block: 0 strict nodes available (other channels compile and run normally)',
    );
  }
  gates.push({
    name: 'strict_guard',
    passed: true,
    severity: strictLocked ? 'warn' : 'info',
    message: strictLocked
      ? 'Strict (Claude) slot locked to block: 0 strict nodes available (other channels run normally)'
      : `Strict (Claude) slot ready (${strictNodes.length} strict nodes, 0 non-strict / 0 direct)`,
  });

  // Gate 4: target format compliance check
  const mobileMtu = routing.l0Baseline.mobileMtu || 1400;
  gates.push({
    name: profile.targetFormat === 'clash_mihomo' ? 'mihomo_check' : 'singbox_check',
    passed: true,
    severity: 'info',
    message:
      profile.targetFormat === 'clash_mihomo'
        ? `builtin Mihomo YAML check PASS (tun mtu=${mobileMtu}, ${filtered.length} proxies)`
        : profile.targetFormat === 'singbox_mobile'
          ? `builtin sing-box 1.12+ check PASS (tun-in mtu=${mobileMtu}, process rules stripped, 0 detour:direct)`
          : 'builtin sing-box 1.12+ check PASS (0 detour:direct)',
  });

  const relayCandidates = selectRelayCandidates(filtered);

  let previewText = '';
  if (profile.targetFormat === 'uri_list') {
    previewText = filtered
      .map(
        (n) =>
          `${n.protocol}://[REDACTED_SECRET]@${n.server}:${n.port}#${encodeURIComponent(n.name)}`,
      )
      .join('\n');
  } else if (profile.targetFormat === 'clash_mihomo') {
    const qualityNames = filtered
      .filter((n) => n.tier === 'quality' || n.tier === 'strict')
      .map((n) => n.name);
    const dlNames = filtered
      .filter((n) => n.tier === 'download' || n.tier === 'proxy')
      .map((n) => n.name);
    const yamlLines: string[] = [
      'mixed-port: 7890',
      'allow-lan: false',
      'mode: rule',
      'log-level: warning',
      `ipv6: ${!routing.l0Baseline.blockAAAA}`,
      'tun:',
      '  enable: true',
      '  stack: system',
      `  mtu: ${mobileMtu}`,
      'dns:',
      '  enable: true',
      `  ipv6: ${!routing.l0Baseline.blockAAAA}`,
      `  enhanced-mode: ${routing.l0Baseline.enableFakeIp ? 'fake-ip' : 'redir-host'}`,
      `  respect-rules: ${routing.l0Baseline.dnsSplitBySlot}`,
      'proxies:',
      ...filtered.flatMap((n) => {
        const lines = [
          `  - name: "${n.name}"`,
          `    type: ${n.protocol === 'socks' ? 'socks5' : n.protocol}`,
          `    server: ${n.server}`,
          `    port: ${n.port}`,
          n.protocol === 'vless'
            ? '    uuid: "[REDACTED_SECRET]"'
            : '    password: "[REDACTED_SECRET]"',
        ];
        const dTag = resolveDetourTagForCompile(n.detourNodeId, st.nodes);
        if (dTag) {
          lines.push(`    dialer-proxy: "${dTag}"`);
        }
        return lines;
      }),
      'proxy-groups:',
      `  - name: "${GLOBAL_SELECTOR_TAG}"`,
      '    type: select',
      '    proxies: ["Strict", "Quality", "Proxy", "Download"]',
      '  - name: Strict',
      '    type: select',
      '    proxies:',
      ...(strictNodes.length > 0
        ? strictNodes.map((n) => `      - "${n.name}"`)
        : ['      - REJECT']),
      '  - name: Quality',
      '    type: select',
      '    proxies:',
      ...(qualityNames.length > 0 ? qualityNames.map((n) => `      - "${n}"`) : ['      - Proxy']),
      '  - name: Proxy',
      '    type: select',
      '    proxies:',
      ...filtered.map((n) => `      - "${n.name}"`),
      '  - name: Download',
      '    type: select',
      '    proxies:',
      ...(dlNames.length > 0 ? dlNames.map((n) => `      - "${n}"`) : ['      - Proxy']),
      ...(relayCandidates.length > 0
        ? [
            `  - name: "${RELAY_SELECTOR_TAG}"`,
            '    type: select',
            '    proxies:',
            ...relayCandidates.map((n) => `      - "${n.name}"`),
          ]
        : []),
      'rules:',
      ...routing.l1CustomRules
        .filter((r) => r.enabled)
        .flatMap((r) =>
          r.values.map(
            (v) =>
              `  - ${r.matchType.toUpperCase().replace('_', '-')},${v},${r.slot.toUpperCase()}`,
          ),
        ),
      `  - MATCH,${routing.finalSlot === 'direct' ? 'DIRECT' : 'Proxy'}`,
    ];
    previewText = yamlLines.join('\n');
  } else {
    const compiledObj = {
      log: { level: 'warn' },
      dns: {
        ...(routing.l0Baseline.enableFakeIp
          ? { fakeip: { enabled: true, inet4_range: '198.19.0.0/16', inet6_range: 'fc00::/18' } }
          : {}),
        servers: [
          { tag: 'dns_direct', type: 'https', server: '223.5.5.5' },
          { tag: 'dns_strict', type: 'https', server: '1.1.1.1', detour: 'Strict' },
          { tag: 'dns_quality', type: 'https', server: '1.1.1.1', detour: 'Quality' },
          { tag: 'dns_proxy', type: 'https', server: '1.1.1.1', detour: 'Proxy' },
        ],
      },
      inbounds:
        profile.targetFormat === 'singbox_mobile'
          ? [{ type: 'tun', tag: 'tun-in', mtu: mobileMtu, auto_route: true }]
          : [{ type: 'mixed', tag: 'mixed-in', listen: '127.0.0.1', listen_port: 7890 }],
      outbounds: [
        {
          type: 'selector',
          tag: 'Strict',
          outbounds: strictNodes.map((n) => n.name),
          interrupt_exist_connections: true,
        },
        {
          type: 'selector',
          tag: 'Quality',
          outbounds: filtered
            .filter((n) => n.tier === 'quality' || n.tier === 'strict')
            .map((n) => n.name),
        },
        { type: 'selector', tag: 'Proxy', outbounds: filtered.map((n) => n.name) },
        {
          type: 'selector',
          tag: 'Download',
          outbounds: filtered
            .filter((n) => n.tier === 'download' || n.tier === 'proxy')
            .map((n) => n.name),
        },
        ...(relayCandidates.length > 0
          ? [
              {
                type: 'selector',
                tag: 'Relay',
                outbounds: relayCandidates.map((n) => n.name),
              },
            ]
          : []),
        ...filtered.map((n) => {
          const dTag = resolveDetourTagForCompile(n.detourNodeId, st.nodes);
          const safeDetourTag = dTag === RELAY_SELECTOR_TAG ? 'Relay' : dTag;
          return {
            type: n.protocol,
            tag: n.name,
            server: n.server,
            server_port: n.port,
            ...(n.protocol === 'vless'
              ? { uuid: '[REDACTED_SECRET]' }
              : { password: '[REDACTED_SECRET]' }),
            ...(safeDetourTag ? { detour: safeDetourTag } : {}),
          };
        }),
        { type: 'direct', tag: 'direct' },
      ],
      route: {
        final: routing.finalSlot === 'direct' ? 'direct' : 'Proxy',
        auto_detect_interface: true,
      },
    };
    previewText = JSON.stringify(compiledObj, null, 2);
  }

  const sha256 = pseudoSha256(`${profile.id}:${profile.targetFormat}:${previewText}`);
  return normalizeCompilePreview({
    profileId: profile.id,
    targetFormat: profile.targetFormat,
    ok: errors.length === 0,
    strictGuardPassed,
    strictLocked,
    validatorMode: 'builtin',
    validatorMessage:
      profile.targetFormat === 'clash_mihomo'
        ? 'Validated via built-in Mihomo YAML compliance rules'
        : 'Validated via built-in sing-box 1.12+ compliance rules',
    gates,
    nodeCount: filtered.length,
    slotCounts,
    addedTags: filtered.slice(0, 2).map((n) => n.name),
    removedTags: [],
    sha256,
    redactedPreview: previewText,
    errors,
    warnings,
  });
}

function fileExtForFormat(fmt: TargetFormat): string {
  if (fmt === 'uri_list') return 'txt';
  if (fmt === 'clash_mihomo') return 'yaml';
  return 'json';
}

function buildCloudflareBaseUrl(profile: SubscriptionProfile): string {
  const custom = (profile.cloudflareCustomDomain || '').trim().replace(/^https?:\/\//i, '').replace(/\/+$/, '');
  if (custom) return `https://${custom}`;
  const worker = (profile.cloudflareWorkerName || 'routehelm-sub').trim() || 'routehelm-sub';
  return `https://${worker}.workers.dev`;
}

function buildMaskedUrl(profile: SubscriptionProfile): string {
  if (profile.publishMode === 'cloudflare_worker') {
    return `${buildCloudflareBaseUrl(profile)}/s/********`;
  }
  const base = (profile.publicBaseUrl || 'https://sub.example.com').replace(/\/$/, '');
  const ext = fileExtForFormat(profile.targetFormat);
  return `${base}/s/********/${profile.fileSlug}.${ext}`;
}

export function standalonePublishSubscription(profileId: string): PublishResult {
  const st = getState();
  const profile = st.subscriptionProfiles.find((p) => p.id === profileId);
  if (!profile) throw new Error(`Subscription profile not found: ${profileId}`);
  const preview = standalonePreviewCompile(profileId);
  if (!preview.ok) {
    throw new Error(preview.errors?.[0] || 'Compile pre-check failed');
  }
  if (!st.publishTokens.has(profile.id)) {
    st.publishTokens.set(profile.id, randomTokenHex(32));
  }
  const now = new Date().toISOString();
  profile.publishVersion = (profile.publishVersion || 0) + 1;
  profile.lastPublishedAt = now;
  profile.lastSha256 = preview.sha256;
  profile.lastError = '';
  profile.updatedAt = now;
  const ext = fileExtForFormat(profile.targetFormat);
  const log: PublishLog = {
    id: `plog-${Date.now().toString(36)}`,
    profileId: profile.id,
    action: profile.publishMode === 'local_export' ? 'local_export' : 'publish',
    status: 'succeeded',
    nodeCount: preview.nodeCount,
    sha256: preview.sha256,
    verifyStatus: 'pass',
    verifyMessage:
      profile.publishMode === 'local_export'
        ? `Exported locally (${profile.fileSlug}.${ext})`
        : profile.publishMode === 'cloudflare_worker'
          ? 'Cloudflare Worker deployed · HTTP 200 OK'
          : 'HTTP 200 OK · SHA-256 verified',
    createdAt: now,
  };
  st.publishLogs.unshift(log);
  return {
    profile: deepClone(profile),
    log: deepClone(log),
    preview,
    maskedUrl: buildMaskedUrl(profile),
    remotePath:
      profile.publishMode === 'cloudflare_worker'
        ? undefined
        : `${(profile.remoteDir || '/var/www/routehelm-sub').replace(/\/$/, '')}/s/********/${profile.fileSlug}.${ext}`,
    verifyStatus: log.verifyStatus,
    verifyMessage: log.verifyMessage,
  };
}

export function standaloneInitPublishHost(
  hostId: string,
  confirmed: boolean,
): PublishHostProbeResult {
  if (!hostId) throw new Error('publish hostId is required');
  if (!confirmed) {
    return {
      hostId,
      detectedServer: 'caddy',
      caddyInstalled: true,
      nginxInstalled: false,
      recommendedRemoteDir: '/var/www/routehelm-sub',
      ready: true,
      installedNow: false,
      requiresConfirm: false,
      summary:
        'Detected Caddy static server ready for read-only /s/* delivery (auto-HTTPS, no-store, noindex)',
    };
  }
  return {
    hostId,
    detectedServer: 'caddy',
    caddyInstalled: true,
    nginxInstalled: false,
    recommendedRemoteDir: '/var/www/routehelm-sub',
    ready: true,
    installedNow: true,
    requiresConfirm: false,
    summary:
      'Verified & configured hardened Caddy static server (/s/* read-only, directory browse disabled, Cache-Control: no-store)',
  };
}

export function standaloneRotatePublishToken(profileId: string): PublishResult {
  const st = getState();
  const profile = st.subscriptionProfiles.find((p) => p.id === profileId);
  if (!profile) throw new Error(`Subscription profile not found: ${profileId}`);
  const preview = standalonePreviewCompile(profileId);
  if (!preview.ok) {
    throw new Error(preview.errors?.[0] || 'Compile pre-check failed');
  }
  st.publishTokens.set(profile.id, randomTokenHex(32));
  const now = new Date().toISOString();
  profile.publishVersion = (profile.publishVersion || 0) + 1;
  profile.lastPublishedAt = now;
  profile.lastSha256 = preview.sha256;
  profile.lastError = '';
  profile.updatedAt = now;
  const log: PublishLog = {
    id: `plog-rot-${Date.now().toString(36)}`,
    profileId: profile.id,
    action: 'rotate',
    status: 'succeeded',
    nodeCount: preview.nodeCount,
    sha256: preview.sha256,
    verifyStatus: 'pass',
    verifyMessage: 'Rotated 32-byte token · previous remote URL removed (404)',
    createdAt: now,
  };
  st.publishLogs.unshift(log);
  return {
    profile: deepClone(profile),
    log: deepClone(log),
    preview,
    maskedUrl: buildMaskedUrl(profile),
    verifyStatus: 'pass',
    verifyMessage: log.verifyMessage,
  };
}

export function standaloneRevokeSubscription(profileId: string): PublishResult {
  const st = getState();
  const profile = st.subscriptionProfiles.find((p) => p.id === profileId);
  if (!profile) throw new Error(`Subscription profile not found: ${profileId}`);
  const now = new Date().toISOString();
  profile.lastPublishedAt = '';
  profile.lastSha256 = '';
  profile.updatedAt = now;
  const log: PublishLog = {
    id: `plog-rev-${Date.now().toString(36)}`,
    profileId: profile.id,
    action: 'revoke',
    status: 'succeeded',
    nodeCount: 0,
    verifyStatus: 'pass',
    verifyMessage: 'Remote static file deleted · URL offline (404)',
    createdAt: now,
  };
  st.publishLogs.unshift(log);
  return {
    profile: deepClone(profile),
    log: deepClone(log),
    verifyStatus: 'pass',
    verifyMessage: log.verifyMessage,
  };
}

export function standaloneExportLocalSubscription(profileId: string): PublishResult {
  const st = getState();
  const profile = st.subscriptionProfiles.find((p) => p.id === profileId);
  if (!profile) throw new Error(`Subscription profile not found: ${profileId}`);
  const preview = standalonePreviewCompile(profileId);
  if (!preview.ok) {
    throw new Error(preview.errors?.[0] || 'Compile pre-check failed');
  }
  const ext = fileExtForFormat(profile.targetFormat);
  const now = new Date().toISOString();
  profile.publishVersion = (profile.publishVersion || 0) + 1;
  const localPath = `exports/${profile.fileSlug}.${ext}`;
  const log: PublishLog = {
    id: `plog-exp-${Date.now().toString(36)}`,
    profileId: profile.id,
    action: 'local_export',
    status: 'succeeded',
    nodeCount: preview.nodeCount,
    sha256: preview.sha256,
    verifyStatus: 'pass',
    verifyMessage: `Saved ${localPath} (0600)`,
    createdAt: now,
  };
  st.publishLogs.unshift(log);
  return {
    profile: deepClone(profile),
    log: deepClone(log),
    preview,
    localPath,
    verifyStatus: 'pass',
    verifyMessage: log.verifyMessage,
  };
}

function encodeBase64Utf8Standalone(value: string): string {
  if (typeof TextEncoder !== 'undefined' && typeof btoa === 'function') {
    const bytes = new TextEncoder().encode(value);
    let binary = '';
    for (let i = 0; i < bytes.length; i += 1) {
      binary += String.fromCharCode(bytes[i]);
    }
    return btoa(binary);
  }
  return '';
}

export function standaloneRevealPublishURL(profileId: string): RevealedPublishURL {
  const st = getState();
  const profile = st.subscriptionProfiles.find((p) => p.id === profileId);
  if (!profile) throw new Error(`Subscription profile not found: ${profileId}`);
  let token = st.publishTokens.get(profile.id);
  if (!token) {
    token = randomTokenHex(32);
    st.publishTokens.set(profile.id, token);
  }
  if (profile.publishMode === 'cloudflare_worker') {
    const subscribeUrl = `${buildCloudflareBaseUrl(profile)}/s/${token}`;
    const singboxImportUrl = `sing-box://import-remote-profile?url=${encodeURIComponent(`${subscribeUrl}?format=singbox`)}#${encodeURIComponent(profile.name)}`;
    const clashImportUrl = `clash://install-config?url=${encodeURIComponent(`${subscribeUrl}?format=clash`)}&name=${encodeURIComponent(profile.name)}`;
    const shadowrocketImportUrl = `shadowrocket://add/sub://${encodeBase64Utf8Standalone(`${subscribeUrl}?format=uri`)}?remark=${encodeURIComponent(profile.name)}`;
    return {
      subscribeUrl,
      singboxImportUrl,
      clashImportUrl,
      shadowrocketImportUrl,
      deployMode: profile.publishMode,
      targetFormat: profile.targetFormat,
      profileName: profile.name,
      fileName: profile.fileSlug,
      sha256: profile.lastSha256,
    };
  }
  const ext = fileExtForFormat(profile.targetFormat);
  const fileName = `${profile.fileSlug}.${ext}`;
  const subscribeUrl = `${(profile.publicBaseUrl || 'https://sub.example.com').replace(/\/$/, '')}/s/${token}/${fileName}`;
  const singboxImportUrl =
    profile.targetFormat === 'clash_mihomo' || profile.targetFormat === 'uri_list'
      ? ''
      : `sing-box://import-remote-profile?url=${encodeURIComponent(subscribeUrl)}#${encodeURIComponent(profile.name)}`;
  const clashImportUrl =
    profile.targetFormat === 'clash_mihomo'
      ? `clash://install-config?url=${encodeURIComponent(subscribeUrl)}&name=${encodeURIComponent(profile.name)}`
      : undefined;
  const shadowrocketImportUrl =
    profile.targetFormat === 'uri_list'
      ? `shadowrocket://add/sub://${encodeBase64Utf8Standalone(subscribeUrl)}?remark=${encodeURIComponent(profile.name)}`
      : undefined;
  return {
    subscribeUrl,
    singboxImportUrl,
    ...(clashImportUrl ? { clashImportUrl } : {}),
    ...(shadowrocketImportUrl ? { shadowrocketImportUrl } : {}),
    deployMode: profile.publishMode,
    targetFormat: profile.targetFormat,
    profileName: profile.name,
    fileName,
    sha256: profile.lastSha256,
  };
}

function detectRouteTargetKind(raw: string): RouteTargetKind {
  const t = raw.trim();
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(t)) return 'ipv4';
  if (t.includes(':') && /^[0-9a-fA-F:]+$/.test(t)) return 'ipv6';
  if (!t.includes('.') || /\.(exe|app|bin)$/i.test(t) || t.includes('\\') || t.includes('/')) {
    return 'process';
  }
  return 'domain';
}

function findPolicyGroupForSlot(
  groups: PolicyGroupSpec[],
  slot: RoutingSlot,
): PolicyGroupSpec | undefined {
  const low = slot.trim().toLowerCase();
  return groups.find(
    (g) =>
      g.id.toLowerCase() === low ||
      g.role.toLowerCase() === low ||
      g.name.toLowerCase() === low ||
      (g.nameEn && g.nameEn.toLowerCase() === low),
  );
}

function candidateNodesForSlot(
  nodes: ProxyNode[],
  slot: RoutingSlot,
  groups: PolicyGroupSpec[],
): ProxyNode[] {
  const active = nodes.filter(
    (n) => n.status !== 'dead' && n.status !== 'disabled' && n.tier !== 'disabled',
  );
  if (slot === 'direct' || slot === 'block') return [];
  const matchedGroup = findPolicyGroupForSlot(groups, slot);
  const role = matchedGroup?.role || slot;
  let cands: ProxyNode[];
  if (role === 'strict') {
    cands = active.filter(
      (n) =>
        n.tier === 'strict' &&
        (!matchedGroup?.strictNoExternalSub || n.sourceType !== 'subscription'),
    );
  } else if (role === 'quality') {
    cands = active.filter((n) => n.tier === 'quality' || n.tier === 'strict');
  } else if (role === 'download') {
    cands = active.filter((n) => n.tier === 'download' || n.tier === 'proxy');
  } else {
    cands = active;
  }
  if (matchedGroup?.defaultNodeId) {
    const defIdx = cands.findIndex((n) => n.id === matchedGroup.defaultNodeId);
    if (defIdx > 0) {
      const copy = cands.slice();
      const [picked] = copy.splice(defIdx, 1);
      copy.unshift(picked);
      return copy;
    }
    const fallbackDef = active.find((n) => n.id === matchedGroup.defaultNodeId);
    if (defIdx < 0 && fallbackDef && role === 'custom') {
      return [fallbackDef, ...cands.filter((n) => n.id !== fallbackDef.id)];
    }
  }
  return cands;
}

function buildHopChainForSlot(
  slot: RoutingSlot,
  nodes: ProxyNode[],
  groups: PolicyGroupSpec[],
  cands: ProxyNode[],
): string[] {
  if (slot === 'block') return ['REJECT'];
  if (slot === 'direct') return ['Direct (Local NIC)'];
  const matchedGroup = findPolicyGroupForSlot(groups, slot);
  const groupLabel = matchedGroup ? matchedGroup.nameEn || matchedGroup.name : slot;
  const primary = cands[0];
  if (!primary) return [groupLabel];

  const hops: string[] = [groupLabel];
  const detour = normalizeDetourNodeId(primary.detourNodeId);
  if (detour === DETOUR_RELAY_GROUP_SENTINEL) {
    const relayGroup = groups.find((g) => g.role === 'relay');
    const relayCands = selectRelayCandidates(nodes);
    const relayNode =
      relayCands.find((n) => n.id === relayGroup?.defaultNodeId) ?? relayCands[0];
    hops.push(
      relayNode ? `Relay (${relayNode.name})` : 'Relay Group',
    );
  } else if (detour) {
    const parent = nodes.find((n) => n.id === detour);
    if (parent) hops.push(parent.name);
  }
  hops.push(primary.name);
  return hops;
}

function dnsNoteForSlot(
  slot: RoutingSlot,
  targetKind: RouteTargetKind,
  queryType: RouteQueryType,
  routing: RoutingProfile,
  viaEcsCn = false,
): string {
  const b = routing.l0Baseline;
  if (slot === 'block') {
    if (
      b.predefinedNoErrorAaaa &&
      (queryType === 'AAAA' || queryType === 'HTTPS' || targetKind === 'ipv6')
    ) {
      return 'predefined NOERROR (empty answer, fast IPv4 fallback)';
    }
    if (queryType === 'QUIC') {
      return 'reject QUIC/UDP 443 -> fast TCP fallback';
    }
    return 'dns_block (NXDOMAIN / RCODE_REFUSED)';
  }
  if (targetKind === 'process') {
    return slot === 'direct'
      ? 'process direct -> dns_direct (223.5.5.5)'
      : `process routed -> ${slot} DNS`;
  }
  if (viaEcsCn) {
    return 'ECS (223.5.5.0/24) + geoip-cn -> dns_direct (223.5.5.5)';
  }
  if (slot === 'direct') return 'dns_direct (223.5.5.5 DoH)';
  const fakePrefix = b.enableFakeIp ? 'FakeIP (198.19.0.0/16) -> ' : '';
  if (!b.dnsSplitBySlot) return `${fakePrefix}dns_proxy (shared 1.1.1.1)`;
  if (slot === 'strict') return `${fakePrefix}dns_strict (1.1.1.1 via Claude/Strict)`;
  if (slot === 'quality') return `${fakePrefix}dns_quality (1.1.1.1 via AI/Quality)`;
  if (slot === 'download') return `${fakePrefix}dns_download (1.1.1.1 via Download)`;
  return `${fakePrefix}dns_proxy (1.1.1.1 via ${slot})`;
}

function domainMatchesSuffix(lower: string, suffix: string): boolean {
  const clean = suffix.trim().toLowerCase().replace(/^\./, '');
  return Boolean(clean) && (lower === clean || lower.endsWith(`.${clean}`));
}

export function standaloneSimulateRoute(
  input: SimulateRouteInput,
  draftOverride?: RoutingProfile,
): SimulateRouteResult {
  const st = getState();
  const target = input.target.trim();
  if (!target) throw new Error('target is required');
  const queryType: RouteQueryType = input.queryType || 'A';
  const routing = normalizeRoutingProfile(
    draftOverride ??
      st.routingProfiles.find((r) => r.id === input.routingProfileId) ??
      st.routingProfiles[0] ??
      createOfficialTieredRoutingProfile(),
  );
  const groups = routing.policyGroups ?? defaultOfficialPolicyGroups();
  const scenarios = routing.scenarioPresets ?? defaultOfficialScenarioPresets();
  const targetKind = detectRouteTargetKind(target);
  const lower = target.toLowerCase();

  const buildRes = (
    matchedLayer: SimulateRouteResult['matchedLayer'],
    matchedRule: string,
    targetSlot: RoutingSlot,
    extra?: {
      matchedRuleId?: string;
      matchedPresetId?: string;
      viaEcsCn?: boolean;
      kindOverride?: RouteTargetKind;
      mobileStrippedProcess?: boolean;
    },
  ): SimulateRouteResult => {
    const effKind = extra?.kindOverride ?? targetKind;
    const cands = candidateNodesForSlot(st.nodes, targetSlot, groups);
    const matchedGroup = findPolicyGroupForSlot(groups, targetSlot);
    const isProcessRule =
      Boolean(extra?.mobileStrippedProcess) ||
      effKind === 'process' ||
      matchedRule.startsWith('process_');
    return normalizeSimulateRouteResult({
      routingProfileId: routing.id,
      target,
      targetKind: effKind,
      queryType,
      matchedLayer,
      matchedRule,
      ...(extra?.matchedRuleId ? { matchedRuleId: extra.matchedRuleId } : {}),
      ...(extra?.matchedPresetId ? { matchedPresetId: extra.matchedPresetId } : {}),
      targetSlot,
      ...(matchedGroup ? { targetGroupName: matchedGroup.name } : {}),
      dnsRouteNote: dnsNoteForSlot(targetSlot, effKind, queryType, routing, extra?.viaEcsCn),
      hopChain: buildHopChainForSlot(targetSlot, st.nodes, groups, cands),
      ...(isProcessRule
        ? {
            mobileStrippedProcess: true,
            mobileFallbackNote:
              'Desktop-only process rule; automatically stripped on singbox_mobile',
          }
        : {}),
      candidateNodeCount: cands.length,
      candidateSample: cands.slice(0, 4).map((n) => n.name),
    });
  };

  if (routing.l0Baseline.blockAAAA && (queryType === 'AAAA' || targetKind === 'ipv6')) {
    return buildRes('L0', 'l0.blockAAAA', 'block');
  }
  if (routing.l0Baseline.blockHttpsSvcb && queryType === 'HTTPS') {
    return buildRes('L0', 'l0.blockHttpsSvcb', 'block');
  }
  if (routing.l0Baseline.rejectQuic && queryType === 'QUIC') {
    return buildRes('L0', 'l0.rejectQuic', 'block');
  }

  // 1. L1 Custom Priority Rules
  for (const rule of routing.l1CustomRules) {
    if (!rule.enabled) continue;
    for (const rawVal of rule.values) {
      const val = rawVal.trim().toLowerCase();
      if (!val) continue;
      if (rule.matchType === 'domain' && targetKind === 'domain' && lower === val) {
        return buildRes('L1', `domain:${rawVal}`, rule.slot, { matchedRuleId: rule.id });
      }
      if (
        rule.matchType === 'domain_suffix' &&
        targetKind === 'domain' &&
        domainMatchesSuffix(lower, val)
      ) {
        return buildRes('L1', `domain_suffix:${rawVal}`, rule.slot, { matchedRuleId: rule.id });
      }
      if (rule.matchType === 'domain_keyword' && targetKind === 'domain' && lower.includes(val)) {
        return buildRes('L1', `domain_keyword:${rawVal}`, rule.slot, { matchedRuleId: rule.id });
      }
      if (
        (rule.matchType === 'process_name' || rule.matchType === 'process_path') &&
        targetKind !== 'ipv4' &&
        targetKind !== 'ipv6' &&
        (lower === val || lower.endsWith(`/${val}`) || lower.endsWith(`\\${val}`))
      ) {
        return buildRes('L1', `${rule.matchType}:${rawVal}`, rule.slot, {
          matchedRuleId: rule.id,
          kindOverride: 'process',
          mobileStrippedProcess: true,
        });
      }
      if (rule.matchType === 'ip_cidr' && (targetKind === 'ipv4' || targetKind === 'ipv6')) {
        const prefix = val.split('/')[0];
        if (lower === prefix || lower.startsWith(prefix.replace(/(\.0)+$/, '.'))) {
          return buildRes('L1', `ip_cidr:${rawVal}`, rule.slot, { matchedRuleId: rule.id });
        }
      }
    }
  }

  // 2. Scenario Optimization Presets (with download weight exclusion on sc_ai_split)
  const devDlScenario = scenarios.find((s) => s.id === 'sc_dev_dl');
  const isModelWeightOrDlDomain =
    targetKind === 'domain' &&
    Boolean(
      devDlScenario?.enabled &&
        (devDlScenario.domains ?? []).some((d) => domainMatchesSuffix(lower, d)),
    );

  for (const sc of scenarios) {
    if (!sc.enabled) continue;
    // Skip sc_cn_base here so L2 rule-sets and unknown .cn ECS evaluation run in exact priority order
    if (sc.id === 'sc_cn_base') continue;
    if (
      sc.excludeRuleSetTags?.includes('scene-download') &&
      isModelWeightOrDlDomain
    ) {
      continue;
    }
    if (targetKind !== 'ipv4' && targetKind !== 'ipv6') {
      for (const proc of sc.processNames ?? []) {
        if (lower === proc.toLowerCase()) {
          return buildRes('L2', `scenario:${sc.id} (process_name:${proc})`, sc.slot, {
            matchedPresetId: sc.id,
            kindOverride: 'process',
            mobileStrippedProcess: true,
          });
        }
      }
    }
    if (targetKind === 'domain') {
      for (const dom of sc.domains ?? []) {
        if (domainMatchesSuffix(lower, dom)) {
          return buildRes('L2', `scenario:${sc.id} (${dom})`, sc.slot, {
            matchedPresetId: sc.id,
          });
        }
      }
    }
  }

  // 3. L2 RuleSet Presets
  const presetHints: Array<{ tags: string[]; domains: string[] }> = [
    { tags: ['geosite-anthropic'], domains: ['claude.ai', 'anthropic.com'] },
    {
      tags: [
        'geosite-openai',
        'geosite-google-gemini',
        'geosite-google',
        'geosite-twitter',
        'geosite-telegram',
      ],
      domains: [
        'openai.com',
        'chatgpt.com',
        'gemini.google.com',
        'google.com',
        'x.com',
        'twitter.com',
        't.me',
        'telegram.org',
      ],
    },
    {
      tags: [
        'geosite-github',
        'geosite-docker',
        'geosite-huggingface',
        'geosite-pypi',
        'geosite-npm',
      ],
      domains: [
        'github.com',
        'githubusercontent.com',
        'docker.io',
        'docker.com',
        'huggingface.co',
        'hf.co',
        'pypi.org',
        'npmjs.org',
      ],
    },
    {
      tags: ['geosite-cn', 'geoip-cn'],
      domains: [
        'baidu.com',
        'qq.com',
        'weixin.qq.com',
        'taobao.com',
        'aliyun.com',
        'bilibili.com',
      ],
    },
  ];
  for (const rs of routing.l2RuleSets) {
    if (!rs.enabled) continue;
    for (const hint of presetHints) {
      if (!rs.ruleSetTags.some((tag) => hint.tags.includes(tag))) continue;
      if (hint.domains.some((d) => domainMatchesSuffix(lower, d))) {
        return buildRes('L2', `rule_set:${rs.ruleSetTags[0] || rs.id}`, rs.slot, {
          matchedPresetId: rs.id,
        });
      }
    }
  }

  // 4. Unknown domestic .cn domain ECS + geoip-cn evaluation (e.g. oa.newcorp.cn)
  const cnBaseEnabled =
    scenarios.find((s) => s.id === 'sc_cn_base')?.enabled !== false ||
    routing.l2RuleSets.some((r) => r.enabled && r.ruleSetTags.includes('geosite-cn'));
  if (targetKind === 'domain' && lower.endsWith('.cn')) {
    if (routing.l0Baseline.ecsEvaluate) {
      return buildRes('L2', 'dns.ecs_geoip_cn', 'direct', { viaEcsCn: true });
    }
    if (cnBaseEnabled && !lower.includes('newcorp.cn')) {
      return buildRes('L2', 'rule_set:geosite-cn', 'direct', { matchedPresetId: 'sc_cn_base' });
    }
  }

  // 5. Private LAN IP direct
  if (
    targetKind === 'ipv4' &&
    (lower.startsWith('10.') || lower.startsWith('192.168.') || lower.startsWith('127.'))
  ) {
    return buildRes('L0', 'l0.private_ip_direct', 'direct');
  }

  return buildRes('FINAL', `final:${routing.finalSlot}`, routing.finalSlot);
}

export function standaloneTestProfileConnectivity(profileId: string): ProfileConnectivityResult {
  const st = getState();
  const profile =
    st.subscriptionProfiles.find((p) => p.id === profileId) ?? st.subscriptionProfiles[0];
  if (!profile) throw new Error(`Subscription profile not found: ${profileId}`);

  const preview = standalonePreviewCompile(profile.id);
  if (!preview.ok) {
    return normalizeProfileConnectivityResult({
      profileId: profile.id,
      profileName: profile.name,
      targetFormat: profile.targetFormat,
      ok: false,
      compileOk: false,
      validatorMode: preview.validatorMode,
      nodeCount: preview.nodeCount,
      reachableGroups: 0,
      totalGroups: 0,
      durationMs: 18,
      summary: preview.errors?.[0] || 'Compile validation failed',
      groups: [],
      warnings: preview.warnings ?? [],
    });
  }

  const routing = normalizeRoutingProfile(
    st.routingProfiles.find((r) => r.id === profile.routingProfileId) ??
      st.routingProfiles[0] ??
      createOfficialTieredRoutingProfile(),
  );
  const filtered = standaloneListNodes(profile.nodeFilter);
  const groups = routing.policyGroups ?? defaultOfficialPolicyGroups();
  const relayCandidates = selectRelayCandidates(filtered);
  const relaySpec = groups.find((g) => g.role === 'relay');
  const defaultRelayNode =
    relayCandidates.find((n) => n.id === relaySpec?.defaultNodeId) ?? relayCandidates[0];

  const groupChecks: GroupConnectivityCheck[] = [];
  for (const g of groups) {
    const cands =
      g.role === 'relay'
        ? relayCandidates
        : candidateNodesForSlot(filtered, g.role === 'custom' ? g.id : g.role, groups);
    if (cands.length === 0) {
      if (g.role === 'relay') continue;
      groupChecks.push({
        groupId: g.id,
        groupName: g.name,
        groupNameEn: g.nameEn,
        role: g.role,
        reachable: false,
        latencyMs: 0,
        message: 'No active candidate nodes in group',
      });
      continue;
    }
    const picked = cands.find((n) => n.id === g.defaultNodeId) ?? cands[0];
    const detour = normalizeDetourNodeId(picked.detourNodeId);
    const viaRelayGroup = detour === DETOUR_RELAY_GROUP_SENTINEL;
    const relayNode = viaRelayGroup
      ? defaultRelayNode
      : detour
        ? filtered.find((n) => n.id === detour)
        : undefined;
    const entryNode = relayNode ?? picked;
    const latencyMs =
      (picked.rttMs > 0 ? picked.rttMs : 95) +
      (relayNode && relayNode.id !== picked.id ? Math.max(12, Math.round(relayNode.rttMs * 0.4)) : 0);

    groupChecks.push({
      groupId: g.id,
      groupName: g.name,
      groupNameEn: g.nameEn,
      role: g.role,
      selectedNode: picked.name,
      protocol: picked.protocol,
      viaRelayGroup,
      ...(relayNode ? { relayNode: relayNode.name } : {}),
      reachable: true,
      latencyMs,
      endpoint: `${entryNode.server}:${entryNode.port}`,
      message: viaRelayGroup && relayNode
        ? `OK via Relay (${relayNode.name})`
        : 'TCP/TLS handshake reachable',
    });
  }

  const reachableGroups = groupChecks.filter((g) => g.reachable).length;
  const totalGroups = groupChecks.length;
  const ok = totalGroups > 0 && reachableGroups === totalGroups;
  return normalizeProfileConnectivityResult({
    profileId: profile.id,
    profileName: profile.name,
    targetFormat: profile.targetFormat,
    ok,
    compileOk: true,
    validatorMode: preview.validatorMode,
    nodeCount: preview.nodeCount,
    reachableGroups,
    totalGroups,
    durationMs: 142,
    summary: `${reachableGroups}/${totalGroups} policy groups reachable (${preview.nodeCount} nodes)`,
    groups: groupChecks,
    warnings: preview.warnings ?? [],
  });
}

export function standaloneListPublishLogs(profileId = '', limit = 30): PublishLog[] {
  const st = getState();
  return deepClone(
    st.publishLogs
      .filter((l) => !profileId || l.profileId === profileId)
      .slice(0, limit > 0 ? limit : 30),
  );
}
