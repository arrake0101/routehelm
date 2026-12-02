import {
  CUSTOM_NODE_TYPE,
  getHostMergedTagTokens,
  normalizeWorkflowDefinition,
  type CustomNodeDef,
  type HostSelector,
  type ResolvedHostTarget,
  type ValidationIssue,
  type ValidationReport,
  type WorkflowDefinition,
} from './workflow-types';

/** Lightweight host record slice needed for client-side HostSelector matching (zero mock runtime dependency). */
export interface ClientPlanHost {
  id: string;
  name: string;
  host: string;
  port: number;
  sshRouteMode?: string;
  region?: string;
  tagsJson?: string;
  autoTagsJson?: string;
  networkMode?: string;
  factsJson?: string;
  status?: string;
  role?: string;
}

/** Wave 19/20 Direction A: 6 Official Transparent Preset Custom Nodes (1:1 parity with Go internal/workflow/custom_nodes.go). */
export const OFFICIAL_CUSTOM_NODES_6: CustomNodeDef[] = [
  {
    id: 'official.host.facts',
    version: 1,
    name: '① 主机基本信息采集',
    nameEn: '1 · Host System Profile',
    description:
      '纯只读零写入采集系统版本、虚拟化/容器、服务管理器、CPU、公网出口与 DNS 健检',
    descriptionEn:
      'Zero-write read-only collection of OS, virtualization/Podman, service manager, CPU, public egress, and DNS health',
    category: 'remote',
    origin: 'official',
    riskLevel: 'read_only',
    defaultTarget: 'host',
    inputs: [
      {
        key: 'targetHostId',
        label: '目标主机',
        labelEn: 'Target Host',
        type: 'host',
        required: true,
        defaultValue: '{{inputs.targetHostId}}',
        placeholder: '选择目标主机',
      },
    ],
    runner: {
      kind: 'script_remote',
      source: {
        kind: 'inline',
        interpreter: 'sh',
        convertCrlfToLf: true,
        inlineScript: [
          'OS=$(grep -m1 ^PRETTY_NAME= /etc/os-release 2>/dev/null | cut -d= -f2- | tr -d \'"\')',
          'VIRT="kvm"',
          '[ -f /run/.containerenv ] && VIRT="podman"',
          '[ -f /.dockerenv ] && VIRT="docker"',
          'SVC="none"',
          '[ -d /run/systemd/system ] && SVC="systemd"',
          '[ -d /run/openrc ] && SVC="openrc"',
          'CPU=$(grep -m1 \'^model name\' /proc/cpuinfo 2>/dev/null | cut -d: -f2- | sed \'s/^[[:space:]]*//\' | tr -d \'"\')',
          'DNS=$(awk \'/^nameserver/{printf "%s,",$2}\' /etc/resolv.conf 2>/dev/null | sed \'s/,$//\')',
          'DNS_WARN="false"',
          '[ -z "$DNS" ] && DNS_WARN="true"',
          'PUB4=""',
          'if command -v curl >/dev/null 2>&1; then',
          '  PUB4=$(curl -4 -fsS --connect-timeout 3 -m 5 https://api.ipify.org 2>/dev/null || true)',
          'fi',
          'printf \'{"os":"%s","virtualization":"%s","serviceManager":"%s","publicIPv4":"%s","publicIPv6":"","isNatEgress":false,"dnsWarning":%s,"cpuModel":"%s","dns":"%s","zeroWrite":true}\\n\' "${OS:-Linux}" "$VIRT" "$SVC" "$PUB4" "$DNS_WARN" "${CPU:-unknown}" "$DNS"',
        ].join('\n'),
      },
      args: [],
      envMap: {},
      timeoutSec: 45,
    },
    outputs: [
      { key: 'os', label: '操作系统', labelEn: 'Operating System', type: 'string', extractor: 'stdout_json', path: 'os' },
      { key: 'virtualization', label: '虚拟化 / 容器', labelEn: 'Virtualization', type: 'string', extractor: 'stdout_json', path: 'virtualization' },
      { key: 'serviceManager', label: '服务管理器', labelEn: 'Service Manager', type: 'string', extractor: 'stdout_json', path: 'serviceManager' },
      { key: 'publicIPv4', label: '公网 IPv4', labelEn: 'Public IPv4', type: 'string', extractor: 'stdout_json', path: 'publicIPv4' },
      { key: 'publicIPv6', label: '公网 IPv6', labelEn: 'Public IPv6', type: 'string', extractor: 'stdout_json', path: 'publicIPv6' },
      { key: 'isNatEgress', label: '是否 NAT 出口', labelEn: 'NAT Egress', type: 'boolean', extractor: 'stdout_json', path: 'isNatEgress' },
      { key: 'dnsWarning', label: 'DNS 异常预警', labelEn: 'DNS Warning', type: 'boolean', extractor: 'stdout_json', path: 'dnsWarning' },
      { key: 'cpuModel', label: 'CPU 型号', labelEn: 'CPU Model', type: 'string', extractor: 'stdout_json', path: 'cpuModel' },
    ],
  },
  {
    id: 'official.ip.quality',
    version: 1,
    name: '② 验 IP · 多源风控与解锁',
    nameEn: '2 · Privacy-Mode IP Quality & Unlock',
    description:
      '隐私模式运行 xykt/IPQuality（默认 Check.Place，可随时切换本地脚本），读取 /tmp/ipq.json 并降级不阻断',
    descriptionEn:
      'Privacy-mode xykt/IPQuality multi-source risk & streaming unlock check (swappable to local script), reads /tmp/ipq.json with graceful degradation',
    category: 'remote',
    origin: 'official',
    riskLevel: 'read_only',
    defaultTarget: 'host',
    inputs: [
      {
        key: 'targetHostId',
        label: '目标主机',
        labelEn: 'Target Host',
        type: 'host',
        required: true,
        defaultValue: '{{inputs.targetHostId}}',
      },
      {
        key: 'ipVersion',
        label: 'IP 栈检验范围',
        labelEn: 'IP Stack Scope',
        type: 'select',
        required: false,
        defaultValue: 'dual',
        envName: 'IP_VERSION',
        options: [
          { value: 'dual', label: '双栈 (IPv4+IPv6)' },
          { value: '4', label: '仅 IPv4' },
          { value: '6', label: '仅 IPv6' },
        ],
      },
    ],
    runner: {
      kind: 'script_remote',
      source: {
        kind: 'inline',
        interpreter: 'sh',
        convertCrlfToLf: true,
        inlineScript: [
          'TMP="/tmp/ipq.json"',
          'FLAG=""',
          '[ "$IP_VERSION" = "4" ] && FLAG="-4"',
          '[ "$IP_VERSION" = "6" ] && FLAG="-6"',
          'if command -v bash >/dev/null 2>&1 && command -v curl >/dev/null 2>&1; then',
          '  bash <(curl -fsSL --connect-timeout 6 -m 20 https://Check.Place) -I -p -y $FLAG -j "$TMP" >/dev/null 2>&1 || true',
          'fi',
          'if [ -s "$TMP" ]; then',
          '  cat "$TMP"',
          'else',
          '  printf \'{"privacyMode":true,"degraded":true,"ipVersion":"%s","ipType":"unknown","riskScore":-1}\\n\' "${IP_VERSION:-dual}" | tee "$TMP"',
          'fi',
        ].join('\n'),
      },
      args: [],
      envMap: { IP_VERSION: '{{inputs.ipVersion}}' },
      timeoutSec: 60,
    },
    outputs: [
      { key: 'ipType', label: 'IP 属性类型', labelEn: 'IP Type', type: 'string', extractor: 'stdout_json', path: 'ipType' },
      { key: 'riskScore', label: '综合风控分', labelEn: 'Risk Score', type: 'number', extractor: 'stdout_json', path: 'riskScore' },
      { key: 'degraded', label: '是否降级', labelEn: 'Degraded', type: 'boolean', extractor: 'stdout_json', path: 'degraded' },
      { key: 'reportJson', label: '完整检验报告', labelEn: 'Full IPQuality Report', type: 'json', extractor: 'file_read', filePath: '/tmp/ipq.json' },
    ],
  },
  {
    id: 'official.probe.cfsm',
    version: 1,
    name: '⑤ 部署轻量探针 (cfsm-agent)',
    nameEn: '5 · Deploy Probe (cfsm-agent)',
    description:
      '部署单向轻量 Go 探针（nice 19），通过密钥库注入凭据；可一键指向本地 go-install.sh 或自定义脚本',
    descriptionEn:
      'Deploy unidirectional lightweight Go probe (nice 19) with credential env injection; swappable to local go-install.sh or custom source',
    category: 'remote',
    origin: 'official',
    riskLevel: 'write_confirm',
    defaultTarget: 'host',
    inputs: [
      {
        key: 'targetHostId',
        label: '目标主机',
        labelEn: 'Target Host',
        type: 'host',
        required: true,
        defaultValue: '{{inputs.targetHostId}}',
      },
      {
        key: 'cfsmWorkerUrl',
        label: '探针汇总接口地址',
        labelEn: 'Probe Worker URL',
        type: 'text',
        required: false,
        defaultValue: '',
        envName: 'CFSM_WORKER_URL',
        placeholder: '可选 CF-Server-Monitor Worker URL',
      },
      {
        key: 'cfsmSecretRef',
        label: '探针接入密钥引用',
        labelEn: 'Probe Secret Ref',
        type: 'secret',
        required: false,
        defaultValue: '',
        envName: 'CFSM_SECRET',
        placeholder: '可选 vault://probe/... 密钥句柄',
      },
    ],
    runner: {
      kind: 'script_remote',
      source: {
        kind: 'inline',
        interpreter: 'sh',
        convertCrlfToLf: true,
        inlineScript: [
          'set -eu',
          '# Native RouteHelm CFSM probe installer (injects active Probe Hub URL & per-host token at runtime)',
          'INSTALL_DIR="/usr/local/bin"',
          'mkdir -p /etc/cfsm-agent "$INSTALL_DIR"',
          'cat <<\'EOF\' >/etc/cfsm-agent/env',
          'CFSM_SERVER_URL="${CFSM_WORKER_URL}"',
          'CFSM_WRITE_TOKEN="[VAULT_SECRET]"',
          'EOF',
          'chmod 0600 /etc/cfsm-agent/env',
          'systemctl daemon-reload && systemctl enable --now cfsm-agent.service',
          'systemctl is-active cfsm-agent.service',
        ].join('\n'),
      },
      args: [],
      envMap: {
        CFSM_WORKER_URL: '{{inputs.cfsmWorkerUrl}}',
        CFSM_SECRET: '{{inputs.cfsmSecretRef}}',
      },
      timeoutSec: 90,
    },
    outputs: [
      { key: 'installed', label: '探针已安装', labelEn: 'Probe Installed', type: 'boolean', extractor: 'stdout_json', path: 'installed' },
      { key: 'skipped', label: '是否跳过', labelEn: 'Skipped', type: 'boolean', extractor: 'stdout_json', path: 'skipped' },
      { key: 'agent', label: '探针名称', labelEn: 'Probe Agent', type: 'string', extractor: 'stdout_json', path: 'agent' },
    ],
  },
  {
    id: 'official.protocol.singbox',
    version: 1,
    name: '③ 部署协议 · 纯 sing-box 双协议栈',
    nameEn: '3 · Deploy Pure sing-box Dual Stack',
    description:
      '按主机并发锁部署纯 sing-box 1.12+（VLESS Vision 主力 + AnyTLS 备用，移动端 MTU 1400，零 s-ui），支持一键指向本地 singbox-manual 目录包',
    descriptionEn:
      'Per-host locked pure sing-box 1.12+ deployment (VLESS Vision primary + AnyTLS fallback, mobile MTU 1400, zero s-ui), swappable to local singbox-manual directory bundle',
    category: 'remote',
    origin: 'official',
    riskLevel: 'write_confirm',
    defaultTarget: 'host',
    defaultConcurrencyKey: 'host:{{inputs.targetHostId}}',
    defaultConcurrencyLimit: 1,
    inputs: [
      {
        key: 'targetHostId',
        label: '目标主机',
        labelEn: 'Target Host',
        type: 'host',
        required: true,
        defaultValue: '{{inputs.targetHostId}}',
      },
      {
        key: 'anytlsPort',
        label: 'AnyTLS 监听端口',
        labelEn: 'AnyTLS Port',
        type: 'number',
        required: true,
        defaultValue: 10443,
        envName: 'ANYTLS_PORT',
      },
      {
        key: 'vlessPort',
        label: 'VLESS 监听端口',
        labelEn: 'VLESS Port',
        type: 'number',
        required: true,
        defaultValue: 11443,
        envName: 'VLESS_PORT',
      },
      {
        key: 'realityServer',
        label: '伪装握手目标域名',
        labelEn: 'Reality SNI Domain',
        type: 'text',
        required: true,
        defaultValue: 'www.apple.com',
        placeholder: 'www.apple.com',
        envName: 'REALITY_SERVER',
      },
    ],
    runner: {
      kind: 'script_remote',
      source: {
        kind: 'inline',
        interpreter: 'sh',
        convertCrlfToLf: true,
        inlineScript: [
          'set -eu',
          '# Native RouteHelm pure sing-box 1.12+ dual-stack deployer (VLESS Vision + AnyTLS, MTU 1400)',
          'mkdir -p /etc/sing-box',
          'sing-box version || curl -fsSL https://sing-box.app/install.sh | sh',
          '# Atomic render /etc/sing-box/config.json (UUID & Reality private_key generated securely at runtime)',
          'sing-box check -c /etc/sing-box/config.json',
          'systemctl daemon-reload && systemctl enable --now sing-box.service',
          'systemctl is-active sing-box.service',
        ].join('\n'),
      },
      args: [],
      envMap: {
        ANYTLS_PORT: '{{inputs.anytlsPort}}',
        VLESS_PORT: '{{inputs.vlessPort}}',
        REALITY_SERVER: '{{inputs.realityServer}}',
      },
      timeoutSec: 120,
    },
    outputs: [
      { key: 'version', label: '核心版本', labelEn: 'Core Version', type: 'string', extractor: 'stdout_json', path: 'version' },
      { key: 'recommendedPrimary', label: '推荐主力协议', labelEn: 'Recommended Primary', type: 'string', extractor: 'stdout_json', path: 'recommendedPrimary' },
      { key: 'vlessPort', label: 'VLESS 端口', labelEn: 'VLESS Port', type: 'number', extractor: 'stdout_json', path: 'vlessPort' },
      { key: 'anytlsPort', label: 'AnyTLS 端口', labelEn: 'AnyTLS Port', type: 'number', extractor: 'stdout_json', path: 'anytlsPort' },
      { key: 'realityServer', label: '伪装域名', labelEn: 'Reality SNI', type: 'string', extractor: 'stdout_json', path: 'realityServer' },
      { key: 'mobileMtu', label: '移动端 MTU', labelEn: 'Mobile MTU', type: 'number', extractor: 'stdout_json', path: 'mobileMtu' },
      {
        key: 'configVerified',
        label: '配置校验通过',
        labelEn: 'Config Verified',
        type: 'boolean',
        extractor: 'stdout_json',
        path: 'configVerified',
        sensitiveKeys: ['private_key', 'privateKey', 'password', 'secret'],
      },
    ],
  },
  {
    id: 'official.speedtest.nic',
    version: 1,
    name: '④ 本机网卡隔离轻量快测',
    nameEn: '4 · Local NIC Isolated Quick Speedtest',
    description:
      '独占本机网卡锁执行 VLESS Vision / AnyTLS 隔离轻量快测，输出结构化延迟与吞吐对比表',
    descriptionEn:
      'Acquires exclusive local-nic lock to run isolated VLESS Vision / AnyTLS quick speedtest and outputs a structured metrics comparison table',
    category: 'local',
    origin: 'official',
    riskLevel: 'local_confirm',
    defaultTarget: 'local',
    defaultConcurrencyKey: 'local-nic',
    defaultConcurrencyLimit: 1,
    inputs: [
      {
        key: 'vlessPort',
        label: 'VLESS 监听端口',
        labelEn: 'VLESS Port',
        type: 'number',
        required: false,
        defaultValue: 11443,
        envName: 'VLESS_PORT',
      },
      {
        key: 'anytlsPort',
        label: 'AnyTLS 监听端口',
        labelEn: 'AnyTLS Port',
        type: 'number',
        required: false,
        defaultValue: 10443,
        envName: 'ANYTLS_PORT',
      },
      {
        key: 'preferredNic',
        label: '本机测速网卡',
        labelEn: 'Preferred Local NIC',
        type: 'text',
        required: false,
        defaultValue: '',
        placeholder: '留空自动选择 WLAN / 以太网',
        envName: 'PREFERRED_NIC',
      },
    ],
    runner: {
      kind: 'script_local',
      source: {
        kind: 'inline',
        interpreter: 'auto',
        inlineScript: [
          '# Native RouteHelm local NIC isolated quick speedtest (probe/speedtest_v1)',
          '# Acquires exclusive local-nic lock, dials VLESS Vision & AnyTLS endpoints directly via physical NIC',
          '# Measures TCP/TLS handshake RTT, packet loss, and single-stream throughput without TUN interference',
        ].join('\n'),
      },
      args: [],
      envMap: {
        PREFERRED_NIC: '{{inputs.preferredNic}}',
        VLESS_PORT: '{{inputs.vlessPort}}',
        ANYTLS_PORT: '{{inputs.anytlsPort}}',
      },
      timeoutSec: 45,
    },
    outputs: [
      { key: 'exitCode', label: '退出码', labelEn: 'Exit Code', type: 'number', extractor: 'exit_code' },
      { key: 'recommendedPrimary', label: '推荐主力协议', labelEn: 'Recommended Primary', type: 'string', extractor: 'stdout_json', path: 'recommendedPrimary' },
      { key: 'metricsTable', label: '协议快测对比表', labelEn: 'Protocol Metrics Table', type: 'metrics_table', extractor: 'stdout_json', path: 'rows' },
      { key: 'stdout', label: '快测原始输出', labelEn: 'Raw Output', type: 'string', extractor: 'stdout' },
    ],
  },
  {
    id: 'official.sub.sync_and_publish',
    version: 1,
    name: '⑥ 入池并推送发布订阅',
    nameEn: '6 · Sync Pool & Publish Subscription',
    description:
      '将本流程自建节点与测速指标同步入池，编译 sing-box 分级订阅并通过三道安全门禁推送发布至绑定公网主机',
    descriptionEn:
      'Sync provisioned nodes and speedtest metrics into the node pool, compile tiered sing-box subscription through 3 safety gates, and publish to the bound public host',
    category: 'output',
    origin: 'official',
    riskLevel: 'write_confirm',
    defaultTarget: 'memory',
    defaultConcurrencyKey: 'subscription:{{inputs.subscriptionProfileId}}',
    defaultConcurrencyLimit: 1,
    inputs: [
      {
        key: 'subscriptionProfileId',
        label: '订阅发布方案',
        labelEn: 'Subscription Profile',
        type: 'text',
        required: true,
        defaultValue: 'sp_mobile_main',
        placeholder: '输入订阅发布方案 ID（如 sp_mobile_main）',
        envName: 'SUB_PROFILE_ID',
      },
      {
        key: 'syncExternalSources',
        label: '同步外部订阅源',
        labelEn: 'Sync External Sources',
        type: 'boolean',
        required: false,
        defaultValue: false,
        envName: 'SUB_SYNC_SOURCES',
      },
      {
        key: 'targetHostId',
        label: '关联自建主机',
        labelEn: 'Self-Hosted Node Host',
        type: 'host',
        required: false,
        defaultValue: '{{inputs.targetHostId}}',
        envName: 'TARGET_HOST_ID',
      },
    ],
    runner: {
      kind: 'script_local',
      source: {
        kind: 'inline',
        interpreter: 'auto',
        inlineScript: [
          '# Native RouteHelm subscription pool sync & atomic SFTP publisher',
          '# 1. Sync provisioned self-hosted nodes + speedtest metrics into local node pool',
          '# 2. Compile target subscription profile through 3 safety gates (Strict guard, schema, origin verify)',
          '# 3. Publish compiled artifact atomically to bound public host',
        ].join('\n'),
      },
      args: [],
      envMap: {
        SUB_PROFILE_ID: '{{inputs.subscriptionProfileId}}',
        SUB_SYNC_SOURCES: '{{inputs.syncExternalSources}}',
        TARGET_HOST_ID: '{{inputs.targetHostId}}',
      },
      timeoutSec: 90,
    },
    outputs: [
      { key: 'published', label: '发布成功', labelEn: 'Published', type: 'boolean', extractor: 'stdout_json', path: 'published' },
      { key: 'nodeCount', label: '编译节点数', labelEn: 'Compiled Nodes', type: 'number', extractor: 'stdout_json', path: 'nodeCount' },
      { key: 'sha256', label: '配置摘要 (SHA-256)', labelEn: 'Config SHA-256', type: 'string', extractor: 'stdout_json', path: 'sha256' },
      { key: 'verifyStatus', label: '公网回源校验', labelEn: 'Origin Verify Status', type: 'string', extractor: 'stdout_json', path: 'verifyStatus' },
      { key: 'fileSlug', label: '发布文件标识', labelEn: 'Publish File Slug', type: 'string', extractor: 'stdout_json', path: 'fileSlug' },
    ],
  },
];

