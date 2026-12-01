import {
  ATOMIC_BLOCKS,
  CUSTOM_NODE_TYPE,
  extractOutputValueByPath,
  flattenOutputKeys,
  getHostMergedTagTokens,
  normalizeWorkflowDefinition,
  normalizeWorkflowNode,
  type ArtifactSpec,
  type BlockMeta,
  type CustomNodeDef,
  type DistillWorkflowRequest,
  type DistillWorkflowResult,
  type GenerateStepDraft,
  type GenerateStepRequest,
  type HostSelector,
  type LocalScriptMeta,
  type OfficialTemplateMeta,
  type PreFlightCheckItem,
  type PreviewStepPlanRequest,
  type PreviewWorkflowPlanRequest,
  type ResolvedHostTarget,
  type RunDetail,
  type StepExecutionPlan,
  type StepLogStreamChunk,
  type TestStepRequest,
  type TestStepResult,
  type TrustOverview,
  type TrustStepSummary,
  type ValidationIssue,
  type ValidationReport,
  type WorkflowApprovalRequest,
  type WorkflowArtifact,
  type WorkflowDefinition,
  type WorkflowEdge,
  type WorkflowInputField,
  type WorkflowNode,
} from './workflow-types';

/** Wave 16 Plan A: 12 atomic multi-target workflow nodes. */
export const STANDALONE_BLOCKS_12: BlockMeta[] = ATOMIC_BLOCKS;

/** @deprecated Legacy alias preserved during Wave 16 test migration. */
export const STANDALONE_BLOCKS_27: BlockMeta[] = ATOMIC_BLOCKS;

/** Wave 19/20 Direction A: 6 Official Transparent Preset Custom Nodes (1:1 parity with Go internal/workflow/custom_nodes.go). */
export const STANDALONE_CUSTOM_NODES_6: CustomNodeDef[] = [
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
    name: '③ 部署轻量探针 (cfsm-agent)',
    nameEn: '3 · Deploy Probe (cfsm-agent)',
    description:
      '部署单向轻量 Go 探针（nice 19），通过密钥库注入凭据；可一键指向本地 go-install.sh 或自定义脚本',
    descriptionEn:
      'Deploy unidirectional lightweight Go probe (nice 19) with Vault env injection; swappable to local go-install.sh or custom source',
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
    name: '④ 部署协议 · 纯 sing-box 双协议栈',
    nameEn: '4 · Deploy Pure sing-box Dual Stack',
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
    name: '⑤ 本机网卡隔离轻量快测',
    nameEn: '5 · Local NIC Isolated Quick Speedtest',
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

/** @deprecated Legacy alias preserved for Wave 19 test compatibility (now contains all 6 official preset custom nodes). */
export const STANDALONE_CUSTOM_NODES_5: CustomNodeDef[] = STANDALONE_CUSTOM_NODES_6;

// Standalone in-memory Custom Node Registry (browser-only / Vitest fallback when Wails backend is absent)
let standaloneCustomNodesStore: Map<string, CustomNodeDef> | null = null;

function cloneCustomNode(def: CustomNodeDef): CustomNodeDef {
  return JSON.parse(JSON.stringify(def)) as CustomNodeDef;
}

function ensureStandaloneCustomNodesStore(): Map<string, CustomNodeDef> {
  if (!standaloneCustomNodesStore) {
    standaloneCustomNodesStore = new Map();
    const now = new Date().toISOString();
    for (const preset of STANDALONE_CUSTOM_NODES_6) {
      standaloneCustomNodesStore.set(preset.id, {
        ...cloneCustomNode(preset),
        createdAt: preset.createdAt || now,
        updatedAt: preset.updatedAt || now,
      });
    }
  }
  return standaloneCustomNodesStore;
}

function sanitizeCustomNodeSlug(raw: string): string {
  const cleaned = raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/\.{2,}/g, '.')
    .replace(/^[._-]+|[._-]+$/g, '');
  return cleaned || `custom.node-${Date.now().toString(36)}`;
}

export function standaloneListCustomNodes(): CustomNodeDef[] {
  const store = ensureStandaloneCustomNodesStore();
  return Array.from(store.values()).map(cloneCustomNode);
}

export function standaloneGetCustomNode(id: string): CustomNodeDef | null {
  const store = ensureStandaloneCustomNodesStore();
  const hit = store.get(id.trim());
  return hit ? cloneCustomNode(hit) : null;
}

export function standaloneSaveCustomNode(def: CustomNodeDef): CustomNodeDef {
  const store = ensureStandaloneCustomNodesStore();
  const id = sanitizeCustomNodeSlug(def.id || def.name || 'custom.node');
  const existing = store.get(id);
  const now = new Date().toISOString();
  const saved: CustomNodeDef = {
    ...cloneCustomNode(def),
    id,
    version: Math.max(1, Number(def.version) || 1),
    name: (def.name || id).trim(),
    origin: existing?.origin === 'official' ? 'official' : def.origin || 'user',
    inputs: Array.isArray(def.inputs) ? def.inputs : [],
    outputs: Array.isArray(def.outputs) ? def.outputs : [],
    createdAt: existing?.createdAt || def.createdAt || now,
    updatedAt: now,
  };
  store.set(id, saved);
  return cloneCustomNode(saved);
}

export function standaloneDeleteCustomNode(id: string): void {
  const store = ensureStandaloneCustomNodesStore();
  const key = id.trim();
  const existing = store.get(key);
  if (!existing) return;
  if (existing.origin === 'official') {
    throw new Error(`Official preset node "${key}" cannot be deleted; use Reset to restore defaults.`);
  }
  store.delete(key);
}

export function standaloneDuplicateCustomNode(id: string, newName?: string): CustomNodeDef {
  const store = ensureStandaloneCustomNodesStore();
  const src = store.get(id.trim());
  if (!src) {
    throw new Error(`Custom node not found: ${id}`);
  }
  const baseSlug = sanitizeCustomNodeSlug(
    src.id.replace(/^official\./, 'custom.').replace(/-copy-\d+$/, ''),
  );
  let seq = 1;
  let candidateId = `${baseSlug}-copy-${seq}`;
  while (store.has(candidateId)) {
    seq += 1;
    candidateId = `${baseSlug}-copy-${seq}`;
  }
  const now = new Date().toISOString();
  const copy: CustomNodeDef = {
    ...cloneCustomNode(src),
    id: candidateId,
    name: (newName && newName.trim()) || `${src.name} (Copy)`,
    nameEn: src.nameEn ? `${src.nameEn} (Copy)` : undefined,
    origin: 'user',
    createdAt: now,
    updatedAt: now,
  };
  store.set(candidateId, copy);
  return cloneCustomNode(copy);
}

export function standaloneResetOfficialCustomNode(id: string): CustomNodeDef {
  const store = ensureStandaloneCustomNodesStore();
  const preset = STANDALONE_CUSTOM_NODES_6.find((item) => item.id === id.trim());
  if (!preset) {
    throw new Error(`No official preset definition found for "${id}"`);
  }
  const now = new Date().toISOString();
  const restored: CustomNodeDef = {
    ...cloneCustomNode(preset),
    createdAt: now,
    updatedAt: now,
  };
  store.set(restored.id, restored);
  return cloneCustomNode(restored);
}

/** Return a fresh deep copy of an official preset definition (used by "Restore Default" on inlineDef steps). */
export function getOfficialCustomNodeDefault(id: string): CustomNodeDef | null {
  const preset = STANDALONE_CUSTOM_NODES_6.find((item) => item.id === id.trim());
  return preset ? cloneCustomNode(preset) : null;
}

export function standaloneImportCustomNodeJSON(rawJson: string): CustomNodeDef {
  let parsed: unknown;
  try {
    parsed = JSON.parse(rawJson);
  } catch {
    throw new Error('Invalid JSON format for custom node definition');
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error('Custom node JSON must be an object');
  }
  const raw = parsed as Partial<CustomNodeDef>;
  if (!raw.name || !String(raw.name).trim()) {
    throw new Error('Custom node JSON requires a non-empty "name" field');
  }
  if (!raw.runner || !raw.runner.kind) {
    throw new Error('Custom node JSON requires a valid "runner.kind"');
  }
  const store = ensureStandaloneCustomNodesStore();
  let candidateId = sanitizeCustomNodeSlug(raw.id || raw.name);
  if (candidateId.startsWith('official.')) {
    candidateId = candidateId.replace(/^official\./, 'custom.');
  }
  if (store.has(candidateId) && store.get(candidateId)?.origin === 'official') {
    candidateId = `custom.${candidateId}`;
  }
  const imported: CustomNodeDef = {
    id: candidateId,
    version: Math.max(1, Number(raw.version) || 1),
    name: String(raw.name).trim(),
    ...(raw.nameEn ? { nameEn: String(raw.nameEn).trim() } : {}),
    description: String(raw.description ?? '').trim(),
    ...(raw.descriptionEn ? { descriptionEn: String(raw.descriptionEn).trim() } : {}),
    category: raw.category || 'custom',
    origin: raw.origin === 'agent' ? 'agent' : 'user',
    riskLevel: raw.riskLevel || 'write_confirm',
    defaultTarget: raw.defaultTarget || 'host',
    ...(raw.defaultConcurrencyKey ? { defaultConcurrencyKey: raw.defaultConcurrencyKey } : {}),
    ...(typeof raw.defaultConcurrencyLimit === 'number'
      ? { defaultConcurrencyLimit: raw.defaultConcurrencyLimit }
      : {}),
    inputs: Array.isArray(raw.inputs) ? raw.inputs : [],
    runner: raw.runner,
    outputs: Array.isArray(raw.outputs) ? raw.outputs : [],
  };
  return standaloneSaveCustomNode(imported);
}

export function standaloneExportCustomNodeJSON(id: string): string {
  const found = standaloneGetCustomNode(id);
  if (!found) {
    throw new Error(`Custom node not found: ${id}`);
  }
  return JSON.stringify(found, null, 2);
}

function deterministicMockSha256(seed: string): string {
  let h1 = 0x6a09e667;
  let h2 = 0xbb67ae85;
  let h3 = 0x3c6ef372;
  let h4 = 0xa54ff53a;
  for (let i = 0; i < seed.length; i++) {
    const ch = seed.charCodeAt(i);
    h1 = Math.imul(h1 ^ ch, 2654435761) >>> 0;
    h2 = Math.imul(h2 ^ (ch + i), 2246822519) >>> 0;
    h3 = Math.imul(h3 ^ (ch * 31), 3266489917) >>> 0;
    h4 = Math.imul(h4 ^ (ch + 17), 668265263) >>> 0;
  }
  const chunk = (n: number) => n.toString(16).padStart(8, '0');
  return `${chunk(h1)}${chunk(h2)}${chunk(h3)}${chunk(h4)}${chunk(h1 ^ h3)}${chunk(h2 ^ h4)}${chunk(h1 ^ h4)}${chunk(h2 ^ h3)}`;
}

function detectInterpreterFromPath(scriptPath: string): LocalScriptMeta['detectedInterpreter'] {
  const lower = scriptPath.trim().toLowerCase();
  if (lower.endsWith('.ps1')) return 'pwsh';
  if (lower.endsWith('.py')) return 'python3';
  if (lower.endsWith('.js') || lower.endsWith('.mjs') || lower.endsWith('.cjs')) return 'node';
  if (lower.endsWith('.bash')) return 'bash';
  if (lower.endsWith('.sh')) return 'sh';
  return 'auto';
}

export function standaloneInspectLocalScriptMeta(path: string, isDir: boolean): LocalScriptMeta {
  const trimmed = path.trim();
  if (!trimmed) {
    return {
      path: '',
      isDir,
      exists: false,
      sizeBytes: 0,
      sha256: '',
      fileCount: 0,
      previewLines: [],
      detectedInterpreter: 'auto',
      error: 'Path is empty',
    };
  }
  const interp = isDir ? 'sh' : detectInterpreterFromPath(trimmed);
  const sha = deterministicMockSha256(`${isDir ? 'dir' : 'file'}:${trimmed}`);
  return {
    path: trimmed,
    isDir,
    exists: true,
    sizeBytes: isDir ? 24_576 : 4_096,
    sha256: sha,
    fileCount: isDir ? 4 : 1,
    previewLines: isDir
      ? [
          `# Bundle directory: ${trimmed}`,
          'deploy.sh',
          'templates/config.json.tmpl',
          'lib/common.sh',
        ]
      : [
          interp === 'pwsh' ? '# PowerShell local script' : '#!/usr/bin/env sh',
          `# Standalone preview for ${trimmed}`,
          'set -eu',
        ],
    detectedInterpreter: interp,
  };
}

