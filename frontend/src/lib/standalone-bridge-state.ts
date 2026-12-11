import type { AgentHITLState, AgentSession, MagpieStatus, ModelsDevCatalog, SecretPromptState, UIMessage } from './agent-types';
import { classifyPath, defaultSettings, validatePatchPath, validateSettingsClient, type ConnectorHealthStatus, type HITLApprovalCard, type PatchOutcome, type PatchRequest, type Settings, type SetupInboxItem } from './settings-schema';
import type { DataDirInfoDTO, ManagedSingBoxInfo } from './flow-types';
import type { CredentialMeta, LogEntry, HostRecord, UnlockStatus, ProbeSnapshot, HostLogRecord, HostWorkflowRunRecord, UpdaterStatus, BackupSnapshotInfo } from './bridge/types';
import { emitStandalone, registerStandaloneLogBridge, standaloneListeners } from './bridge/shared';

// --- Standalone stateful simulation (0 network requests for spec ui-check / vite preview) ---

export interface StandaloneState {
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

export function makeSeededProbe(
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

export const defaultSftpFs = (): Map<string, { content: string; isDir: boolean; binary?: boolean; mode: string; readonly?: boolean }> =>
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

function seedDemoIsoToday(hourCap: number, minuteCap: number): string {
  const now = new Date();
  const h = Math.min(now.getHours(), hourCap);
  const m = h === now.getHours() ? Math.min(now.getMinutes(), minuteCap) : minuteCap;
  return new Date(now.getFullYear(), now.getMonth(), now.getDate(), h, m, 0, 0).toISOString();
}

function seedDemoIsoDaysAgo(daysAgo: number, hour: number, minute: number): string {
  const now = new Date();
  return new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate() - daysAgo,
    hour,
    minute,
    0,
    0,
  ).toISOString();
}

function seedDemoIsoLocalDate(
  year: number,
  monthIndex: number,
  day: number,
  hour: number,
  minute: number,
): string {
  return new Date(year, monthIndex, day, hour, minute, 0, 0).toISOString();
}

export const standalone: StandaloneState = {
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
      createdAt: seedDemoIsoToday(9, 40),
      updatedAt: seedDemoIsoToday(10, 15),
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
      createdAt: seedDemoIsoToday(11, 0),
      updatedAt: seedDemoIsoToday(11, 5),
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
      createdAt: seedDemoIsoDaysAgo(1, 19, 30),
      updatedAt: seedDemoIsoDaysAgo(1, 19, 35),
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
      createdAt: seedDemoIsoLocalDate(2026, 10, 28, 18, 10),
      updatedAt: seedDemoIsoLocalDate(2026, 10, 28, 18, 15),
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
          createdAt: seedDemoIsoToday(10, 14),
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
          createdAt: seedDemoIsoToday(10, 15),
        },
      ],
    ],
    [
      'sess-demo-cron',
      [
        {
          id: 'msg-demo-cron-1',
          sessionId: 'sess-demo-cron',
          seq: 1,
          role: 'assistant',
          parts: [
            {
              type: 'tool-call',
              toolCallId: 'tc-cron-1',
              toolName: 'probe_telemetry_read',
              args: { hostId: 'sg-bgp-02', window: '1h' },
              status: 'ok',
              durationMs: 280,
              readOnly: true,
            },
            {
              type: 'tool-result',
              toolCallId: 'tc-cron-1',
              toolName: 'probe_telemetry_read',
              result: { hostId: 'sg-bgp-02', p50Ms: 54, p95Ms: 118, lossPct: 0.4 },
              durationMs: 280,
              readOnly: true,
            },
            {
              type: 'text',
              text: 'Hourly patrol detected a brief RTT spike on SG-BGP-02 (p95 118ms, 0.4% loss) that recovered to 54ms. No service restarts required.',
            },
          ],
          plainText:
            'Hourly patrol detected a brief RTT spike on SG-BGP-02 (p95 118ms, 0.4% loss) that recovered to 54ms. No service restarts required.',
          providerId: 'magpie-local',
          modelId: 'magpie/llama3.3-8b',
          latencyMs: 520,
          createdAt: seedDemoIsoToday(11, 5),
        },
      ],
    ],
    [
      'sess-demo-diag',
      [
        {
          id: 'msg-demo-diag-1',
          sessionId: 'sess-demo-diag',
          seq: 1,
          role: 'assistant',
          parts: [
            {
              type: 'tool-call',
              toolCallId: 'tc-diag-1',
              toolName: 'vps.facts.read',
              args: { hostId: 'bad-vps-04' },
              status: 'ok',
              durationMs: 410,
              readOnly: true,
            },
            {
              type: 'tool-result',
              toolCallId: 'tc-diag-1',
              toolName: 'vps.facts.read',
              result: { hostId: 'bad-vps-04', fraudScore: 88, lossPct: 12.5, rttMs: 310 },
              durationMs: 410,
              readOnly: true,
            },
            {
              type: 'text',
              text: 'Auto-Diag summary: Bad-VPS-04 tripped the fraud/loss circuit breaker (fraudScore=88, loss=12.5%, RTT=310ms). Recommended fallback is US-LAX-03.',
            },
          ],
          plainText:
            'Auto-Diag summary: Bad-VPS-04 tripped the fraud/loss circuit breaker (fraudScore=88, loss=12.5%, RTT=310ms). Recommended fallback is US-LAX-03.',
          providerId: 'opencode-go',
          modelId: 'glm-5',
          latencyMs: 780,
          createdAt: seedDemoIsoDaysAgo(1, 19, 35),
        },
      ],
    ],
    [
      'sess-demo-multihost',
      [
        {
          id: 'msg-demo-mh-1',
          sessionId: 'sess-demo-multihost',
          seq: 1,
          role: 'assistant',
          parts: [
            {
              type: 'text',
              text: 'Canary plan ready for JP-Tokyo-01 and SG-BGP-02: validate `/etc/sing-box/config.json` with `sing-box check`, reload JP-Tokyo-01 first, verify RTT < 60ms, then proceed to SG-BGP-02.',
            },
          ],
          plainText:
            'Canary plan ready for JP-Tokyo-01 and SG-BGP-02: validate /etc/sing-box/config.json with sing-box check, reload JP-Tokyo-01 first, verify RTT < 60ms, then proceed to SG-BGP-02.',
          providerId: 'magpie-local',
          modelId: 'magpie/qwen3-32b',
          latencyMs: 610,
          createdAt: seedDemoIsoLocalDate(2026, 10, 28, 18, 15),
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
  listeners: standaloneListeners,
};

export function scrubStandalone(msg: string): string {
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

export function applyStandalonePatch(req: PatchRequest): PatchOutcome {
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

registerStandaloneLogBridge({
  scrub: scrubStandalone,
  appendLog(entry: LogEntry) {
    standalone.logs = [...standalone.logs.slice(-199), entry];
  },
  drainEarlyLogs(early: LogEntry[]) {
    if (early.length > 0) {
      standalone.logs = [...standalone.logs, ...early].slice(-200);
    }
  },
});