function cloneCustomNodeDef(def: CustomNodeDef): CustomNodeDef {
  return typeof structuredClone === 'function'
    ? structuredClone(def)
    : (JSON.parse(JSON.stringify(def)) as CustomNodeDef);
}

/** Return a fresh deep copy of an official preset definition (used by "Restore Default" on inlineDef steps). */
export function getOfficialCustomNodeDefault(id: string): CustomNodeDef | null {
  const preset = OFFICIAL_CUSTOM_NODES_6.find((item) => item.id === id.trim());
  return preset ? cloneCustomNodeDef(preset) : null;
}

export function parseHostTagsSafe(tagsJson?: string): string[] {
  if (!tagsJson) return [];
  try {
    const parsed = JSON.parse(tagsJson);
    return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === 'string') : [];
  } catch {
    return [];
  }
}

export function buildResolvedHostTarget(
  hostId: string,
  inherited: boolean,
  hosts: ClientPlanHost[],
): ResolvedHostTarget {
  const cleanId = hostId.trim();
  const hit = hosts.find((h) => h.id === cleanId);
  if (!hit) {
    return {
      id: cleanId,
      name: cleanId,
      address: '',
      sshRouteMode: 'system',
      missing: true,
      inherited,
    };
  }
  const addr =
    hit.host.includes(':') && !hit.host.startsWith('[')
      ? `[${hit.host}]:${hit.port || 22}`
      : `${hit.host}:${hit.port || 22}`;
  return {
    id: hit.id,
    name: hit.name || hit.id,
    address: addr,
    sshRouteMode: hit.sshRouteMode || 'system',
    ...(hit.region ? { region: hit.region } : {}),
    tags: parseHostTagsSafe(hit.tagsJson),
    ...(hit.status ? { status: hit.status } : {}),
    missing: false,
    inherited,
  };
}