/** Wave 17: 4 rich editable official templates (incl. 5-step ①→⑤ deploy & read-only ①→② audit). */
export const STANDALONE_TEMPLATES_4: OfficialTemplateMeta[] = [
  {
    id: 'tpl-01-deploy-speedtest',
    code: '01',
    nameZh: '01 · 新机五步上线与隔离快测',
    nameEn: '01 · Five-Step Host Provisioning & Isolated Quick Speedtest',
    descZh:
      '按 ①基础验机 ➔ ②隐私验 IP ➔ ③纯 sing-box 双协议栈 ➔ ④本机网卡隔离快测 ➔ ⑤安装轻量探针与心跳验收 的极简线性五步流水线安全交付。',
    descEn:
      'Clean linear 5-step pipeline: host inspection, privacy-mode IPQuality, pure sing-box dual stack (AnyTLS + VLESS Vision), local-NIC isolated quick speedtest, and lightweight cfsm-agent probe with live heartbeat verification.',
    badgeZh: '五步上线',
    badgeEn: '5-Step Deploy',
    badgeTone: 'primary',
    definition: normalizeWorkflowDefinition({
      id: 'tpl-01-deploy-speedtest',
      version: 2,
      name: '01 · 新机五步上线与隔离快测',
      description:
        '清晰线性五步上线：①主机画像体检 ➔ ②隐私模式 IP 质量 ➔ ③纯 sing-box 双协议部署 ➔ ④本机网卡隔离快测 ➔ ⑤轻量探针安装与真实心跳验收（每步实时刷新主机自动标签）',
      isOfficial: true,
      templateId: 'tpl-01-deploy-speedtest',
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      inputsSchema: [
        { key: 'targetHostId', label: '目标主机', type: 'host', required: true, placeholder: '选择待上线主机' },
        { key: 'anytlsPort', label: 'AnyTLS 监听端口', type: 'number', required: true, defaultValue: 10443 },
        { key: 'vlessPort', label: 'VLESS 监听端口', type: 'number', required: true, defaultValue: 11443 },
        {
          key: 'realityServer',
          label: '伪装握手目标域名',
          type: 'text',
          required: true,
          defaultValue: 'www.apple.com',
          placeholder: 'www.apple.com',
        },
        {
          key: 'preferredNic',
          label: '本机测速网卡',
          type: 'text',
          required: false,
          defaultValue: '',
          placeholder: '留空自动选择 WLAN / 以太网',
        },
        {
          key: 'cfsmWorkerUrl',
          label: '探针汇总接口地址',
          type: 'text',
          required: false,
          defaultValue: '',
          placeholder: '可选探针中枢 URL（默认复用全局探针中枢）',
        },
        {
          key: 'cfsmSecretRef',
          label: '探针接入密钥引用',
          type: 'secret',
          required: false,
          defaultValue: '',
          placeholder: '可选 vault://probe/... 密钥句柄',
        },
        {
          key: 'skipProbeIfUnready',
          label: '中枢未就绪时跳过装探针',
          type: 'boolean',
          required: false,
          defaultValue: false,
        },
      ],
      nodes: [
        {
          id: 'trg_form',
          type: 'trigger.form',
          label: '表单参数启动',
          target: 'memory',
          position: { x: 40, y: 40 },
          ruleSummary: '目标主机 · 双协议端口 · 伪装域名 · 测速网卡 · 探针选项',
          config: {
            inputsSchema: [
              { key: 'targetHostId', label: '目标主机', type: 'host', required: true, placeholder: '选择待上线主机' },
              { key: 'anytlsPort', label: 'AnyTLS 监听端口', type: 'number', required: true, defaultValue: 10443 },
              { key: 'vlessPort', label: 'VLESS 监听端口', type: 'number', required: true, defaultValue: 11443 },
              {
                key: 'realityServer',
                label: '伪装握手目标域名',
                type: 'text',
                required: true,
                defaultValue: 'www.apple.com',
                placeholder: 'www.apple.com',
              },
              {
                key: 'preferredNic',
                label: '本机测速网卡',
                type: 'text',
                required: false,
                defaultValue: '',
                placeholder: '留空自动选择 WLAN / 以太网',
              },
              {
                key: 'cfsmWorkerUrl',
                label: '探针汇总接口地址',
                type: 'text',
                required: false,
                defaultValue: '',
                placeholder: '可选探针中枢 URL（默认复用全局探针中枢）',
              },
              {
                key: 'cfsmSecretRef',
                label: '探针接入密钥引用',
                type: 'secret',
                required: false,
                defaultValue: '',
                placeholder: '可选 vault://probe/... 密钥句柄',
              },
              {
                key: 'skipProbeIfUnready',
                label: '中枢未就绪时跳过装探针',
                type: 'boolean',
                required: false,
                defaultValue: false,
              },
            ],
          },
        },
        {
          id: 'step1_facts',
          type: CUSTOM_NODE_TYPE,
          customNodeId: 'official.host.facts',
          label: '① 验机获取基本信息',
          target: 'host',
          position: { x: 424, y: 40 },
          ruleSummary: '探测架构、服务管理器、公网出口、NAT 与 DNS，自动更新网络环境标签',
          config: {
            customNodeId: 'official.host.facts',
            hostRef: '{{inputs.targetHostId}}',
            targetHostId: '{{inputs.targetHostId}}',
            inputValues: {
              targetHostId: '{{inputs.targetHostId}}',
            },
            timeoutSec: 45,
            retries: 1,
          },
        },
        {
          id: 'step2_ipq',
          type: CUSTOM_NODE_TYPE,
          customNodeId: 'official.ip.quality',
          label: '② 隐私模式检验 IP 质量',
          target: 'host',
          position: { x: 808, y: 40 },
          ruleSummary: '隐私模式多源风控与流媒体/AI 解锁，自动写入 IP 属性/风控/解锁标签',
          config: {
            customNodeId: 'official.ip.quality',
            hostRef: '{{inputs.targetHostId}}',
            targetHostId: '{{inputs.targetHostId}}',
            ipVersion: 'dual',
            inputValues: {
              targetHostId: '{{inputs.targetHostId}}',
              ipVersion: 'dual',
            },
            timeoutSec: 60,
          },
          policy: { onFail: 'continue' },
        },
        {
          id: 'step3_singbox',
          type: CUSTOM_NODE_TYPE,
          customNodeId: 'official.protocol.singbox',
          label: '③ 部署纯 sing-box 双协议栈',
          target: 'host',
          position: { x: 40, y: 260 },
          concurrencyKey: 'host:{{inputs.targetHostId}}',
          concurrencyLimit: 1,
          ruleSummary: '按主机加锁幂等部署 AnyTLS + VLESS Vision，校验端口与配置有效',
          config: {
            customNodeId: 'official.protocol.singbox',
            hostRef: '{{inputs.targetHostId}}',
            targetHostId: '{{inputs.targetHostId}}',
            anytlsPort: '{{inputs.anytlsPort}}',
            vlessPort: '{{inputs.vlessPort}}',
            realityServer: '{{inputs.realityServer}}',
            inputValues: {
              targetHostId: '{{inputs.targetHostId}}',
              anytlsPort: '{{inputs.anytlsPort}}',
              vlessPort: '{{inputs.vlessPort}}',
              realityServer: '{{inputs.realityServer}}',
            },
            timeoutSec: 120,
          },
        },
        {
          id: 'step4_speed',
          type: CUSTOM_NODE_TYPE,
          customNodeId: 'official.speedtest.nic',
          label: '④ 本机网卡隔离快测',
          target: 'local',
          position: { x: 424, y: 260 },
          concurrencyKey: 'local-nic',
          concurrencyLimit: 1,
          ruleSummary: '绕过本机代理直连测速，自动写入高速/可用/偏慢档位标签',
          config: {
            customNodeId: 'official.speedtest.nic',
            preferredNic: '{{inputs.preferredNic}}',
            vlessPort: '{{inputs.vlessPort}}',
            anytlsPort: '{{inputs.anytlsPort}}',
            inputValues: {
              preferredNic: '{{inputs.preferredNic}}',
              vlessPort: '{{inputs.vlessPort}}',
              anytlsPort: '{{inputs.anytlsPort}}',
            },
            timeoutSec: 45,
          },
        },
        {
          id: 'step5_cfsm',
          type: CUSTOM_NODE_TYPE,
          customNodeId: 'official.probe.cfsm',
          label: '⑤ 安装轻量探针并验收心跳',
          target: 'host',
          position: { x: 808, y: 260 },
          ruleSummary: '前置亮灯检核中枢与目标机，部署 cfsm-agent 并等待首条真实心跳上线',
          config: {
            customNodeId: 'official.probe.cfsm',
            hostRef: '{{inputs.targetHostId}}',
            targetHostId: '{{inputs.targetHostId}}',
            cfsmWorkerUrl: '{{inputs.cfsmWorkerUrl}}',
            cfsmSecretRef: '{{inputs.cfsmSecretRef}}',
            skipProbeIfUnready: '{{inputs.skipProbeIfUnready}}',
            inputValues: {
              targetHostId: '{{inputs.targetHostId}}',
              cfsmWorkerUrl: '{{inputs.cfsmWorkerUrl}}',
              cfsmSecretRef: '{{inputs.cfsmSecretRef}}',
              skipProbeIfUnready: '{{inputs.skipProbeIfUnready}}',
            },
            timeoutSec: 90,
          },
        },
        {
          id: 'art_deliver',
          type: 'output.artifact',
          label: '输出离线二维码与上线交付包',
          target: 'memory',
          position: { x: 808, y: 480 },
          ruleSummary: '推荐 VLESS Vision 地址 · 离线二维码 · 验收报告',
          config: {
            artifacts: [
              {
                kind: 'url_copy',
                title: '推荐主力节点配置地址 (VLESS Vision)',
                subtitle: '默认推荐 VLESS Vision，规避晚高峰单流抖动',
                valueTemplate:
                  'vless://{{inputs.targetHostId}}@{{inputs.realityServer}}:{{inputs.vlessPort}}?encryption=none&flow=xtls-rprx-vision&security=reality&sni={{inputs.realityServer}}',
              },
              {
                kind: 'qr',
                title: '客户端离线导入二维码',
                subtitle: '本机离线生成 SVG，不上传任何外部服务',
                valueTemplate:
                  'vless://{{inputs.targetHostId}}@{{inputs.realityServer}}:{{inputs.vlessPort}}?encryption=none&flow=xtls-rprx-vision&security=reality&sni={{inputs.realityServer}}',
              },
              {
                kind: 'text_file',
                title: '五步上线与快测验收报告',
                subtitle: '完整交付摘要（含双协议端口、快测与探针心跳状态）',
                valueTemplate:
                  'Host={{inputs.targetHostId}}\nVLESS={{inputs.vlessPort}} (Primary)\nAnyTLS={{inputs.anytlsPort}}\nSNI={{inputs.realityServer}}\nSpeedtest={{steps.step4_speed.output.stdout}}\nProbe={{steps.step5_cfsm.output.probeStatus}}',
                filename: 'five-step-delivery-report.txt',
              },
            ],
          },
        },
      ],
      edges: [
        { id: 'e_1', source: 'trg_form', sourceHandle: 'out', target: 'step1_facts' },
        { id: 'e_2', source: 'step1_facts', sourceHandle: 'out', target: 'step2_ipq' },
        { id: 'e_3', source: 'step2_ipq', sourceHandle: 'out', target: 'step3_singbox' },
        { id: 'e_3e', source: 'step2_ipq', sourceHandle: 'error', target: 'step3_singbox', label: '降级继续' },
        { id: 'e_4', source: 'step3_singbox', sourceHandle: 'out', target: 'step4_speed' },
        { id: 'e_5', source: 'step4_speed', sourceHandle: 'out', target: 'step5_cfsm' },
        { id: 'e_6', source: 'step5_cfsm', sourceHandle: 'out', target: 'art_deliver' },
      ],
    }),
  },
  {
    id: 'tpl-02-batch-audit-rank',
    code: '02',
    nameZh: '02 · 多主机批量体检与横向对比排行',
    nameEn: '02 · Multi-Host Batch Health Check & Comparison Ranking',
    descZh:
      '多主机批量容器（支持串行 / 并行 / 先试跑 1 台）并发采集系统负载、延迟与服务状态 → 数据整理排序 → 输出可排序多机横向对比排行榜',
    descEn:
      'Multi-host batch container (serial/parallel/1st-host-first) collecting system load & latency -> Transform & rank -> Sortable multi-host comparison table',
    badgeZh: '多机批量',
    badgeEn: 'Batch Fleet',
    badgeTone: 'success',
    definition: normalizeWorkflowDefinition({
      id: 'tpl-02-batch-audit-rank',
      version: 2,
      name: '02 · 多主机批量体检与横向对比排行',
      description: 'Multi-host batch health inspection and sortable metrics leaderboard',
      isOfficial: true,
      templateId: 'tpl-02-batch-audit-rank',
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'continue_on_error',
      inputsSchema: [
        { key: 'hostIds', label: '待体检主机列表', type: 'hosts', required: true },
      ],
      nodes: [
        {
          id: 'trigger_form_01',
          type: 'trigger.form',
          label: '选择批量主机',
          target: 'memory',
          position: { x: 40, y: 120 },
          ruleSummary: '多主机批量体检入口',
          config: {
            inputsSchema: [{ key: 'hostIds', label: '待体检主机列表', type: 'hosts', required: true }],
          },
        },
        {
          id: 'batch_hosts_02',
          type: 'logic.batch',
          label: '多主机体检容器',
          target: 'memory',
          position: { x: 380, y: 60 },
          width: 380,
          height: 240,
          ruleSummary: '支持串行 / 并行 / 先试跑 1 台',
          config: {
            itemsExpr: '{{inputs.hostIds}}',
            strategy: 'canary',
            maxConcurrency: 3,
            continueOnError: true,
          },
        },
        {
          id: 'ssh_check_03',
          type: 'ssh.exec',
          label: '采集负载与连通指标',
          target: 'host',
          parentId: 'batch_hosts_02',
          position: { x: 44, y: 72 },
          ruleSummary: '只读采集 CPU/内存/运行时间',
          config: {
            hostRef: '{{item.hostId}}',
            script: 'uptime && free -m | head -n 2',
            parseJson: false,
            timeoutSec: 30,
          },
        },
        {
          id: 'transform_rank_04',
          type: 'data.transform',
          label: '汇总并排序多机指标',
          target: 'memory',
          position: { x: 820, y: 120 },
          ruleSummary: '整理各主机耗时与健康分',
          config: {
            mode: 'table',
            template: '{{steps.batch_hosts_02.output.summary}}',
          },
        },
        {
          id: 'output_rank_05',
          type: 'output.artifact',
          label: '输出横向对比排行表',
          target: 'memory',
          position: { x: 820, y: 340 },
          ruleSummary: '可排序多机指标对比表',
          config: {
            artifacts: [
              {
                kind: 'metrics_table',
                title: '多主机健康横向对比',
                columns: ['host', 'rttMs', 'loadAvg', 'status'],
                rowsExpr: '{{steps.transform_rank_04.output.rows}}',
              },
            ],
          },
        },
      ],
      edges: [
        { id: 'e1', source: 'trigger_form_01', sourceHandle: 'out', target: 'batch_hosts_02' },
        { id: 'e2', source: 'batch_hosts_02', sourceHandle: 'out', target: 'transform_rank_04' },
        { id: 'e3', source: 'transform_rank_04', sourceHandle: 'out', target: 'output_rank_05' },
      ],
    }),
  },
  {
    id: 'tpl-03-cron-patrol-heal',
    code: '03',
    nameZh: '03 · 定时巡检、异常诊断与受控自愈',
    nameEn: '03 · Scheduled Patrol, AI Diagnosis & Controlled Recovery',
    descZh:
      '按 5 位定时计划拉取脱敏日志 → 条件过滤（无异常静默结束）→ AI 分析定位根因 → 人工确认审批（重启可续跑）→ 远端受控修复并产出巡检报告',
    descEn:
      '5-field local schedule log pull -> Branch filter (0-Token when clean) -> AI root-cause diagnosis -> Resumable approval -> Controlled remote recovery & report',
    badgeZh: '定时 + 自愈',
    badgeEn: 'Schedule + AI',
    badgeTone: 'agent',
    definition: normalizeWorkflowDefinition({
      id: 'tpl-03-cron-patrol-heal',
      version: 2,
      name: '03 · 定时巡检、异常诊断与受控自愈',
      description: 'Scheduled log patrol with AI diagnosis and approval-gated recovery',
      isOfficial: true,
      templateId: 'tpl-03-cron-patrol-heal',
      cronExpr: '0 * * * *',
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      inputsSchema: [{ key: 'targetHostId', label: '巡检主机', type: 'host', required: true }],
      nodes: [
        {
          id: 'trigger_cron_01',
          type: 'trigger.cron',
          label: '定时巡检触发',
          target: 'memory',
          position: { x: 40, y: 40 },
          ruleSummary: '按 0 * * * * 每小时巡检',
          config: { cronExpr: '0 * * * *', defaultInputs: { targetHostId: 'jp-tokyo-01' } },
        },
        {
          id: 'ssh_logs_02',
          type: 'ssh.exec',
          label: '拉取脱敏服务日志',
          target: 'host',
          position: { x: 424, y: 40 },
          ruleSummary: '只读拉取近 1 小时日志',
          config: {
            hostRef: '{{inputs.targetHostId}}',
            script: 'journalctl -u sing-box --since "1 hour ago" -n 80 --no-pager || true',
            timeoutSec: 30,
          },
        },
        {
          id: 'branch_err_03',
          type: 'logic.branch',
          label: '异常关键字检测',
          target: 'memory',
          position: { x: 808, y: 40 },
          ruleSummary: '无异常直接结束免模型消耗',
          config: {
            cases: [
              { port: 'alert', label: '发现异常', expr: '{{steps.ssh_logs_02.output.stdout}} contains ERROR' },
            ],
          },
        },
        {
          id: 'ai_diag_04',
          type: 'ai.step',
          label: 'AI 根因诊断',
          target: 'ai',
          position: { x: 40, y: 260 },
          ruleSummary: '分析日志定位异常并提出修复命令',
          config: {
            promptTemplate: '请诊断以下日志中的核心错误并给出安全修复建议：\n{{steps.ssh_logs_02.output.stdout}}',
            maxToolSteps: 3,
          },
        },
        {
          id: 'approve_heal_05',
          type: 'hitl.approve',
          label: '确认执行修复方案',
          target: 'memory',
          position: { x: 424, y: 260 },
          ruleSummary: '人工审批确认后执行远端修复',
          config: {
            summary: 'AI 诊断建议：{{steps.ai_diag_04.output.summary}}。确认后将执行远端修复。',
            tweakFields: [
              { key: 'healCmd', label: '修复命令', type: 'text', defaultValue: 'systemctl restart sing-box' },
            ],
          },
        },
        {
          id: 'ssh_heal_06',
          type: 'ssh.exec',
          label: '执行受控自愈',
          target: 'host',
          position: { x: 808, y: 260 },
          ruleSummary: '执行已确认修复命令并复核状态',
          config: {
            hostRef: '{{inputs.targetHostId}}',
            script: '{{steps.approve_heal_05.output.tweaks.healCmd}}',
            timeoutSec: 60,
          },
        },
        {
          id: 'output_report_07',
          type: 'output.artifact',
          label: '输出巡检自愈报告',
          target: 'memory',
          position: { x: 808, y: 480 },
          ruleSummary: '生成可下载巡检记录',
          config: {
            artifacts: [
              {
                kind: 'text_file',
                title: '巡检与自愈摘要',
                filename: 'patrol-report.txt',
                valueTemplate: '{{steps.ai_diag_04.output.text}}',
              },
            ],
          },
        },
      ],
      edges: [
        { id: 'e1', source: 'trigger_cron_01', sourceHandle: 'out', target: 'ssh_logs_02' },
        { id: 'e2', source: 'ssh_logs_02', sourceHandle: 'out', target: 'branch_err_03' },
        { id: 'e3', source: 'branch_err_03', sourceHandle: 'alert', target: 'ai_diag_04' },
        { id: 'e4', source: 'ai_diag_04', sourceHandle: 'out', target: 'approve_heal_05' },
        { id: 'e5', source: 'approve_heal_05', sourceHandle: 'approved', target: 'ssh_heal_06' },
        { id: 'e6', source: 'ssh_heal_06', sourceHandle: 'out', target: 'output_report_07' },
      ],
    }),
  },
  {
    id: 'tpl-04-host-inspect',
    code: '04',
    nameZh: '04 · 主机只读深度验机 (①→②)',
    nameEn: '04 · Read-Only Host Deep Inspection (Steps 1-2)',
    descZh:
      '纯只读零写入：快速采集系统、Podman/容器、服务管理器、DNS 健检与隐私模式 IPQuality 多源风控解锁报告。',
    descEn:
      'Zero-write inspection: collect OS/Podman/service manager/DNS health facts and privacy-mode IPQuality multi-source risk & unlock report.',
    badgeZh: '只读验机',
    badgeEn: 'Read-Only',
    badgeTone: 'success',
    definition: normalizeWorkflowDefinition({
      id: 'tpl-04-host-inspect',
      version: 2,
      name: '04 · 主机只读深度验机 (①→②)',
      description:
        '纯只读零写入流水线：采集系统/容器/DNS 画像与公网出口，再以隐私模式运行多源 IP 质量与流媒体解锁评估并归档报告',
      isOfficial: true,
      templateId: 'tpl-04-host-inspect',
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'continue_on_error',
      inputsSchema: [
        {
          key: 'targetHostId',
          label: '目标主机',
          type: 'host',
          required: true,
          placeholder: '选择待只读验机主机',
        },
        {
          key: 'ipVersion',
          label: 'IP 栈检验范围',
          type: 'select',
          required: false,
          defaultValue: 'dual',
          options: [
            { value: 'dual', label: '双栈 (IPv4+IPv6)' },
            { value: '4', label: '仅 IPv4' },
            { value: '6', label: '仅 IPv6' },
          ],
        },
      ],
      nodes: [
        {
          id: 'trg_form',
          type: 'trigger.form',
          label: '选择只读验机主机',
          target: 'memory',
          position: { x: 40, y: 40 },
          ruleSummary: '目标主机 · IPv4/IPv6 双栈范围',
          config: {
            inputsSchema: [
              {
                key: 'targetHostId',
                label: '目标主机',
                type: 'host',
                required: true,
                placeholder: '选择待只读验机主机',
              },
              {
                key: 'ipVersion',
                label: 'IP 栈检验范围',
                type: 'select',
                required: false,
                defaultValue: 'dual',
                options: [
                  { value: 'dual', label: '双栈 (IPv4+IPv6)' },
                  { value: '4', label: '仅 IPv4' },
                  { value: '6', label: '仅 IPv6' },
                ],
              },
            ],
          },
        },
        {
          id: 'step1_facts',
          type: CUSTOM_NODE_TYPE,
          customNodeId: 'official.host.facts',
          label: '① 采集系统画像、容器与 DNS 健检',
          target: 'host',
          position: { x: 424, y: 40 },
          ruleSummary: '只读零写入采集系统、虚拟化与 DNS 健检',
          config: {
            customNodeId: 'official.host.facts',
            hostRef: '{{inputs.targetHostId}}',
            targetHostId: '{{inputs.targetHostId}}',
            inputValues: {
              targetHostId: '{{inputs.targetHostId}}',
            },
            timeoutSec: 45,
          },
        },
        {
          id: 'step2_ipq',
          type: CUSTOM_NODE_TYPE,
          customNodeId: 'official.ip.quality',
          label: '② 隐私模式多源 IP 质量与解锁检验',
          target: 'host',
          position: { x: 808, y: 40 },
          ruleSummary: '隐私模式检查双栈风控分、黑名单与解锁矩阵',
          config: {
            customNodeId: 'official.ip.quality',
            hostRef: '{{inputs.targetHostId}}',
            targetHostId: '{{inputs.targetHostId}}',
            ipVersion: '{{inputs.ipVersion}}',
            inputValues: {
              targetHostId: '{{inputs.targetHostId}}',
              ipVersion: '{{inputs.ipVersion}}',
            },
            timeoutSec: 60,
          },
          policy: { onFail: 'continue' },
        },
        {
          id: 'xfm_summary',
          type: 'data.transform',
          label: '汇总只读验机报告',
          target: 'memory',
          position: { x: 424, y: 260 },
          ruleSummary: '整理步骤 ①② 采集结果为归档报告',
          config: {
            mode: 'template',
            template:
              'Host={{inputs.targetHostId}}\nIPStack={{inputs.ipVersion}}\nFacts={{steps.step1_facts.output.stdout}}\nIPQuality={{steps.step2_ipq.output.stdout}}',
          },
        },
        {
          id: 'art_report',
          type: 'output.artifact',
          label: '输出只读深度验机档案',
          target: 'memory',
          position: { x: 808, y: 260 },
          ruleSummary: '生成可下载只读验机报告文件',
          config: {
            artifacts: [
              {
                kind: 'text_file',
                title: '主机只读深度验机报告 (①→②)',
                subtitle: '纯只读零写入评估结果（含容器、DNS 与隐私模式 IP 质量）',
                valueTemplate: '{{steps.xfm_summary.output.text}}',
                filename: 'host-readonly-audit.txt',
              },
            ],
          },
        },
      ],
      edges: [
        { id: 'e_i1', source: 'trg_form', sourceHandle: 'out', target: 'step1_facts' },
        { id: 'e_i2', source: 'step1_facts', sourceHandle: 'out', target: 'step2_ipq' },
        { id: 'e_i3', source: 'step2_ipq', sourceHandle: 'out', target: 'xfm_summary' },
        { id: 'e_i3e', source: 'step2_ipq', sourceHandle: 'error', target: 'xfm_summary', label: '降级汇总' },
        { id: 'e_i4', source: 'xfm_summary', sourceHandle: 'out', target: 'art_report' },
      ],
    }),
  },
];

/** @deprecated Legacy alias preserved during Wave 17 migration (now contains all 4 official templates). */
export const STANDALONE_TEMPLATES_3: OfficialTemplateMeta[] = STANDALONE_TEMPLATES_4;

/** @deprecated Legacy alias preserved during Wave 16/17 test migration. */
export const STANDALONE_TEMPLATES_5: OfficialTemplateMeta[] = STANDALONE_TEMPLATES_4;

/**
 * Wave 24: Clean legacy `{{inputs.targetHostId}}` and populate concrete default ports/SNI
 * when cloning an official template so every step immediately renders real host + real script previews.
 */
export function materializeClonedPlaybook(
  rawDef: WorkflowDefinition,
  targetHostIds: string[],
): WorkflowDefinition {
  const def = normalizeWorkflowDefinition(rawDef);
  const cleanHostIds = Array.from(new Set(targetHostIds.map((h) => h.trim()).filter(Boolean)));
  const concreteDefaults: Record<string, unknown> = {};
  for (const field of def.inputsSchema ?? []) {
    if (field.key && field.defaultValue !== undefined && field.defaultValue !== '') {
      concreteDefaults[`{{inputs.${field.key}}}`] = field.defaultValue;
    }
  }
  const replaceVal = (v: unknown): unknown => {
    if (typeof v !== 'string') return v;
    const trimmed = v.trim();
    if (trimmed === '{{inputs.targetHostId}}') return undefined;
    if (Object.prototype.hasOwnProperty.call(concreteDefaults, trimmed)) {
      return concreteDefaults[trimmed];
    }
    return v;
  };
  const nodes = def.nodes.map((node) => {
    const nextCfg: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(node.config ?? {})) {
      if (k === 'inputValues' && v && typeof v === 'object' && !Array.isArray(v)) {
        const nextIv: Record<string, unknown> = {};
        for (const [ik, iv] of Object.entries(v as Record<string, unknown>)) {
          const rep = replaceVal(iv);
          if (rep !== undefined) nextIv[ik] = rep;
        }
        nextCfg[k] = nextIv;
      } else {
        const rep = replaceVal(v);
        if (rep !== undefined) nextCfg[k] = rep;
      }
    }
    return normalizeWorkflowNode({ ...node, config: nextCfg });
  });
  return normalizeWorkflowDefinition({
    ...def,
    targetHostIds: cleanHostIds,
    nodes,
  });
}

export function createStandaloneInitialWorkflows(): WorkflowDefinition[] {
  return [
    {
      ...(JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_4[2].definition)) as WorkflowDefinition),
      id: 'wf-cron-hourly',
      name: '每小时在役日志巡检',
      description: '规则预过滤（无异常免模型调用）→ AI 根因诊断 → 受控自愈',
      isOfficial: false,
      templateId: 'tpl-03-cron-patrol-heal',
      cronExpr: '0 * * * *',
      cronEnabled: true,
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    },
    {
      ...(JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_4[0].definition)) as WorkflowDefinition),
      id: 'wf-tokyo-direct',
      name: '东京直连节点部署流',
      description: '①基础画像 → ②隐私验 IP → ③轻量探针 → ④纯 sing-box 双协议 → ⑤本机网卡隔离快测交付',
      isOfficial: false,
      templateId: 'tpl-01-deploy-speedtest',
      cronEnabled: false,
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    },
    {
      ...(JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_4[1].definition)) as WorkflowDefinition),
      id: 'wf-batch-fleet',
      name: '多主机批量体检排行',
      description: '多机批量容器（先试跑 1 台）→ 横向指标排行榜',
      isOfficial: false,
      templateId: 'tpl-02-batch-audit-rank',
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'continue_on_error',
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    },
  ];
}

export function createStandaloneSampleRun(): RunDetail {
  const wf = createStandaloneInitialWorkflows()[1];
  const now = new Date().toISOString();
  return {
    id: 'run-108',
    workflowId: wf.id,
    workflowName: wf.name,
    triggerSource: 'manual',
    mode: 'serial',
    failPolicy: 'stop_on_error',
    status: 'passed',
    inputs: {
      targetHostId: 'jp-tokyo-01',
      anytlsPort: 10443,
      vlessPort: 11443,
      realityServer: 'www.apple.com',
      preferredNic: 'WLAN',
    },
    hostIds: ['jp-tokyo-01'],
    canaryHostId: 'jp-tokyo-01',
    definitionSnapshot: wf,
    resumable: true,
    nodeStates: {
      trg_form: { nodeId: 'trg_form', status: 'passed', durationMs: 10 },
      step1_facts: { nodeId: 'step1_facts', status: 'passed', durationMs: 320 },
      step2_ipq: { nodeId: 'step2_ipq', status: 'passed', durationMs: 1420 },
      app_deploy: { nodeId: 'app_deploy', status: 'passed', durationMs: 40 },
      step3_cfsm: { nodeId: 'step3_cfsm', status: 'passed', durationMs: 280 },
      step4_singbox: { nodeId: 'step4_singbox', status: 'passed', durationMs: 1680 },
      step5_speed: { nodeId: 'step5_speed', status: 'passed', durationMs: 1520 },
      br_quality: { nodeId: 'br_quality', status: 'passed', durationMs: 5 },
      art_deliver: { nodeId: 'art_deliver', status: 'passed', durationMs: 24 },
    },
    hostStates: {
      'jp-tokyo-01': {
        hostId: 'jp-tokyo-01',
        hostName: 'JP-Tokyo-01',
        stage: 'single',
        status: 'pass',
        zeroWrite: false,
        zeroTokens: true,
        durationMs: 5299,
        summary: '5-Step OK -> VLESS Vision 38ms / 185 Mbps on WLAN -> Artifacts delivered',
        startedAt: now,
        finishedAt: now,
      },
    },
    steps: [
      {
        id: 'step-108-singbox',
        runId: 'run-108',
        hostId: 'jp-tokyo-01',
        nodeId: 'step4_singbox',
        blockType: 'ssh.exec',
        status: 'pass',
        outPort: 'out',
        input: { hostRef: 'jp-tokyo-01', concurrencyKey: 'host:jp-tokyo-01' },
        output: {
          stdout: '{"version":"1.14.3","anytlsPort":10443,"vlessPort":11443,"recommendedPrimary":"vless","configVerified":true}',
          exitCode: 0,
          credential_ref: 'vault://ssh/demo_jp01',
        },
        logsText: '[20:17:09] ssh.exec host=jp-tokyo-01 exit=0 vault=vault://ssh/demo_jp01 secret=[REDACTED]',
        zeroWrite: false,
        durationMs: 1680,
        attempt: 1,
        startedAt: now,
        finishedAt: now,
      },
      {
        id: 'step-108-speed',
        runId: 'run-108',
        hostId: 'jp-tokyo-01',
        nodeId: 'step5_speed',
        blockType: 'local.exec',
        status: 'pass',
        outPort: 'out',
        input: { concurrencyKey: 'local-nic' },
        output: { rttMs: 38, downMbps: 185, exitCode: 0 },
        logsText: '[20:17:14] local.exec lock=local-nic nic=WLAN rttMs=38 downMbps=185 status=PASS',
        zeroWrite: true,
        durationMs: 1520,
        attempt: 1,
        startedAt: now,
        finishedAt: now,
      },
    ],
    artifacts: [
      {
        id: 'art-108-url',
        runId: 'run-108',
        kind: 'url_copy',
        title: '推荐主力节点配置地址 (VLESS Vision)',
        subtitle: '默认推荐 VLESS Vision，规避晚高峰单流抖动',
        value: 'vless://jp-tokyo-01@www.apple.com:11443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.apple.com',
        nodeId: 'art_deliver',
        createdAt: now,
      },
      {
        id: 'art-108-qr',
        runId: 'run-108',
        kind: 'qr',
        title: '客户端离线导入二维码',
        subtitle: '本机离线生成 SVG，不上传任何外部服务',
        value: 'vless://jp-tokyo-01@www.apple.com:11443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.apple.com',
        nodeId: 'art_deliver',
        createdAt: now,
      },
      {
        id: 'art-108-report',
        runId: 'run-108',
        kind: 'text_file',
        title: '五步上线与快测验收报告',
        subtitle: '完整交付摘要（含双协议端口与网卡自证）',
        filename: 'five-step-delivery-report.txt',
        value: 'Host=jp-tokyo-01\nVLESS=11443 (Primary)\nAnyTLS=10443\nSNI=www.apple.com\nSpeedtest=38ms / 185 Mbps (WLAN)',
        nodeId: 'art_deliver',
        createdAt: now,
      },
    ],
    summary: '5-Step PASS · 5.3s',
    zeroTokens: true,
    startedAt: now,
    finishedAt: now,
  };
}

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
    // Re-run Kahn's topological sort ignoring outgoing edges from bounded ai.step nodes
    // (`maxLoopIterations > 0`). If the cut graph still has a cycle, emit DAG_CYCLE.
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

  // Reachability check from triggers (children inside a reachable logic.batch container count as reachable)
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

  // Validate {{ }} expressions syntax & basic upstream references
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
    const isExprKey = fieldPath.endsWith('.expression') || fieldPath.endsWith('.expr') || fieldPath === 'expression' || fieldPath === 'expr';
    if (!v.includes('{{') && !v.includes('}}') && !isExprKey) return;
    // Pure valid JSON literals (e.g. jsonSchemaHint ending in `}}`) are not unclosed template expressions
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