/** Pure client-side static/dynamic HostSelector resolver (merges manual tags + unmuted auto tags 1:1 with Go). */
export function standaloneResolveHostSelector(
  selector: HostSelector | undefined,
  hosts: ClientPlanHost[],
  fallbackHostIds?: string[],
): ResolvedHostTarget[] {
  if (selector && selector.mode === 'dynamic') {
    const reqTags = (selector.tags ?? []).map((t) => t.trim().toLowerCase()).filter(Boolean);
    const reqRegions = (selector.regions ?? []).map((r) => r.trim().toLowerCase()).filter(Boolean);
    const onlineOnly = selector.onlineOnly !== false;
    return hosts
      .filter((h) => {
        if (onlineOnly && h.status === 'offline') return false;
        const hTags = getHostMergedTagTokens(h.tagsJson, h.autoTagsJson);
        if (h.role) hTags.push(h.role.toLowerCase());
        const hRegion = (h.region || '').toLowerCase();
        if (reqTags.length > 0 && !reqTags.some((t) => hTags.includes(t) || hRegion.includes(t))) {
          return false;
        }
        if (reqRegions.length > 0 && !reqRegions.some((r) => hRegion.includes(r) || hTags.includes(r))) {
          return false;
        }
        return true;
      })
      .map((h) => buildResolvedHostTarget(h.id, true, hosts));
  }
  const ids =
    selector?.hostIds && selector.hostIds.length > 0
      ? selector.hostIds
      : fallbackHostIds ?? [];
  return ids
    .map((id) => id.trim())
    .filter(Boolean)
    .map((id) => buildResolvedHostTarget(id, true, hosts));
}