function scrubStandaloneTestText(text: string): string {
  return text
    .replace(/-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----/g, '[REDACTED_SECRET]')
    .replace(/sk-[A-Za-z0-9_-]{12,}/g, '[REDACTED_SECRET]')
    .replace(/(password|token|secret|passwd)\s*[:=]\s*['"]?([^\s'"\\]+)['"]?/gi, '$1=[REDACTED_SECRET]');
}

function renderTemplateExpr(
  raw: string,
  inputs: Record<string, unknown>,
  priorStepOutputs: Record<string, Record<string, unknown>>,
): string {
  if (!raw || !raw.includes('{{')) return raw;
  return raw.replace(/\{\{\s*([^{}]+?)\s*\}\}/g, (match, expr: string) => {
    const trimmed = expr.trim();
    if (trimmed.startsWith('inputs.')) {
      const key = trimmed.slice('inputs.'.length);
      const val = extractOutputValueByPath(inputs, key);
      if (val !== undefined && val !== null) {
        return typeof val === 'object' ? JSON.stringify(val) : String(val);
      }
      return match;
    }
    if (trimmed.startsWith('steps.')) {
      const rest = trimmed.slice('steps.'.length);
      const dotIdx = rest.indexOf('.');
      if (dotIdx > 0) {
        const stepId = rest.slice(0, dotIdx);
        let pathPart = rest.slice(dotIdx + 1);
        if (pathPart.startsWith('output.')) {
          pathPart = pathPart.slice('output.'.length);
        }
        const stepOut = priorStepOutputs[stepId];
        const val = pathPart === 'output' ? stepOut : extractOutputValueByPath(stepOut, pathPart);
        if (val !== undefined && val !== null) {
          return typeof val === 'object' ? JSON.stringify(val) : String(val);
        }
      }
      return match;
    }
    return match;
  });
}

const MUTATING_SHELL_RE =
  /\b(rm|chmod|chown|systemctl|service|apt|apt-get|yum|dnf|apk|pacman|tee|mv|cp|mkdir|rmdir|useradd|usermod|passwd|iptables|ufw|nft|reboot|shutdown|kill|pkill|sing-box|docker|podman|install)\b|sed\s+-i|>>?|\|\s*(sh|bash)\b/i;

function resolveEffectiveCustomDef(node: WorkflowNode): CustomNodeDef | null {
  if (node.inlineDef) return node.inlineDef;
  const cid =
    node.customNodeId ||
    (typeof node.config?.customNodeId === 'string' ? node.config.customNodeId : '');
  if (!cid) return null;
  return standaloneGetCustomNode(cid);
}

/**
 * Wave 23 standalone zero-trust simulation of `WorkflowService.TestStep`.
 * Enforces `waiting_approval` for any mutating / local / hitl / untrusted-script step unless `req.confirmed === true`.
 */
export function standaloneTestStep(
  req: TestStepRequest,
  emitLog?: (chunk: StepLogStreamChunk) => void,
): TestStepResult {
  const node = normalizeWorkflowNode(req.node);
  const now = new Date().toISOString();
  const runId = `teststep-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
  const inputs: Record<string, unknown> = {
    ...(req.inputs ?? {}),
    ...(req.targetHostId ? { targetHostId: req.targetHostId } : {}),
    ...(req.tweakValues ?? {}),
  };
  const prior = req.priorStepOutputs ?? {};
  const customDef = node.type === CUSTOM_NODE_TYPE || node.inlineDef || node.customNodeId
    ? resolveEffectiveCustomDef(node)
    : null;

  // 1. Determine whether Zero-Trust confirmation is required before running
  let requiresApproval = false;
  let approvalKind: WorkflowApprovalRequest['kind'] = node.type;
  let approvalSummary = '';
  let previewCommand = '';
  let scriptPath = '';
  let scriptSha256 = '';
  let interpreter = '';
  let scriptSourceKind = '';
  let envKeys: string[] = [];
  let tweakFields: WorkflowInputField[] = [];

  if (node.type === 'hitl.approve') {
    requiresApproval = true;
    approvalKind = 'hitl.approve';
    approvalSummary = renderTemplateExpr(
      String(node.config?.summary || 'Confirm step parameters before proceeding'),
      inputs,
      prior,
    );
    tweakFields = Array.isArray(node.config?.tweakFields)
      ? (node.config.tweakFields as WorkflowInputField[])
      : [];
  } else if (node.type === 'sftp.render') {
    requiresApproval = true;
    approvalKind = 'sftp.render';
    const remotePath = renderTemplateExpr(String(node.config?.remotePath || '/etc/config.json'), inputs, prior);
    approvalSummary = `Render and upload remote config to ${remotePath}`;
    previewCommand = `sftp.render -> ${remotePath} (mode ${String(node.config?.mode || '0644')})`;
  } else if (node.type === 'local.exec') {
    const readOnlyProbe = Boolean(node.config?.readOnlyProbe) && node.config?.requiresApproval === false;
    requiresApproval = !readOnlyProbe;
    approvalKind = 'local.exec';
    const cmd = renderTemplateExpr(String(node.config?.command || ''), inputs, prior);
    approvalSummary = `Run local command: ${scrubStandaloneTestText(cmd).slice(0, 120)}`;
    previewCommand = scrubStandaloneTestText(cmd);
  } else if (node.type === 'ssh.exec') {
    const script = renderTemplateExpr(String(node.config?.script || ''), inputs, prior);
    if (Boolean(node.config?.requiresApproval) || MUTATING_SHELL_RE.test(script)) {
      requiresApproval = true;
      approvalKind = 'ssh.exec';
      approvalSummary = `Run mutating SSH script on ${String(inputs.targetHostId || node.config?.hostRef || 'target host')}`;
      previewCommand = scrubStandaloneTestText(script);
    }
  } else if (node.type === 'connector.http') {
    const method = String(node.config?.method || 'GET').toUpperCase();
    if (method !== 'GET' && method !== 'HEAD') {
      requiresApproval = true;
      approvalKind = 'connector.http';
      const httpPath = renderTemplateExpr(String(node.config?.path || '/'), inputs, prior);
      approvalSummary = `Send ${method} ${httpPath} via connector`;
      previewCommand = `${method} ${httpPath}`;
    }
  } else if (customDef) {
    approvalKind = CUSTOM_NODE_TYPE;
    const src = customDef.runner?.source;
    scriptSourceKind = src?.kind || customDef.runner?.kind || 'inline';
    interpreter = src?.interpreter || 'auto';
    envKeys = Object.keys(customDef.runner?.envMap ?? {});
    if (src?.kind === 'local_file' && src.localPath) {
      scriptPath = src.localPath;
      const meta = standaloneInspectLocalScriptMeta(src.localPath, false);
      scriptSha256 = meta.sha256;
      if (!src.trustedSha256 || src.trustedSha256.trim().toLowerCase() !== meta.sha256.toLowerCase()) {
        requiresApproval = true;
        approvalSummary = `Local script digest requires confirmation (${src.localPath})`;
      }
    } else if (src?.kind === 'local_bundle' && src.localDir) {
      scriptPath = src.localDir;
      const meta = standaloneInspectLocalScriptMeta(src.localDir, true);
      scriptSha256 = meta.sha256;
    }
    if (customDef.riskLevel === 'write_confirm' || customDef.riskLevel === 'local_confirm') {
      requiresApproval = true;
      if (!approvalSummary) {
        approvalSummary = `Confirm ${customDef.riskLevel === 'local_confirm' ? 'local' : 'remote write'} step "${node.label || customDef.name}"`;
      }
    }
    previewCommand = scrubStandaloneTestText(
      src?.inlineScript || src?.entryCommand || src?.localPath || src?.url || customDef.runner?.httpPath || customDef.name,
    );
  }

  if (requiresApproval && !req.confirmed) {
    const approvalId = `ap_test_${node.id}_${Date.now().toString(36)}`;
    const approval: WorkflowApprovalRequest = {
      approvalId,
      runId,
      workflowId: req.workflowId || '',
      nodeId: node.id,
      nodeLabel: node.label,
      kind: approvalKind,
      summary: scrubStandaloneTestText(approvalSummary || `Confirm test step ${node.label}`),
      ...(previewCommand ? { command: previewCommand } : {}),
      ...(scriptPath ? { scriptPath } : {}),
      ...(scriptSha256 ? { scriptSha256 } : {}),
      ...(interpreter ? { interpreter } : {}),
      ...(scriptSourceKind ? { scriptSourceKind } : {}),
      ...(envKeys.length > 0 ? { envKeys } : {}),
      ...(tweakFields.length > 0 ? { tweakFields } : {}),
      currentValues: inputs,
      status: 'pending',
      createdAt: now,
    };
    return {
      runId,
      nodeId: node.id,
      status: 'waiting_approval',
      durationMs: 4,
      outputKeys: [],
      artifacts: [],
      approvalRequired: true,
      approval,
    };
  }

  // 2. Execute simulated step and stream logs
  const pushLog = (stream: StepLogStreamChunk['stream'], chunk: string) => {
    emitLog?.({
      runId,
      nodeId: node.id,
      stepId: `${runId}-${node.id}`,
      stream,
      chunk: scrubStandaloneTestText(chunk),
      ts: new Date().toISOString(),
    });
  };

  const hostTarget = String(inputs.targetHostId || node.config?.hostRef || 'jp-tokyo-01');
  pushLog('system', `[test-step] start node=${node.id} type=${node.type} target=${hostTarget}`);

  let output: Record<string, unknown> = { ok: true, exitCode: 0 };
  const artifacts: WorkflowArtifact[] = [];
  let logsExcerpt = '';

  if (customDef) {
    const cid = customDef.id;
    if (cid === 'official.host.facts') {
      output = {
        os: 'Debian GNU/Linux 12 (bookworm)',
        virtualization: 'kvm',
        serviceManager: 'systemd',
        publicIPv4: '203.0.113.42',
        publicIPv6: '',
        isNatEgress: false,
        dnsWarning: false,
        cpuModel: 'AMD EPYC 7763',
        zeroWrite: true,
        exitCode: 0,
      };
    } else if (cid === 'official.ip.quality') {
      output = {
        ipType: 'ISP / Native',
        riskScore: 14,
        degraded: false,
        privacyMode: true,
        reportJson: { ipType: 'ISP / Native', riskScore: 14, degraded: false },
        exitCode: 0,
      };
    } else if (cid === 'official.probe.cfsm') {
      const workerUrl = renderTemplateExpr(String(inputs.cfsmWorkerUrl || ''), inputs, prior);
      output = workerUrl
        ? { installed: true, skipped: false, agent: 'cfsm-agent', nice: 19, exitCode: 0 }
        : { installed: false, skipped: true, agent: 'cfsm-agent', reason: 'worker_url_empty', exitCode: 0 };
    } else if (cid === 'official.protocol.singbox') {
      output = {
        version: '1.14.3',
        recommendedPrimary: 'vless',
        vlessPort: Number(inputs.vlessPort || 11443),
        anytlsPort: Number(inputs.anytlsPort || 10443),
        realityServer: String(inputs.realityServer || 'www.apple.com'),
        mobileMtu: 1400,
        configVerified: true,
        exitCode: 0,
      };
    } else if (cid === 'official.speedtest.nic') {
      output = {
        exitCode: 0,
        recommendedPrimary: 'vless',
        metricsTable: [
          { protocol: 'vless-vision', rttMs: 38, lossPct: 0, status: 'ok' },
          { protocol: 'anytls', rttMs: 46, lossPct: 0, status: 'ok' },
        ],
        stdout: 'vless-vision 38ms / 185 Mbps | anytls 46ms / 162 Mbps',
      };
    } else if (cid === 'official.sub.sync_and_publish') {
      output = {
        published: true,
        nodeCount: 4,
        sha256: 'e3b0c44298fc1c149afbf4c8996fb924',
        verifyStatus: 'verified',
        fileSlug: 'mobile-main',
        exitCode: 0,
      };
    } else {
      const customOut: Record<string, unknown> = {
        exitCode: 0,
        stdout: `Executed ${customDef.name || customDef.id} on ${hostTarget}`,
      };
      for (const spec of customDef.outputs ?? []) {
        if (!spec.key || customOut[spec.key] !== undefined) continue;
        customOut[spec.key] =
          spec.type === 'number' ? 0 : spec.type === 'boolean' ? true : spec.type === 'json' ? {} : `sample_${spec.key}`;
      }
      output = customOut;
    }
    logsExcerpt = scrubStandaloneTestText(
      `[stdout] ${JSON.stringify(output)}\n[system] completed node=${node.id} secret=[REDACTED]`,
    );
    pushLog('stdout', JSON.stringify(output));
  } else if (node.type === 'ssh.exec') {
    const script = renderTemplateExpr(String(node.config?.script || 'uname -a'), inputs, prior);
    const stdout = `Linux ${hostTarget} 6.1.0-21-amd64 #1 SMP x86_64 GNU/Linux`;
    output = { stdout, stderr: '', exitCode: 0 };
    logsExcerpt = scrubStandaloneTestText(`$ ${script}\n${stdout}`);
    pushLog('stdout', stdout);
  } else if (node.type === 'sftp.render') {
    const remotePath = renderTemplateExpr(String(node.config?.remotePath || '/etc/sing-box/config.json'), inputs, prior);
    output = { remotePath, backupPath: `${remotePath}.bak`, verified: true };
    logsExcerpt = `Rendered ${remotePath} (backup=${remotePath}.bak, readback=OK)`;
    pushLog('stdout', logsExcerpt);
  } else if (node.type === 'local.exec') {
    const cmd = renderTemplateExpr(String(node.config?.command || ''), inputs, prior);
    output = { stdout: '0.038', stderr: '', exitCode: 0 };
    logsExcerpt = scrubStandaloneTestText(`$ ${cmd}\n0.038`);
    pushLog('stdout', '0.038');
  } else if (node.type === 'connector.http') {
    const method = String(node.config?.method || 'GET').toUpperCase();
    const httpPath = renderTemplateExpr(String(node.config?.path || '/'), inputs, prior);
    output = { status: 200, body: { ok: true, path: httpPath }, extracted: 'ok' };
    logsExcerpt = `${method} ${httpPath} -> 200 OK`;
    pushLog('stdout', logsExcerpt);
  } else if (node.type === 'data.transform') {
    const rendered = renderTemplateExpr(String(node.config?.template || ''), inputs, prior);
    output = { result: rendered || 'transformed', text: rendered || 'transformed', rows: [] };
    logsExcerpt = `transform output (${(rendered || 'transformed').length} bytes)`;
    pushLog('stdout', logsExcerpt);
  } else if (node.type === 'logic.branch') {
    const cases = Array.isArray(node.config?.cases) ? (node.config.cases as Array<{ port?: string }>) : [];
    const matchedPort = cases[0]?.port || 'default';
    output = { matchedPort };
    logsExcerpt = `branch evaluated -> matchedPort=${matchedPort}`;
    pushLog('stdout', logsExcerpt);
  } else if (node.type === 'logic.batch') {
    const hostIds = Array.isArray(inputs.hostIds) ? inputs.hostIds : [hostTarget];
    output = {
      passedItems: hostIds,
      failedItems: [],
      summary: `${hostIds.length}/${hostIds.length} passed`,
    };
    logsExcerpt = `batch test summary: ${hostIds.length}/${hostIds.length} passed`;
    pushLog('stdout', logsExcerpt);
  } else if (node.type === 'hitl.approve') {
    output = { approved: true, tweaks: req.tweakValues ?? {} };
    logsExcerpt = 'Approval gate confirmed by operator';
    pushLog('system', logsExcerpt);
  } else if (node.type === 'ai.step') {
    output = {
      summary: 'No anomalies detected; current configuration matches target SLO.',
      text: 'Analyzed upstream outputs and verified ports/latency.',
      json: { ok: true },
    };
    logsExcerpt = String(output.summary);
    pushLog('stdout', logsExcerpt);
  } else if (node.type === 'output.artifact') {
    const specs = Array.isArray(node.config?.artifacts) ? (node.config.artifacts as ArtifactSpec[]) : [];
    specs.forEach((spec, idx) => {
      const val = renderTemplateExpr(spec.valueTemplate || '', inputs, prior);
      artifacts.push({
        id: `art-${runId}-${idx}`,
        runId,
        kind: spec.kind,
        title: spec.title || `Artifact ${idx + 1}`,
        subtitle: spec.subtitle,
        value: val || `routehelm://${node.id}/${runId}`,
        columns: spec.columns,
        rows:
          spec.kind === 'metrics_table'
            ? [{ host: hostTarget, rttMs: 38, loadAvg: '0.18', status: 'PASS' }]
            : undefined,
        filename: spec.filename,
        nodeId: node.id,
        createdAt: now,
      });
    });
    output = { artifacts: artifacts.map((a) => ({ title: a.title, kind: a.kind })), count: artifacts.length };
    logsExcerpt = `Generated ${artifacts.length} delivery artifact(s)`;
    pushLog('stdout', logsExcerpt);
  } else if (node.type === 'trigger.form') {
    output = { inputs };
    logsExcerpt = `Loaded ${Object.keys(inputs).length} launch input(s)`;
    pushLog('stdout', logsExcerpt);
  } else if (node.type === 'trigger.cron') {
    output = { triggeredAt: now, cronExpr: String(node.config?.cronExpr || '0 * * * *') };
    logsExcerpt = `Cron trigger preview @ ${now}`;
    pushLog('stdout', logsExcerpt);
  }

  return {
    runId,
    nodeId: node.id,
    status: 'completed',
    durationMs: 42,
    output,
    outputKeys: flattenOutputKeys(output),
    artifacts,
    logsExcerpt,
  };
}

export interface StandalonePlanContext {
  hosts: Array<{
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
  }>;
  connectors?: Array<{
    id: string;
    name: string;
    baseUrl: string;
    authType?: string;
  }>;
  probeHubUrl?: string;
  probeHubConfigured?: boolean;
  probeHubHealthy?: boolean;
}

function parseHostTagsSafe(tagsJson?: string): string[] {
  if (!tagsJson) return [];
  try {
    const parsed = JSON.parse(tagsJson);
    return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === 'string') : [];
  } catch {
    return [];
  }
}

function buildStandaloneHostTarget(
  hostId: string,
  inherited: boolean,
  ctx: StandalonePlanContext,
): ResolvedHostTarget {
  const cleanId = hostId.trim();
  const hit = ctx.hosts.find((h) => h.id === cleanId);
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
  const addr = hit.host.includes(':') && !hit.host.startsWith('[')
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

/** Wave 25/26: Unified static/dynamic HostSelector resolver (merges manual tags + unmuted auto tags 1:1 with Go). */
export function standaloneResolveHostSelector(
  selector: HostSelector | undefined,
  hosts: StandalonePlanContext['hosts'],
  fallbackHostIds?: string[],
): ResolvedHostTarget[] {
  const ctx: StandalonePlanContext = { hosts };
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
      .map((h) => buildStandaloneHostTarget(h.id, true, ctx));
  }
  const ids =
    selector?.hostIds && selector.hostIds.length > 0
      ? selector.hostIds
      : fallbackHostIds ?? [];
  return ids
    .map((id) => id.trim())
    .filter(Boolean)
    .map((id) => buildStandaloneHostTarget(id, true, ctx));
}

function resolveStandaloneNodeHosts(
  def: WorkflowDefinition,
  node: WorkflowNode,
  inputs: Record<string, unknown>,
  ctx: StandalonePlanContext,
  sampleHostId?: string,
): ResolvedHostTarget[] {
  // 0. Sample host preview override (StepDetailModal multi-host preview)
  if (sampleHostId && sampleHostId.trim()) {
    return [buildStandaloneHostTarget(sampleHostId, false, ctx)];
  }
  // 1. First-class explicit per-step node.hostId override
  if (node.hostId && node.hostId.trim()) {
    return [buildStandaloneHostTarget(node.hostId, false, ctx)];
  }
  // 2. Legacy explicit non-template config.hostRef / config.targetHostId
  const cfgHostRef = typeof node.config?.hostRef === 'string' ? node.config.hostRef.trim() : '';
  if (cfgHostRef && !cfgHostRef.includes('{{')) {
    return [buildStandaloneHostTarget(cfgHostRef, false, ctx)];
  }
  const cfgTargetHost =
    typeof node.config?.targetHostId === 'string' ? node.config.targetHostId.trim() : '';
  if (cfgTargetHost && !cfgTargetHost.includes('{{')) {
    return [buildStandaloneHostTarget(cfgTargetHost, false, ctx)];
  }
  // 3. Workflow-level HostSelector (static or dynamic) or targetHostIds
  const resolvedWf = standaloneResolveHostSelector(def.hostSelector, ctx.hosts, def.targetHostIds);
  if (resolvedWf.length > 0) {
    return resolvedWf;
  }
  // 4. Legacy inputs.targetHostId / inputs.hostIds fallback
  const inputTarget =
    typeof inputs.targetHostId === 'string' ? inputs.targetHostId.trim() : '';
  if (inputTarget && !inputTarget.includes('{{')) {
    return [buildStandaloneHostTarget(inputTarget, true, ctx)];
  }
  if (Array.isArray(inputs.hostIds)) {
    const ids = (inputs.hostIds as unknown[])
      .map((x) => (typeof x === 'string' ? x.trim() : ''))
      .filter((x) => x && !x.includes('{{'));
    if (ids.length > 0) {
      return ids.map((hid) => buildStandaloneHostTarget(hid, true, ctx));
    }
  }
  return [];
}

function resolveConcreteParam(
  node: WorkflowNode,
  key: string,
  fallback: string,
  inputs: Record<string, unknown>,
  prior: Record<string, Record<string, unknown>>,
): string {
  const inputVals = (node.config?.inputValues as Record<string, unknown> | undefined) ?? {};
  const raw = inputVals[key] ?? node.config?.[key] ?? inputs[key] ?? fallback;
  const rendered = renderTemplateExpr(String(raw ?? fallback), inputs, prior).trim();
  if (!rendered || rendered.includes('{{')) {
    const inpVal = inputs[key];
    if (inpVal !== undefined && inpVal !== null && String(inpVal).trim() !== '') {
      return String(inpVal).trim();
    }
    return fallback;
  }
  return rendered;
}

/**
 * Wave 24 standalone implementation of `WorkflowService.PreviewStepPlan`.
 * Mirrors Go `internal/workflow/execution_plan.go` 1:1 with real scripts, real resolved hosts, and 100% secret redaction.
 */