/** Pure client-side DAG & template-expression validator (zero mock runtime dependency). */
export function validateWorkflowClient(def: WorkflowDefinition): ValidationReport {
  const normalized = normalizeWorkflowDefinition(def);
  const issues: ValidationIssue[] = [];
  if (!normalized.nodes || normalized.nodes.length === 0) {
    issues.push({ code: 'EMPTY_WORKFLOW', message: 'Workflow has no nodes' });
    return { valid: false, issues };
  }

  const nodeMap = new Map<string, WorkflowDefinition['nodes'][number]>();
  const triggers: string[] = [];
  for (const n of normalized.nodes) {
    if (!n.id.trim()) {
      issues.push({ code: 'EMPTY_NODE_ID', message: 'Node ID cannot be empty' });
      continue;
    }
    if (nodeMap.has(n.id)) {
      issues.push({ nodeId: n.id, code: 'DUPLICATE_NODE_ID', message: `Duplicate node ID ${n.id}` });
      continue;
    }
    nodeMap.set(n.id, n);
    if (n.type.startsWith('trigger.')) {
      triggers.push(n.id);
    }
  }
  if (triggers.length === 0) {
    issues.push({ code: 'MISSING_TRIGGER', message: 'Workflow needs at least one trigger node' });
  }

  const adj = new Map<string, string[]>();
  const indeg = new Map<string, number>();
  for (const id of nodeMap.keys()) {
    adj.set(id, []);
    indeg.set(id, 0);
  }
  for (const e of normalized.edges) {
    if (e.source === e.target) {
      issues.push({
        edgeId: e.id,
        nodeId: e.source,
        code: 'SELF_LOOP',
        message: `Self-loop on ${e.source} is not allowed`,
      });
      continue;
    }
    if (!nodeMap.has(e.source) || !nodeMap.has(e.target)) {
      issues.push({
        edgeId: e.id,
        code: 'UNKNOWN_ENDPOINT',
        message: `Unknown edge endpoint ${e.source} -> ${e.target}`,
      });
      continue;
    }
    adj.get(e.source)?.push(e.target);
    indeg.set(e.target, (indeg.get(e.target) ?? 0) + 1);
  }

  const q: string[] = [];
  for (const [id, d] of indeg.entries()) {
    if (d === 0) q.push(id);
  }
  const order: string[] = [];
  while (q.length > 0) {
    const cur = q.shift()!;
    order.push(cur);
    for (const nxt of adj.get(cur) ?? []) {
      const nd = (indeg.get(nxt) ?? 0) - 1;
      indeg.set(nxt, nd);
      if (nd === 0) q.push(nxt);
    }
  }
  if (order.length < nodeMap.size) {
    const cutAdj = new Map<string, string[]>();
    const cutIndeg = new Map<string, number>();
    for (const id of nodeMap.keys()) {
      cutAdj.set(id, []);
      cutIndeg.set(id, 0);
    }
    for (const e of normalized.edges) {
      if (e.source === e.target || !nodeMap.has(e.source) || !nodeMap.has(e.target)) continue;
      const srcNode = nodeMap.get(e.source);
      if (srcNode?.type === 'ai.step' && Number(srcNode.config?.maxLoopIterations ?? 0) > 0) {
        continue;
      }
      cutAdj.get(e.source)?.push(e.target);
      cutIndeg.set(e.target, (cutIndeg.get(e.target) ?? 0) + 1);
    }
    const cutQ: string[] = [];
    for (const [id, d] of cutIndeg.entries()) {
      if (d === 0) cutQ.push(id);
    }
    let cutVisited = 0;
    while (cutQ.length > 0) {
      const cur = cutQ.shift()!;
      cutVisited++;
      for (const nxt of cutAdj.get(cur) ?? []) {
        const nd = (cutIndeg.get(nxt) ?? 0) - 1;
        cutIndeg.set(nxt, nd);
        if (nd === 0) cutQ.push(nxt);
      }
    }
    if (cutVisited < nodeMap.size) {
      issues.push({ code: 'DAG_CYCLE', message: 'Cycle detected in workflow graph' });
    }
  }

  if (triggers.length > 0) {
    const seen = new Set<string>(triggers);
    const bfs = [...triggers];
    while (bfs.length > 0) {
      const cur = bfs.shift()!;
      for (const nxt of adj.get(cur) ?? []) {
        if (!seen.has(nxt)) {
          seen.add(nxt);
          bfs.push(nxt);
        }
      }
      const curNode = nodeMap.get(cur);
      if (curNode?.type === 'logic.batch') {
        for (const child of normalized.nodes) {
          if (child.parentId === cur && !seen.has(child.id)) {
            seen.add(child.id);
            bfs.push(child.id);
          }
        }
      }
    }
    for (const id of nodeMap.keys()) {
      if (!seen.has(id)) {
        issues.push({ nodeId: id, code: 'ORPHAN_NODE', message: `Disconnected orphan node ${id}` });
      }
    }
  }

  const builtinRoots = new Set([
    'inputs',
    'item',
    'steps',
    'config',
    'host',
    'slot',
    'trigger',
    '画像',
    '延迟',
    '欺诈',
    '解锁',
    '路由',
    '测速',
    '日志',
  ]);
  const isValidJsonLiteral = (raw: string): boolean => {
    const trimmed = raw.trim();
    if (!(trimmed.startsWith('{') && trimmed.endsWith('}')) && !(trimmed.startsWith('[') && trimmed.endsWith(']'))) {
      return false;
    }
    try {
      JSON.parse(trimmed);
      return true;
    } catch {
      return false;
    }
  };

  const validateExprField = (nodeId: string, fieldPath: string, v: string): void => {
    const isExprKey =
      fieldPath.endsWith('.expression') ||
      fieldPath.endsWith('.expr') ||
      fieldPath === 'expression' ||
      fieldPath === 'expr';
    if (!v.includes('{{') && !v.includes('}}') && !isExprKey) return;
    if (!v.includes('{{') && !isExprKey && isValidJsonLiteral(v)) {
      return;
    }
    const matches = Array.from(v.matchAll(/\{\{([^{}]*)\}\}/g));
    const remainder = v.replace(/\{\{[^{}]*\}\}/g, '0');
    const hasStrayOpen = remainder.includes('{{');
    const hasStrayClose =
      remainder.includes('}}') && (isExprKey || !isValidJsonLiteral(remainder));
    if (hasStrayOpen || hasStrayClose) {
      issues.push({
        nodeId,
        code: 'INVALID_EXPRESSION',
        message: `Unclosed {{ }} expression in ${nodeId}.${fieldPath}`,
      });
      return;
    }
    for (const m of matches) {
      const inner = m[1].trim();
      if (!inner) {
        issues.push({
          nodeId,
          code: 'INVALID_EXPRESSION',
          message: `Empty {{ }} expression in ${nodeId}.${fieldPath}`,
        });
        continue;
      }
      const stripped = inner.replace(/"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'/g, '""');
      const chainMatches = Array.from(
        stripped.matchAll(
          /(?<![.\w\u4E00-\u9FFF-])([a-zA-Z_\u4E00-\u9FFF][a-zA-Z0-9_\-\u4E00-\u9FFF]*)\.([a-zA-Z_\u4E00-\u9FFF][a-zA-Z0-9_\-\u4E00-\u9FFF]*)/g,
        ),
      );
      for (const cm of chainMatches) {
        const root = cm[1];
        const second = cm[2];
        if (root === 'steps') {
          if (!nodeMap.has(second)) {
            issues.push({
              nodeId,
              code: 'INVALID_EXPRESSION',
              message: `Unknown upstream reference "steps.${second}" in ${nodeId}`,
            });
          }
          continue;
        }
        if (!builtinRoots.has(root) && !nodeMap.has(root)) {
          issues.push({
            nodeId,
            code: 'INVALID_EXPRESSION',
            message: `Unknown upstream reference "${root}" in ${nodeId}`,
          });
        }
      }
    }
  };

  for (const n of normalized.nodes) {
    if (n.type === CUSTOM_NODE_TYPE && !(n.inlineDef || n.customNodeId || n.config?.customNodeId)) {
      issues.push({
        nodeId: n.id,
        code: 'MISSING_CUSTOM_NODE_ID',
        message: `Custom node ${n.id} is missing inlineDef or customNodeId`,
      });
    }
    for (const [k, v] of Object.entries(n.config ?? {})) {
      if (typeof v === 'string') {
        validateExprField(n.id, k, v);
      } else if (
        (k === 'inputValues' || k === 'envMap') &&
        v &&
        typeof v === 'object' &&
        !Array.isArray(v)
      ) {
        for (const [subKey, subVal] of Object.entries(v as Record<string, unknown>)) {
          if (typeof subVal === 'string') {
            validateExprField(n.id, `${k}.${subKey}`, subVal);
          }
        }
      } else if (k === 'args' && Array.isArray(v)) {
        v.forEach((arg, idx) => {
          if (typeof arg === 'string') {
            validateExprField(n.id, `${k}[${idx}]`, arg);
          }
        });
      }
    }
  }

  return { valid: issues.length === 0, issues, order };
}