export function standalonePreviewStepPlan(
  req: PreviewStepPlanRequest,
  ctx: StandalonePlanContext,
): StepExecutionPlan {
  const def = normalizeWorkflowDefinition(req.workflow);
  const isZh = !(req.locale || 'zh-CN').toLowerCase().startsWith('en');
  const node = def.nodes.find((n) => n.id === req.nodeId);
  if (!node) {
    return {
      nodeId: req.nodeId,
      targetKind: 'control',
      resolvedHosts: [],
      actionSummary: isZh ? '未找到对应步骤' : 'Step not found',
      exactContentKind: 'local_action',
      exactContent: '',
      contentLang: 'text',
      riskLevel: 'read_only',
      requiresApproval: false,
      engineMode: 'builtin',
      warnings: [isZh ? `未找到步骤 ${req.nodeId}` : `Node ${req.nodeId} not found`],
    };
  }

  const inputs: Record<string, unknown> = { ...(req.inputs ?? {}) };
  for (const field of def.inputsSchema ?? []) {
    if (field.key && inputs[field.key] === undefined && field.defaultValue !== undefined) {
      inputs[field.key] = field.defaultValue;
    }
  }
  const prior = req.priorStepOutputs ?? {};
  const warnings: string[] = [];

  const customDef =
    node.type === CUSTOM_NODE_TYPE || node.inlineDef || node.customNodeId
      ? resolveEffectiveCustomDef(node)
      : null;

  // Custom / Official capability steps
  if (customDef) {
    const cid = customDef.id;
    const src = customDef.runner?.source;
    const officialDefault = cid.startsWith('official.') ? getOfficialCustomNodeDefault(cid) : null;
    const isNativeEngine =
      Boolean(officialDefault) &&
      (!src ||
        (src.kind === 'inline' &&
          (src.inlineScript || '').trim() ===
            (officialDefault?.runner?.source?.inlineScript || '').trim()));

    const needsHost =
      customDef.defaultTarget === 'host' ||
      cid === 'official.speedtest.nic' ||
      customDef.runner?.kind === 'script_remote' ||
      customDef.runner?.kind === 'sftp_render';
    const resolvedHosts = needsHost
      ? resolveStandaloneNodeHosts(def, node, inputs, ctx, req.sampleHostId)
      : [];
    const primaryHost = resolvedHosts[0];
    const hostLabel = primaryHost
      ? primaryHost.address
        ? `${primaryHost.name} (${primaryHost.address})`
        : primaryHost.name
      : isZh
        ? '未绑定主机'
        : 'Unbound host';

    if (needsHost && resolvedHosts.length === 0) {
      warnings.push(
        isZh
          ? '尚未绑定目标主机，请在顶部接入主机条或本步标题栏选择一台主机。'
          : 'No target host bound. Pick a host in the Connected Hosts bar or step header.',
      );
    } else if (resolvedHosts.some((h) => h.missing)) {
      warnings.push(
        isZh
          ? '绑定的目标主机已不存在，请重新选择可用主机。'
          : 'Bound target host no longer exists; please pick an available host.',
      );
    }

    if (isNativeEngine && cid === 'official.host.facts') {
      return {
        nodeId: node.id,
        targetKind: 'host',
        resolvedHosts,
        actionSummary: isZh
          ? `在 ${hostLabel} 上执行只读主机体检（系统 / 容器 / CPU / 公网出口 / DNS）`
          : `Run read-only host inspection on ${hostLabel} (OS / container / CPU / egress / DNS)`,
        exactContentKind: 'shell_script',
        exactContent: officialDefault?.runner?.source?.inlineScript || '',
        contentLang: 'bash',
        riskLevel: 'read_only',
        requiresApproval: false,
        engineMode: 'native_host_facts',
        warnings,
      };
    }

    if (isNativeEngine && cid === 'official.ip.quality') {
      const ipVer = resolveConcreteParam(node, 'ipVersion', 'dual', inputs, prior);
      const flag = ipVer === '4' ? ' -4' : ipVer === '6' ? ' -6' : '';
      const cmd = `bash <(curl -fsSL --connect-timeout 6 -m 20 https://Check.Place) -I -p -y${flag} -j /tmp/ipq.json && cat /tmp/ipq.json`;
      return {
        nodeId: node.id,
        targetKind: 'host',
        resolvedHosts,
        actionSummary: isZh
          ? `在 ${hostLabel} 上以隐私模式检验 IP 质量与流媒体解锁（栈：${ipVer}）`
          : `Run privacy-mode IP quality & streaming unlock check on ${hostLabel} (stack: ${ipVer})`,
        exactContentKind: 'shell_script',
        exactContent: cmd,
        contentLang: 'bash',
        riskLevel: 'read_only',
        requiresApproval: false,
        engineMode: 'native_ip_quality',
        warnings,
      };
    }

    if (isNativeEngine && cid === 'official.probe.cfsm') {
      const rawWorkerUrl = resolveConcreteParam(node, 'cfsmWorkerUrl', '', inputs, prior).trim();
      const effectiveHubUrl = (rawWorkerUrl || ctx.probeHubUrl || '').trim();
      const skipIfUnreadyRaw = resolveConcreteParam(node, 'skipProbeIfUnready', '', inputs, prior)
        .trim()
        .toLowerCase();
      const cfgSkip = node.config?.skipProbeIfUnready;
      const skipProbeIfUnready =
        skipIfUnreadyRaw === 'true' ||
        inputs.skipProbeIfUnready === true ||
        cfgSkip === true ||
        cfgSkip === 'true';
      const hubReady = Boolean(effectiveHubUrl) && ctx.probeHubHealthy !== false;
      const probeHubUnready = !hubReady && !skipProbeIfUnready;
      const primaryRecord = primaryHost
        ? ctx.hosts.find((h) => h.id === primaryHost.id)
        : undefined;
      const probeFallbackEligible = Boolean(
        primaryRecord &&
          primaryRecord.networkMode !== 'nat' &&
          primaryRecord.status !== 'offline',
      );
      const probeFallbackHostId = probeFallbackEligible ? primaryRecord?.id : undefined;

      let facts: {
        arch?: string;
        serviceManager?: string;
        dnsWarning?: string;
        tools?: Record<string, boolean>;
        isNatEgress?: boolean;
      } = {};
      if (primaryRecord?.factsJson) {
        try {
          facts = JSON.parse(primaryRecord.factsJson) as typeof facts;
        } catch {
          facts = {};
        }
      }

      const preFlightChecks: PreFlightCheckItem[] = [
        {
          key: 'probe_hub',
          scope: 'server',
          status: hubReady ? 'ready' : skipProbeIfUnready ? 'warn' : 'blocked',
          title: isZh ? '探针中枢配置与连通状态' : 'Probe Hub Configuration & Reachability',
          detail: hubReady
            ? isZh
              ? `已就绪 · 上报地址 ${effectiveHubUrl}`
              : `Ready · reporting to ${effectiveHubUrl}`
            : skipProbeIfUnready
              ? isZh
                ? '中枢未配置，已设为本次跳过并自动打标「待装探针」'
                : 'Hub unconfigured; set to skip this run and tag host "Needs Probe"'
              : isZh
                ? '尚未配置可用探针中枢，请选择配置中枢、启用当前公网主机兜底或本次跳过'
                : 'No active Probe Hub configured; configure a hub, initialize a fallback hub, or explicitly skip',
          ...(hubReady
            ? {}
            : {
                remediation: isZh
                  ? '前往「设置 → 探针中枢」配置，或一键使用当前公网主机初始化兜底中枢'
                  : 'Open Settings -> Probe Hub or initialize a fallback hub on this public host',
              }),
        },
        {
          key: 'target_arch',
          scope: 'target',
          status:
            facts.arch && !/^(x86_64|amd64|aarch64|arm64)$/i.test(facts.arch)
              ? 'blocked'
              : 'ready',
          title: isZh ? '目标机 CPU 架构' : 'Target CPU Architecture',
          detail: facts.arch
            ? isZh
              ? `检测到架构 ${facts.arch}`
              : `Detected arch ${facts.arch}`
            : isZh
              ? '默认支持 amd64 / arm64（运行步骤 ① 后自动校验）'
              : 'Supports amd64 / arm64 (verified during Step 1)',
        },
        {
          key: 'target_dns',
          scope: 'target',
          status: facts.dnsWarning ? 'warn' : 'ready',
          title: isZh ? '目标机 DNS 与证书链' : 'Target DNS & CA Certificates',
          detail: facts.dnsWarning
            ? facts.dnsWarning
            : isZh
              ? 'DNS 与下载器预检正常'
              : 'DNS and downloader pre-check OK',
          ...(facts.dnsWarning
            ? {
                remediation: isZh
                  ? '建议先修复 /etc/resolv.conf 异常 DNS，避免拉取探针二进制或上报超时'
                  : 'Fix /etc/resolv.conf DNS warning before probe install to avoid timeouts',
              }
            : {}),
        },
        {
          key: 'target_service_mgr',
          scope: 'target',
          status:
            facts.serviceManager &&
            !/^(systemd|openrc)$/i.test(facts.serviceManager)
              ? 'warn'
              : 'ready',
          title: isZh ? '服务管理器与守护方式' : 'Service Manager & Supervision',
          detail: facts.serviceManager
            ? isZh
              ? `使用 ${facts.serviceManager} 托管 cfsm-agent`
              : `Managed via ${facts.serviceManager}`
            : isZh
              ? '自动识别 systemd / OpenRC 或降级守护模式'
              : 'Auto-detects systemd / OpenRC or background daemon fallback',
        },
      ];

      if (probeHubUnready) {
        warnings.push(
          isZh
            ? '探针中枢尚未就绪：请先配置探针中枢、启用当前公网主机作兜底中枢，或显式选择本次跳过并标记「待装探针」。'
            : 'Probe Hub is not ready: configure a hub, initialize a fallback hub on this host, or explicitly skip and tag Needs Probe.',
        );
      }

      const displayUrl = effectiveHubUrl || 'https://<probe-hub-unconfigured>';
      const script = [
        'set -eu',
        '# RouteHelm native cfsm-agent deployment (nice 19, unidirectional WebSocket + live heartbeat verify)',
        `export CFSM_SERVER_URL="${scrubStandaloneTestText(displayUrl)}"`,
        'export CFSM_WRITE_TOKEN="[VAULT_SECRET]"',
        'install -d -m 0755 /etc/cfsm-agent /usr/local/bin',
        'printf "CFSM_SERVER_URL=%s\\nCFSM_WRITE_TOKEN=%s\\n" "$CFSM_SERVER_URL" "[VAULT_SECRET]" >/etc/cfsm-agent/env',
        'chmod 0600 /etc/cfsm-agent/env',
        'systemctl daemon-reload && systemctl enable --now cfsm-agent.service',
        'systemctl is-active cfsm-agent.service',
      ].join('\n');
      return {
        nodeId: node.id,
        targetKind: 'host',
        resolvedHosts,
        actionSummary: skipProbeIfUnready && !hubReady
          ? isZh
            ? `探针中枢未就绪，已设为本次跳过并为 ${hostLabel} 标记「待装探针」`
            : `Probe Hub unready; set to skip and tag ${hostLabel} as "Needs Probe"`
          : isZh
            ? `在 ${hostLabel} 安装轻量探针 cfsm-agent 并等待首条真实心跳上报至 ${displayUrl}`
            : `Install lightweight cfsm-agent on ${hostLabel} and verify live heartbeat to ${displayUrl}`,
        exactContentKind: 'shell_script',
        exactContent: script,
        contentLang: 'bash',
        targetPath: '/etc/cfsm-agent/env',
        riskLevel: 'write_confirm',
        requiresApproval: true,
        engineMode: 'native_cfsm_probe',
        warnings,
        preFlightChecks,
        probeHubUnready,
        probeFallbackEligible,
        ...(probeFallbackHostId ? { probeFallbackHostId } : {}),
      };
    }

    if (isNativeEngine && cid === 'official.protocol.singbox') {
      const vlessPort = resolveConcreteParam(node, 'vlessPort', '11443', inputs, prior);
      const anytlsPort = resolveConcreteParam(node, 'anytlsPort', '10443', inputs, prior);
      const sni = resolveConcreteParam(node, 'realityServer', 'www.apple.com', inputs, prior);
      const script = [
        'set -eu',
        `# RouteHelm native pure sing-box 1.12+ dual-stack deployment on ${primaryHost?.name || 'host'}`,
        `# VLESS Vision (Reality SNI=${sni}) :${vlessPort} + AnyTLS :${anytlsPort} · Mobile MTU 1400`,
        'mkdir -p /etc/sing-box',
        'command -v sing-box >/dev/null 2>&1 || curl -fsSL https://sing-box.app/install.sh | sh',
        'cat <<\'EOF\' >/etc/sing-box/config.json',
        '{',
        '  "inbounds": [',
        `    { "type": "vless", "tag": "vless-vision-in", "listen": "::", "listen_port": ${Number(vlessPort) || 11443}, "users": [{ "uuid": "[GENERATED_AT_RUNTIME]", "flow": "xtls-rprx-vision" }], "tls": { "enabled": true, "server_name": "${sni}", "reality": { "enabled": true, "handshake": { "server": "${sni}", "server_port": 443 }, "private_key": "[VAULT_SECRET]" } } },`,
        `    { "type": "anytls", "tag": "anytls-in", "listen": "::", "listen_port": ${Number(anytlsPort) || 10443}, "users": [{ "password": "[VAULT_SECRET]" }] }`,
        '  ]',
        '}',
        'EOF',
        'sing-box check -c /etc/sing-box/config.json',
        'systemctl daemon-reload && systemctl enable --now sing-box.service',
      ].join('\n');
      return {
        nodeId: node.id,
        targetKind: 'host',
        resolvedHosts,
        actionSummary: isZh
          ? `在 ${hostLabel} 部署纯 sing-box 双协议栈（VLESS :${vlessPort} + AnyTLS :${anytlsPort}，SNI ${sni}）`
          : `Deploy pure sing-box dual stack on ${hostLabel} (VLESS :${vlessPort} + AnyTLS :${anytlsPort}, SNI ${sni})`,
        exactContentKind: 'shell_script',
        exactContent: script,
        contentLang: 'bash',
        targetPath: '/etc/sing-box/config.json',
        riskLevel: 'write_confirm',
        requiresApproval: true,
        engineMode: 'native_singbox_deploy',
        warnings,
      };
    }

    if (isNativeEngine && cid === 'official.speedtest.nic') {
      const vlessPort = resolveConcreteParam(node, 'vlessPort', '11443', inputs, prior);
      const anytlsPort = resolveConcreteParam(node, 'anytlsPort', '10443', inputs, prior);
      const nic = resolveConcreteParam(node, 'preferredNic', 'auto (WLAN/Ethernet)', inputs, prior);
      const content = [
        `Engine: probe.RunProtocolQuickSpeedtest (exclusive lock: local-nic)`,
        `Target Host: ${primaryHost ? `${primaryHost.name} (${primaryHost.address})` : '(unbound)'}`,
        `Local Physical NIC: ${nic}`,
        `Protocols: VLESS Vision (:${vlessPort}) + AnyTLS (:${anytlsPort})`,
        `Metrics: Direct TCP/TLS RTT, packet loss, single-stream throughput`,
      ].join('\n');
      return {
        nodeId: node.id,
        targetKind: 'local',
        resolvedHosts,
        actionSummary: isZh
          ? `通过本机网卡（${nic}）隔离快测 ${hostLabel} 的 VLESS :${vlessPort} 与 AnyTLS :${anytlsPort}`
          : `Run isolated local NIC (${nic}) quick speedtest against ${hostLabel} (VLESS :${vlessPort}, AnyTLS :${anytlsPort})`,
        exactContentKind: 'local_action',
        exactContent: content,
        contentLang: 'text',
        riskLevel: 'local_confirm',
        requiresApproval: true,
        engineMode: 'native_speedtest',
        warnings,
      };
    }

    if (isNativeEngine && cid === 'official.sub.sync_and_publish') {
      const profileId = resolveConcreteParam(node, 'subscriptionProfileId', 'sp_mobile_main', inputs, prior);
      const syncExt = resolveConcreteParam(node, 'syncExternalSources', 'false', inputs, prior);
      const content = [
        `Engine: SubscriptionService.SyncAndPublishForWorkflow`,
        `Subscription Profile: ${profileId}`,
        `Sync External Sources: ${syncExt}`,
        `Self-Hosted Source Host: ${primaryHost ? `${primaryHost.name} (${primaryHost.address})` : 'auto'}`,
        `Safety Gates: Strict-tier isolation + config validation + atomic SFTP publish & origin verify`,
      ].join('\n');
      return {
        nodeId: node.id,
        targetKind: 'local',
        resolvedHosts,
        actionSummary: isZh
          ? `同步节点入池并编译发布订阅方案 ${profileId}（同步外部源：${syncExt}）`
          : `Sync nodes into pool and publish subscription profile ${profileId} (sync external: ${syncExt})`,
        exactContentKind: 'subscription_publish',
        exactContent: content,
        contentLang: 'text',
        riskLevel: 'write_confirm',
        requiresApproval: true,
        engineMode: 'native_subscription_publish',
        warnings,
      };
    }

    // User custom script / modified official / subflow
    const rKind = customDef.runner?.kind || 'script_remote';
    if (rKind === 'subflow') {
      const subId = customDef.runner?.subflowWorkflowId || '';
      return {
        nodeId: node.id,
        targetKind: 'control',
        resolvedHosts: [],
        actionSummary: isZh ? `调用子流程 ${subId}` : `Invoke subflow ${subId}`,
        exactContentKind: 'local_action',
        exactContent: `subflowWorkflowId: ${subId}\ninputs: ${JSON.stringify(customDef.runner?.subflowInputMap ?? {})}`,
        contentLang: 'text',
        riskLevel: customDef.riskLevel || 'read_only',
        requiresApproval: customDef.riskLevel !== 'read_only',
        engineMode: 'subflow',
        warnings,
      };
    }

    const rawScript =
      src?.kind === 'local_file'
        ? `# Local script file: ${src.localPath || '(unset)'}\n# Interpreter: ${src.interpreter || 'auto'}\n# Trusted SHA-256: ${src.trustedSha256 || '(unpinned - requires confirmation)'}`
        : src?.kind === 'local_bundle'
          ? `# Local directory bundle: ${src.localDir || '(unset)'}\n# Entry command: ${src.entryCommand || 'sh deploy.sh'}`
          : src?.kind === 'remote_url'
            ? `# Remote ${src.remoteKind === 'git_repo' ? 'Git repo' : 'script URL'}: ${src.url || '(unset)'}`
            : renderTemplateExpr(src?.inlineScript || '', inputs, prior);
    const untrustedLocalFile = src?.kind === 'local_file' && !src.trustedSha256;
    const reqApproval = customDef.riskLevel !== 'read_only' || untrustedLocalFile;
    return {
      nodeId: node.id,
      targetKind: customDef.defaultTarget === 'local' ? 'local' : 'host',
      resolvedHosts,
      actionSummary: isZh
        ? `在 ${customDef.defaultTarget === 'local' ? '本机' : hostLabel} 执行自定义脚本「${node.label || customDef.name}」`
        : `Run custom script "${node.label || customDef.nameEn || customDef.name}" on ${customDef.defaultTarget === 'local' ? 'local machine' : hostLabel}`,
      exactContentKind: customDef.defaultTarget === 'local' ? 'local_action' : 'shell_script',
      exactContent: scrubStandaloneTestText(rawScript),
      contentLang: src?.interpreter === 'python3' ? 'python' : src?.interpreter === 'pwsh' ? 'powershell' : 'bash',
      ...(src?.localPath || src?.localDir ? { targetPath: src.localPath || src.localDir } : {}),
      riskLevel: customDef.riskLevel || 'write_confirm',
      requiresApproval: reqApproval,
      engineMode: 'custom_script',
      warnings,
    };
  }

  // Atomic Steps
  if (node.type === 'ssh.exec') {
    const resolvedHosts = resolveStandaloneNodeHosts(def, node, inputs, ctx, req.sampleHostId);
    const primaryHost = resolvedHosts[0];
    if (resolvedHosts.length === 0) {
      warnings.push(
        isZh ? '尚未绑定目标主机，请在顶部接入主机条或本步标题栏选择主机。' : 'No target host bound for this SSH command.',
      );
    }
    const rendered = scrubStandaloneTestText(
      renderTemplateExpr(String(node.config?.script || 'uname -a'), inputs, prior),
    );
    const mutating = Boolean(node.config?.requiresApproval) || MUTATING_SHELL_RE.test(rendered);
    return {
      nodeId: node.id,
      targetKind: 'host',
      resolvedHosts,
      actionSummary: isZh
        ? `在 ${primaryHost ? `${primaryHost.name} (${primaryHost.address})` : '未绑定主机'} 执行 Shell 命令`
        : `Run shell command on ${primaryHost ? `${primaryHost.name} (${primaryHost.address})` : 'unbound host'}`,
      exactContentKind: 'shell_script',
      exactContent: rendered,
      contentLang: 'bash',
      riskLevel: mutating ? 'write_confirm' : 'read_only',
      requiresApproval: mutating,
      engineMode: 'ssh_exec',
      warnings,
    };
  }

  if (node.type === 'sftp.render') {
    const resolvedHosts = resolveStandaloneNodeHosts(def, node, inputs, ctx, req.sampleHostId);
    const primaryHost = resolvedHosts[0];
    if (resolvedHosts.length === 0) {
      warnings.push(
        isZh ? '尚未绑定目标主机，无法确定远端写入目标。' : 'No target host bound for remote file write.',
      );
    }
    const remotePath = renderTemplateExpr(String(node.config?.remotePath || '/etc/sing-box/config.json'), inputs, prior);
    const content = scrubStandaloneTestText(renderTemplateExpr(String(node.config?.template || '{}'), inputs, prior));
    const ext = remotePath.toLowerCase();
    const contentLang = ext.endsWith('.json') || ext.endsWith('.jsonc') ? 'json' : ext.endsWith('.yaml') || ext.endsWith('.yml') ? 'yaml' : 'text';
    const hostLabel = primaryHost
      ? primaryHost.address
        ? `${primaryHost.name} (${primaryHost.address})`
        : primaryHost.name
      : isZh
        ? '未绑定主机'
        : 'unbound host';
    return {
      nodeId: node.id,
      targetKind: 'host',
      resolvedHosts,
      actionSummary: isZh
        ? `向 ${hostLabel} 原子写入远端文件 ${remotePath}（自动备份 .bak）`
        : `Atomically write remote file ${remotePath} on ${hostLabel} (with .bak backup)`,
      exactContentKind: 'file_write',
      exactContent: content,
      contentLang,
      targetPath: remotePath,
      riskLevel: 'write_confirm',
      requiresApproval: true,
      engineMode: 'sftp_render',
      warnings,
    };
  }

  if (node.type === 'local.exec') {
    const cmd = scrubStandaloneTestText(renderTemplateExpr(String(node.config?.command || ''), inputs, prior));
    const readOnlyProbe = Boolean(node.config?.readOnlyProbe) && node.config?.requiresApproval === false;
    return {
      nodeId: node.id,
      targetKind: 'local',
      resolvedHosts: [],
      actionSummary: isZh ? '在本机受控边界内执行命令' : 'Run command locally within safety boundary',
      exactContentKind: 'local_action',
      exactContent: cmd,
      contentLang: 'bash',
      riskLevel: readOnlyProbe ? 'read_only' : 'local_confirm',
      requiresApproval: !readOnlyProbe,
      engineMode: 'local_exec',
      warnings,
    };
  }

  if (node.type === 'connector.http') {
    const connId = String(node.config?.connectorId || '').trim();
    const conn = ctx.connectors?.find((c) => c.id === connId);
    const method = String(node.config?.method || 'GET').toUpperCase();
    const path = renderTemplateExpr(String(node.config?.path || '/'), inputs, prior);
    const fullUrl = conn?.baseUrl
      ? `${conn.baseUrl.replace(/\/+$/, '')}/${path.replace(/^\/+/, '')}`
      : path;
    if (!conn) {
      warnings.push(
        isZh ? '尚未绑定外部服务连接器，请在编辑区选择已配置的连接器。' : 'No external API connector selected yet.',
      );
    }
    const body = scrubStandaloneTestText(renderTemplateExpr(String(node.config?.body || ''), inputs, prior));
    const reqText = [
      `${method} ${fullUrl}`,
      `Authorization: [VAULT_SECRET] (${conn?.authType || 'connector'})`,
      ...(body ? ['', body] : []),
    ].join('\n');
    const mutating = method !== 'GET' && method !== 'HEAD';
    return {
      nodeId: node.id,
      targetKind: 'connector',
      resolvedHosts: [],
      actionSummary: isZh
        ? `向 ${conn?.name || '外部接口'} 发送 ${method} ${path}`
        : `Send ${method} ${path} to ${conn?.name || 'external API'}`,
      exactContentKind: 'http_request',
      exactContent: reqText,
      contentLang: 'http',
      httpMethod: method,
      httpUrl: fullUrl,
      riskLevel: mutating ? 'write_confirm' : 'read_only',
      requiresApproval: mutating,
      engineMode: 'connector_http',
      warnings,
    };
  }

  const hasCjkText = (s: string) => /[\u4E00-\u9FFF]/.test(s);
  const localizePlanTextEn = (raw: string, fallbackEn: string): string => {
    const trimmed = raw.trim();
    if (!trimmed || isZh) return trimmed || fallbackEn;
    const builtinMap: Record<string, string> = {
      '已完成只读验机（步骤 ①②），请核对双协议端口与伪装域名后批准执行探针与 sing-box 部署':
        'Read-only checks (Steps 1-2) complete. Review dual-stack ports and Reality SNI before deploying the probe and sing-box.',
      '隔离快测未达标，请结合上游画像、IP 质量与部署日志给出端口或协议调优建议。':
        'Quick speedtest missed target; inspect upstream host profile, IP quality, and deploy logs to propose port or protocol tuning.',
      '请诊断以下日志中的核心错误并给出安全修复建议：\n{{steps.ssh_logs_02.output.stdout}}':
        'Diagnose core errors in the following logs and suggest a safe recovery plan:\n{{steps.ssh_logs_02.output.stdout}}',
      'AI 诊断建议：{{steps.ai_diag_04.output.summary}}。确认后将执行远端修复。':
        'AI diagnosis: {{steps.ai_diag_04.output.summary}}. Confirm to apply the remote recovery step.',
      '请确认变更内容与参数后再继续执行':
        'Review the planned changes and parameters before continuing.',
      '请结合上游步骤结果分析异常原因并给出清晰建议。':
        'Analyze upstream step results to diagnose anomalies and provide clear recommendations.',
      '推荐主力节点配置地址 (VLESS Vision)': 'Recommended Primary Node URI (VLESS Vision)',
      '客户端离线导入二维码': 'Client Offline Import QR Code',
      '五步上线与快测验收报告': '5-Step Provisioning & Speedtest Report',
      '多主机健康横向对比': 'Multi-Host Health Comparison',
      '巡检与自愈摘要': 'Patrol & Recovery Summary',
      '主机只读深度验机报告 (①→②)': 'Read-Only Host Deep Inspection Report (Steps 1-2)',
    };
    if (builtinMap[trimmed]) return builtinMap[trimmed];
    let translated = trimmed;
    for (const [zh, en] of Object.entries(builtinMap)) {
      if (translated.includes(zh)) {
        translated = translated.split(zh).join(en);
      }
    }
    return hasCjkText(translated) ? fallbackEn : translated;
  };

  if (node.type === 'hitl.approve') {
    const rawSummary = renderTemplateExpr(String(node.config?.summary || ''), inputs, prior);
    const summary = localizePlanTextEn(
      rawSummary,
      isZh ? '暂停等待人工安全确认后放行' : 'Pause for operator safety confirmation',
    );
    const tweakFields = Array.isArray(node.config?.tweakFields)
      ? (node.config.tweakFields as WorkflowInputField[])
      : [];
    const lines = [
      summary,
      ...(tweakFields.length > 0
        ? [
            `${isZh ? '可微调参数' : 'Editable params'}: ${tweakFields.map((f) => `${f.key}=${String(inputs[f.key] ?? f.defaultValue ?? '')}`).join(', ')}`,
          ]
        : []),
    ];
    return {
      nodeId: node.id,
      targetKind: 'control',
      resolvedHosts: [],
      actionSummary: isZh ? '暂停等待人工安全确认与参数核对' : 'Pause for operator safety approval',
      exactContentKind: 'approval',
      exactContent: lines.join('\n'),
      contentLang: 'text',
      riskLevel: 'write_confirm',
      requiresApproval: true,
      engineMode: 'hitl_approve',
      warnings,
    };
  }

  if (node.type === 'logic.branch') {
    const cases = Array.isArray(node.config?.cases)
      ? (node.config.cases as Array<{ port?: string; label?: string; expr?: string }>)
      : [];
    const lines = [
      ...cases.map((c) => `if (${c.expr || 'true'}) -> ${c.port || 'pass'}`),
      'else -> default',
    ];
    return {
      nodeId: node.id,
      targetKind: 'control',
      resolvedHosts: [],
      actionSummary: isZh
        ? `按 ${cases.length} 条条件表达式路由后续步骤`
        : `Route next steps via ${cases.length} condition(s)`,
      exactContentKind: 'branch',
      exactContent: lines.join('\n'),
      contentLang: 'text',
      riskLevel: 'read_only',
      requiresApproval: false,
      engineMode: 'logic_branch',
      warnings,
    };
  }

  if (node.type === 'logic.batch') {
    const resolvedHosts = resolveStandaloneNodeHosts(def, node, inputs, ctx);
    const strategy = String(node.config?.strategy || 'canary');
    const maxC = Number(node.config?.maxConcurrency ?? 3);
    const content = [
      `strategy=${strategy} maxConcurrency=${maxC} continueOnError=${String(node.config?.continueOnError ?? true)}`,
      `hosts=[${resolvedHosts.map((h) => `${h.name} (${h.address})`).join(', ') || 'unbound'}]`,
    ].join('\n');
    return {
      nodeId: node.id,
      targetKind: 'host',
      resolvedHosts,
      actionSummary: isZh
        ? `按 ${strategy} 策略批量执行 ${resolvedHosts.length} 台主机`
        : `Batch execute across ${resolvedHosts.length} host(s) (${strategy})`,
      exactContentKind: 'branch',
      exactContent: content,
      contentLang: 'text',
      riskLevel: 'read_only',
      requiresApproval: false,
      engineMode: 'logic_batch',
      warnings,
    };
  }

  if (node.type === 'ai.step') {
    const rawPrompt = scrubStandaloneTestText(
      renderTemplateExpr(String(node.config?.promptTemplate || ''), inputs, prior),
    );
    const prompt = localizePlanTextEn(
      rawPrompt,
      isZh
        ? '结合上游步骤结果分析异常原因并给出清晰建议。'
        : 'Analyze upstream step results to diagnose anomalies and provide clear recommendations.',
    );
    return {
      nodeId: node.id,
      targetKind: 'ai',
      resolvedHosts: [],
      actionSummary: isZh ? '调用 AI 结合上游结果分析诊断并提出建议' : 'Ask AI to diagnose upstream outputs and propose adjustments',
      exactContentKind: 'ai_prompt',
      exactContent: prompt,
      contentLang: 'markdown',
      riskLevel: 'read_only',
      requiresApproval: false,
      engineMode: 'ai_step',
      warnings,
    };
  }

  if (node.type === 'output.artifact') {
    const specs = Array.isArray(node.config?.artifacts) ? (node.config.artifacts as ArtifactSpec[]) : [];
    const lines = specs.map(
      (s, idx) =>
        `[${s.kind}] ${localizePlanTextEn(s.title || '', `Artifact ${idx + 1}`)}: ${renderTemplateExpr(s.valueTemplate || '', inputs, prior)}`,
    );
    return {
      nodeId: node.id,
      targetKind: 'control',
      resolvedHosts: [],
      actionSummary: isZh ? `汇总并交付 ${specs.length || 1} 项结果产物` : `Deliver ${specs.length || 1} output artifact(s)`,
      exactContentKind: 'local_action',
      exactContent: lines.join('\n') || 'Deliver run artifacts',
      contentLang: 'text',
      riskLevel: 'read_only',
      requiresApproval: false,
      engineMode: 'output_artifact',
      warnings,
    };
  }

  // data.transform / trigger.* / fallback
  const tpl = scrubStandaloneTestText(
    renderTemplateExpr(String(node.config?.template || node.config?.cronExpr || ''), inputs, prior),
  );
  const rawActionSummary = node.ruleSummary || node.label || node.type;
  return {
    nodeId: node.id,
    targetKind: 'control',
    resolvedHosts: [],
    actionSummary: localizePlanTextEn(rawActionSummary, node.type),
    exactContentKind: 'local_action',
    exactContent: tpl || `${node.type} (${node.id})`,
    contentLang: 'text',
    riskLevel: 'read_only',
    requiresApproval: false,
    engineMode: node.type,
    warnings,
  };
}

/**
 * Wave 24 standalone implementation of `WorkflowService.PreviewWorkflowPlan` (single batch call, 0 N+1 flicker).
 */
export function standalonePreviewWorkflowPlan(
  req: PreviewWorkflowPlanRequest,
  ctx: StandalonePlanContext,
): Record<string, StepExecutionPlan> {
  const def = normalizeWorkflowDefinition(req.workflow);
  const out: Record<string, StepExecutionPlan> = {};
  for (const node of def.nodes) {
    out[node.id] = standalonePreviewStepPlan(
      {
        workflow: def,
        nodeId: node.id,
        inputs: req.inputs,
        priorStepOutputs: req.priorStepOutputs,
        locale: req.locale,
      },
      ctx,
    );
  }
  return out;
}

/**
 * Wave 25: Content-addressed deterministic digest over executable workflow definition & host scope.
 * Renaming/repositioning does not alter the digest; changing commands, scripts, target hosts, or edges does.
 */
export function computeStandaloneTrustDigest(def: WorkflowDefinition): string {
  const normalized = normalizeWorkflowDefinition(def);
  const canonicalNodes = [...normalized.nodes]
    .sort((a, b) => a.id.localeCompare(b.id))
    .map((n) => {
      const cfg = n.config ? { ...n.config } : {};
      let localScriptDigest = '';
      if (n.type === CUSTOM_NODE_TYPE) {
        const src = n.inlineDef?.runner?.source;
        const scriptPath = String(
          src?.localPath || src?.localDir || cfg.localPath || cfg.localDir || '',
        ).trim();
        if (scriptPath) {
          const meta = standaloneInspectLocalScriptMeta(
            scriptPath,
            src?.kind === 'local_bundle',
          );
          localScriptDigest = meta.sha256;
        }
      }
      return {
        id: n.id,
        type: n.type,
        target: n.target || '',
        customNodeId: n.customNodeId || '',
        inlineDef: n.inlineDef
          ? {
              id: n.inlineDef.id,
              version: n.inlineDef.version,
              riskLevel: n.inlineDef.riskLevel,
              runner: n.inlineDef.runner,
            }
          : null,
        config: cfg,
        policy: n.policy ?? null,
        concurrencyKey: n.concurrencyKey || '',
        concurrencyLimit: n.concurrencyLimit ?? 0,
        localScriptDigest,
      };
    });
  const canonicalEdges = [...normalized.edges]
    .map((e) => ({
      source: e.source,
      sourceHandle: e.sourceHandle || '',
      target: e.target,
      targetHandle: e.targetHandle || '',
    }))
    .sort((a, b) =>
      `${a.source}:${a.sourceHandle}->${a.target}:${a.targetHandle}`.localeCompare(
        `${b.source}:${b.sourceHandle}->${b.target}:${b.targetHandle}`,
      ),
    );
  const canonicalPayload = JSON.stringify({
    version: normalized.version,
    hostSelector: normalized.hostSelector ?? null,
    targetHostIds: normalized.targetHostIds ?? [],
    batchFirstGuard: Boolean(normalized.batchFirstGuard),
    defaultMode: normalized.defaultMode || 'serial',
    defaultFailPolicy: normalized.defaultFailPolicy || 'stop_on_error',
    nodes: canonicalNodes,
    edges: canonicalEdges,
  });
  return deterministicMockSha256(`wf-trust-v1:${canonicalPayload}`);
}

/**
 * Wave 25: Standalone implementation of `WorkflowService.GetTrustOverview`.
 */
export function standaloneGetTrustOverview(
  def: WorkflowDefinition,
  ctx: StandalonePlanContext,
  locale = 'zh-CN',
): TrustOverview {
  const isZh = !locale.toLowerCase().startsWith('en');
  const normalized = normalizeWorkflowDefinition(def);
  const currentDigest = computeStandaloneTrustDigest(normalized);
  const plans = standalonePreviewWorkflowPlan({ workflow: normalized, locale }, ctx);
  const resolvedHosts: ResolvedHostTarget[] = normalized.hostSelector
    ? standaloneResolveHostSelector(normalized.hostSelector, ctx.hosts)
    : (normalized.targetHostIds ?? []).map((id) => buildStandaloneHostTarget(id, true, ctx));

  const steps: TrustStepSummary[] = [];
  const warnings: string[] = [];
  const preFlightChecks: PreFlightCheckItem[] = [];
  let probeHubUnready = false;
  let probeFallbackEligible = false;
  let probeFallbackHostId: string | undefined;
  let hasMutatingSteps = false;
  let hasLocalSteps = false;
  let scriptDrifted = false;
  let mutatingStepCount = 0;

  for (const node of normalized.nodes) {
    if (node.type.startsWith('trigger.') || node.policy?.disabled) continue;
    const plan = plans[node.id];
    if (plan?.preFlightChecks?.length) {
      for (const item of plan.preFlightChecks) {
        if (!preFlightChecks.some((existing) => existing.key === item.key)) {
          preFlightChecks.push(item);
        }
      }
    }
    if (plan?.probeHubUnready) probeHubUnready = true;
    if (plan?.probeFallbackEligible) probeFallbackEligible = true;
    if (plan?.probeFallbackHostId && !probeFallbackHostId) {
      probeFallbackHostId = plan.probeFallbackHostId;
    }
    const riskLevel = plan?.riskLevel || 'read_only';
    const isLocal = plan?.targetKind === 'local' || node.type === 'local.exec';
    const isMutating = riskLevel !== 'read_only' || Boolean(plan?.requiresApproval) || isLocal;
    if (isLocal) hasLocalSteps = true;
    if (isMutating) {
      hasMutatingSteps = true;
      mutatingStepCount += 1;
    }

    const src = node.inlineDef?.runner?.source;
    const scriptPath = (src?.localPath || src?.localDir || '').trim();
    let scriptSha256: string | undefined;
    let stepDrifted = false;
    const stepWarnings: string[] = [...(plan?.warnings ?? [])];

    if (src && (src.kind === 'local_file' || src.kind === 'local_bundle') && scriptPath) {
      const meta = standaloneInspectLocalScriptMeta(scriptPath, src.kind === 'local_bundle');
      scriptSha256 = meta.sha256;
      if (src.trustedSha256 && meta.sha256 && meta.sha256 !== src.trustedSha256) {
        stepDrifted = true;
        scriptDrifted = true;
        const msg = isZh
          ? `本地脚本 ${scriptPath} 内容已变化，需重新审阅并信任。`
          : `Local script ${scriptPath} changed since trust was recorded.`;
        stepWarnings.push(msg);
        warnings.push(msg);
      }
    }

    steps.push({
      nodeId: node.id,
      label: node.label || node.type,
      type: node.type,
      targetKind: plan?.targetKind || 'control',
      riskLevel,
      summary: plan?.actionSummary || node.ruleSummary || node.label || node.type,
      commandHint:
        plan?.exactContentKind === 'shell_script' || plan?.exactContentKind === 'local_action'
          ? plan.exactContent.split('\n')[0]?.slice(0, 96)
          : plan?.targetPath || plan?.httpUrl || undefined,
      scriptPath: scriptPath || undefined,
      scriptSha256,
      drifted: stepDrifted || undefined,
      warnings: stepWarnings,
    });
  }

  const trustedDigest = normalized.trustedDigest || '';
  const requiresTrust = hasMutatingSteps || hasLocalSteps;
  const isTrusted =
    !scriptDrifted && (!requiresTrust || (Boolean(trustedDigest) && trustedDigest === currentDigest));
  const reason = scriptDrifted
    ? 'script_drifted'
    : !requiresTrust
      ? 'read_only'
      : isTrusted
        ? 'trusted'
        : trustedDigest
          ? 'modified'
          : 'untrusted';

  return {
    workflowId: normalized.id,
    workflowName: normalized.name,
    currentDigest,
    trustedDigest: trustedDigest || undefined,
    trustedAt: normalized.trustedAt || undefined,
    isTrusted,
    requiresTrust,
    hasMutatingSteps,
    hasLocalSteps,
    scriptDrifted: scriptDrifted || undefined,
    reason,
    resolvedHosts,
    steps,
    mutatingStepCount,
    warnings,
    ...(preFlightChecks.length > 0 ? { preFlightChecks } : {}),
    ...(probeHubUnready ? { probeHubUnready: true } : {}),
    ...(probeFallbackEligible ? { probeFallbackEligible: true } : {}),
    ...(probeFallbackHostId ? { probeFallbackHostId } : {}),
  };
}

/**
 * Wave 25: Standalone implementation of `WorkflowService.GenerateStepFromPrompt`.
 */
export function standaloneGenerateStepFromPrompt(req: GenerateStepRequest): GenerateStepDraft {
  const isZh = !(req.locale || 'zh-CN').toLowerCase().startsWith('en');
  const prompt = (req.prompt || '').trim();
  const lower = prompt.toLowerCase();
  const nodeId = `step_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`;
  const hostRef = req.targetHostId?.trim() || req.hostIds?.[0]?.trim() || '';

  let node: WorkflowNode;
  let explanation: string;
  let riskLevel: 'read_only' | 'write_confirm' | 'local_confirm' = 'read_only';
  let command: string | undefined;

  if (/(approve|确认|审批|人工|把关)/i.test(prompt)) {
    riskLevel = 'write_confirm';
    node = {
      id: nodeId,
      type: 'hitl.approve',
      label: isZh ? '人工确认检查点' : 'Operator Confirmation Checkpoint',
      target: 'memory',
      position: { x: 40, y: 40 },
      ruleSummary: prompt.slice(0, 64) || (isZh ? '执行前暂停等待人工确认' : 'Pause for operator confirmation'),
      config: { summary: prompt || (isZh ? '请确认变更内容后继续' : 'Review changes before continuing') },
    };
    explanation = isZh ? '已生成人工审批确认步骤。' : 'Generated an operator approval checkpoint step.';
  } else if (/(^ai\b|诊断|分析|总结|analyze|diagnos)/i.test(prompt)) {
    riskLevel = 'read_only';
    node = {
      id: nodeId,
      type: 'ai.step',
      label: isZh ? 'AI 诊断与总结' : 'AI Diagnosis & Summary',
      target: 'ai',
      position: { x: 40, y: 40 },
      ruleSummary: prompt.slice(0, 64) || (isZh ? '调用 AI 分析上游结果' : 'Analyze upstream outputs with AI'),
      config: { promptTemplate: prompt || 'Analyze upstream step output and summarize key findings.', maxToolSteps: 3 },
    };
    explanation = isZh ? '已生成 AI 辅助判断步骤。' : 'Generated an AI analysis step.';
  } else if (/(webhook|http|api|cloudflare|接口|通知)/i.test(prompt)) {
    const method = /(post|推送|发送|notify|trigger)/i.test(lower) ? 'POST' : 'GET';
    riskLevel = method === 'POST' ? 'write_confirm' : 'read_only';
    node = {
      id: nodeId,
      type: 'connector.http',
      label: isZh ? '调用外部接口' : 'Call External API',
      target: 'connector',
      position: { x: 40, y: 40 },
      ruleSummary: `${method} / (${prompt.slice(0, 48)})`,
      config: { connectorId: '', method, path: '/', body: method === 'POST' ? '{"event":"routehelm"}' : '' },
    };
    explanation = isZh ? '已生成外部接口调用步骤，可绑定已配置连接器。' : 'Generated an external API call step.';
  } else if (/(本机|local|本地脚本|powershell|pwsh)/i.test(prompt)) {
    riskLevel = 'local_confirm';
    command = 'echo "local check ok"';
    node = {
      id: nodeId,
      type: 'local.exec',
      label: isZh ? '本机受控命令' : 'Local Safe Command',
      target: 'local',
      position: { x: 40, y: 40 },
      ruleSummary: prompt.slice(0, 64),
      config: { command, readOnlyProbe: false, requiresApproval: true },
    };
    explanation = isZh ? '已生成本机执行步骤，首次运行前需审阅信任。' : 'Generated a local execution step.';
  } else if (/(写入文件|配置文件|render|sftp|nginx\.conf|config\.json)/i.test(prompt)) {
    riskLevel = 'write_confirm';
    node = {
      id: nodeId,
      type: 'sftp.render',
      label: isZh ? '渲染并写入远端文件' : 'Render & Write Remote File',
      target: 'host',
      position: { x: 40, y: 40 },
      ruleSummary: isZh ? '自动备份 .bak 并原子写入' : 'Atomic remote file write with .bak backup',
      config: {
        ...(hostRef ? { hostRef } : {}),
        remotePath: '/etc/sing-box/config.json',
        template: '{\n  "log": { "level": "info" }\n}\n',
      },
    };
    explanation = isZh ? '已生成远端文件写入步骤（写入前自动保留 .bak 备份）。' : 'Generated a remote file write step with .bak backup.';
  } else {
    const isMutating = /(restart|reload|install|update|upgrade|clean|rm\b|chmod|chown|systemctl\s+(restart|reload|stop|start)|重启|安装|更新|清理|扩容)/i.test(prompt);
    riskLevel = isMutating ? 'write_confirm' : 'read_only';
    const script = /nginx/i.test(lower)
      ? isMutating
        ? 'nginx -t && systemctl reload nginx'
        : 'nginx -t && systemctl status nginx --no-pager'
      : /sing-box/i.test(lower)
        ? isMutating
          ? 'sing-box check -c /etc/sing-box/config.json && systemctl restart sing-box'
          : 'systemctl status sing-box --no-pager && journalctl -u sing-box -n 30 --no-pager'
        : /(磁盘|disk|df)/i.test(lower)
          ? 'df -h && lsblk -o NAME,SIZE,TYPE,MOUNTPOINT'
          : /(内存|memory|free|负载|load)/i.test(lower)
            ? 'uptime && free -h'
            : isMutating
              ? `echo "Running planned change" && uptime`
              : 'uname -a && uptime && df -h /';
    command = script;
    node = {
      id: nodeId,
      type: 'ssh.exec',
      label: prompt.slice(0, 32) || (isZh ? '远端命令步骤' : 'Remote Command Step'),
      target: 'host',
      position: { x: 40, y: 40 },
      ruleSummary: isMutating
        ? isZh
          ? '远端受控变更命令'
          : 'Controlled remote shell change'
        : isZh
          ? '只读采集远端状态'
          : 'Read-only remote inspection',
      config: {
        ...(hostRef ? { hostRef } : {}),
        script,
        timeoutSec: 45,
        requiresApproval: isMutating,
      },
    };
    explanation = isMutating
      ? isZh
        ? '已根据描述生成远端变更步骤，首次运行前需审阅信任。'
        : 'Generated a remote write step; review and trust before running.'
      : isZh
        ? '已根据描述生成只读远端检查步骤。'
        : 'Generated a read-only remote inspection step.';
  }

  return {
    node,
    summary: node.ruleSummary || node.label,
    riskLevel,
    explanation,
    command,
    usedLlm: false,
    warnings: [],
  };
}

/**
 * Wave 25: Standalone implementation of `WorkflowService.DistillWorkflowFromSession`.
 */
export function standaloneDistillWorkflowFromSession(
  req: DistillWorkflowRequest,
  ctx: StandalonePlanContext,
  sessionParts: Array<{ toolName?: string; args?: Record<string, unknown>; command?: string }> = [],
  sessionHostIds: string[] = [],
): DistillWorkflowResult {
  const isZh = !(req.locale || 'zh-CN').toLowerCase().startsWith('en');
  const now = new Date().toISOString();
  const targetHostIds =
    sessionHostIds.length > 0
      ? [...sessionHostIds]
      : ctx.hosts[0]
        ? [ctx.hosts[0].id]
        : [];
  const boundHosts = targetHostIds.map((id) => buildStandaloneHostTarget(id, true, ctx));
  const wfId = `wf_chat_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`;
  const wfName =
    (req.name || '').trim() ||
    (req.prompt || '').trim().slice(0, 36) ||
    (isZh ? '从对话沉淀的运维流程' : 'Playbook Distilled from Chat');

  const distilledNodes: WorkflowNode[] = [];
  let filteredNoiseCount = 0;

  for (const p of sessionParts) {
    if (p.toolName === 'ssh_exec' || p.command) {
      const cmd = String(p.command || p.args?.command || '').trim();
      if (!cmd) {
        filteredNoiseCount += 1;
        continue;
      }
      const isWrite = MUTATING_SHELL_RE.test(cmd);
      distilledNodes.push({
        id: `step_${distilledNodes.length + 1}`,
        type: 'ssh.exec',
        label: isZh ? `步骤 ${distilledNodes.length + 1} · 远端命令` : `Step ${distilledNodes.length + 1} · Remote Shell`,
        target: 'host',
        position: { x: 40, y: 40 + distilledNodes.length * 120 },
        ruleSummary: cmd.slice(0, 64),
        config: { script: cmd, timeoutSec: 45, requiresApproval: isWrite },
      });
    } else if (p.toolName === 'sftp_write') {
      const remotePath = String(p.args?.remotePath || '/tmp/routehelm.conf');
      const content = String(p.args?.content || '');
      distilledNodes.push({
        id: `step_${distilledNodes.length + 1}`,
        type: 'sftp.render',
        label: isZh ? `步骤 ${distilledNodes.length + 1} · 写入 ${remotePath}` : `Step ${distilledNodes.length + 1} · Write ${remotePath}`,
        target: 'host',
        position: { x: 40, y: 40 + distilledNodes.length * 120 },
        ruleSummary: remotePath,
        config: { remotePath, template: content },
      });
    } else if (p.toolName) {
      filteredNoiseCount += 1;
    }
  }

  if (distilledNodes.length === 0) {
    const generated = standaloneGenerateStepFromPrompt({
      prompt: req.prompt || (isZh ? '检查系统负载与磁盘空间' : 'Check system load and disk space'),
      targetHostId: targetHostIds[0],
      locale: req.locale,
    });
    distilledNodes.push(
      {
        id: 'step_1',
        type: 'ssh.exec',
        label: isZh ? '采集系统状态与资源' : 'Inspect System Status & Resources',
        target: 'host',
        position: { x: 40, y: 40 },
        ruleSummary: isZh ? '只读检查负载、内存与磁盘' : 'Read-only load, memory & disk check',
        config: { script: 'uptime && free -h && df -h /', timeoutSec: 30, requiresApproval: false },
      },
      {
        ...generated.node,
        id: 'step_2',
        position: { x: 40, y: 160 },
      },
    );
  }

  const edges: WorkflowEdge[] = [];
  for (let i = 0; i < distilledNodes.length - 1; i++) {
    edges.push({
      id: `e_${i + 1}`,
      source: distilledNodes[i].id,
      sourceHandle: 'out',
      target: distilledNodes[i + 1].id,
    });
  }

  const baseDef = normalizeWorkflowDefinition({
    id: wfId,
    version: 2,
    name: wfName,
    description:
      (req.prompt || '').trim() ||
      (isZh ? '由 AI 助手从当前排查对话自动整理生成，待审阅确认。' : 'Distilled by AI assistant from current session; pending review.'),
    isOfficial: false,
    cronEnabled: false,
    defaultMode: targetHostIds.length > 1 ? 'canary' : 'serial',
    defaultFailPolicy: 'stop_on_error',
    targetHostIds,
    hostSelector: { mode: 'static', hostIds: targetHostIds, onlineOnly: false },
    batchFirstGuard: targetHostIds.length > 1,
    isDraftFromChat: true,
    nodes: distilledNodes,
    edges,
    createdAt: now,
    updatedAt: now,
  });
  const currentDigest = computeStandaloneTrustDigest(baseDef);
  const workflow: WorkflowDefinition = {
    ...baseDef,
    currentDigest,
    isTrusted: false,
    trustReason: 'untrusted',
  };

  return {
    workflow,
    workflowId: workflow.id,
    workflowName: workflow.name,
    retainedStepCount: distilledNodes.length,
    filteredNoiseCount,
    boundHosts,
    steps: distilledNodes.map((n) => n.label || n.type),
    summary: isZh
      ? `已将对话整理为 ${distilledNodes.length} 步流程「${wfName}」（草稿待审阅）。`
      : `Distilled ${distilledNodes.length} step(s) into draft playbook "${wfName}".`,
    warnings: [],
  };
}
