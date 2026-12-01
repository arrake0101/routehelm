import {
  DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  DEFAULT_PROBE_FALLBACK_PORT,
  DEFAULT_PROBE_WORKER_NAME,
  defaultProbeHubSettings,
  normalizeHostTelemetryFrame,
  normalizeProbeHubStatus,
  type DeployCloudflareHubRequest,
  type DeployCloudflareHubResult,
  type DeployHostHubRequest,
  type DeployHostHubResult,
  type DeployProbeToHostsRequest,
  type DeployProbeToHostsResult,
  type HostTelemetryFrame,
  type ProbeActiveBackend,
  type ProbeHubSettings,
  type ProbeHubStatus,
  type RotateHubTokensResult,
  type TelemetrySparklinePoint,
  type TestHubConnectionResult,
} from './probe-types';

const GIB = 1024 * 1024 * 1024;

interface StandaloneProbeState {
  config: ProbeHubSettings;
  status: ProbeHubStatus;
  frames: Map<string, HostTelemetryFrame>;
  tokenRev: number;
}

function deepClone<T>(v: T): T {
  return JSON.parse(JSON.stringify(v)) as T;
}

function buildSparkline(baseCt: number, baseCu: number, baseCm: number, baseCpu: number): TelemetrySparklinePoint[] {
  const baseTime = Date.parse('2026-12-01T06:00:00Z');
  const points: TelemetrySparklinePoint[] = [];
  const deltas = [-3, -1, 2, 0, 4, -2, 1, 3, -1, 0, 2, -2];
  for (let i = 0; i < deltas.length; i++) {
    const d = deltas[i];
    points.push({
      ts: new Date(baseTime + i * 5 * 60_000).toISOString(),
      CT: Math.max(1, Math.round(baseCt + d * 1.4)),
      CU: Math.max(1, Math.round(baseCu + d * 1.1)),
      CM: Math.max(1, Math.round(baseCm + d * 1.8)),
      cpuPct: Math.max(1, Math.min(99, Math.round(baseCpu + d))),
      rxBps: Math.max(12_000, (180 + i * 14 + d * 10) * 1024),
      txBps: Math.max(8_000, (120 + i * 9 + d * 8) * 1024),
    });
  }
  return points;
}

function resolveBackend(cfg: ProbeHubSettings): { backend: ProbeActiveBackend; endpoint: string } {
  if (cfg.mode === 'disabled') return { backend: 'none', endpoint: '' };
  const cfEndpoint = (cfg.cfCustomDomain || cfg.cfWorkerUrl || '').trim();
  const hostEndpoint = (cfg.fallbackPublicBaseUrl || '').trim();
  if (cfg.mode === 'cloudflare') {
    return cfEndpoint ? { backend: 'cloudflare', endpoint: cfEndpoint } : { backend: 'none', endpoint: '' };
  }
  if (cfg.mode === 'host') {
    return hostEndpoint ? { backend: 'host', endpoint: hostEndpoint } : { backend: 'none', endpoint: '' };
  }
  // auto: CF preferred -> fallback host
  if (cfEndpoint) return { backend: 'cloudflare', endpoint: cfEndpoint };
  if (hostEndpoint) return { backend: 'host', endpoint: hostEndpoint };
  return { backend: 'none', endpoint: '' };
}

function createInitialState(): StandaloneProbeState {
  const now = '2026-12-01T06:55:00Z';
  const config: ProbeHubSettings = {
    ...defaultProbeHubSettings(),
    mode: 'auto',
    cfAccountId: 'demo-cf-acct-01',
    cfTokenSecretRef: 'vault://probe/cf_api_token',
    cfWorkerName: DEFAULT_PROBE_WORKER_NAME,
    cfWorkerUrl: 'https://routehelm-probe-hub.demo.workers.dev',
    fallbackHostId: 'jp-tokyo-01',
    fallbackPublicBaseUrl: 'https://probe.example.com/probe',
    fallbackPort: DEFAULT_PROBE_FALLBACK_PORT,
    writeSecretRef: 'vault://probe/hub_write_master',
    readSecretRef: 'vault://probe/hub_read_token',
    autoLinkSubscriptions: true,
    monthlyQuotaWarnPct: DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  };

  const seededFrames: HostTelemetryFrame[] = [
    {
      hostId: 'jp-tokyo-01',
      reportedAt: now,
      online: true,
      uptimeSec: 18 * 86400 + 6 * 3600,
      cpuPct: 16.4,
      memUsedMb: 448,
      memTotalMb: 2048,
      swapUsedMb: 0,
      diskUsedPct: 19.2,
      netRxBps: 4.8 * 1024 * 1024,
      netTxBps: 6.2 * 1024 * 1024,
      monthRxBytes: 142 * GIB,
      monthTxBytes: 170 * GIB,
      carrierRttMs: { CT: 41, CU: 37, CM: 48 },
      lossPct: 0.0,
      agentVersion: 'cfsm-1.4.2',
      sparkline: buildSparkline(41, 37, 48, 16),
    },
    {
      hostId: 'sg-bgp-02',
      reportedAt: now,
      online: true,
      uptimeSec: 9 * 86400 + 11 * 3600,
      cpuPct: 24.8,
      memUsedMb: 1024,
      memTotalMb: 4096,
      swapUsedMb: 64,
      diskUsedPct: 31.5,
      netRxBps: 9.4 * 1024 * 1024,
      netTxBps: 11.1 * 1024 * 1024,
      monthRxBytes: 220 * GIB,
      monthTxBytes: 260 * GIB,
      carrierRttMs: { CT: 58, CU: 52, CM: 64 },
      lossPct: 0.2,
      agentVersion: 'cfsm-1.4.2',
      sparkline: buildSparkline(58, 52, 64, 25),
    },
    {
      hostId: 'us-lax-03',
      reportedAt: now,
      online: true,
      uptimeSec: 32 * 86400 + 2 * 3600,
      cpuPct: 9.2,
      memUsedMb: 340,
      memTotalMb: 2048,
      swapUsedMb: 0,
      diskUsedPct: 14.0,
      netRxBps: 1.9 * 1024 * 1024,
      netTxBps: 2.3 * 1024 * 1024,
      monthRxBytes: 85 * GIB,
      monthTxBytes: 105 * GIB,
      carrierRttMs: { CT: 138, CU: 144, CM: 156 },
      lossPct: 0.4,
      agentVersion: 'cfsm-1.4.2',
      sparkline: buildSparkline(138, 144, 156, 9),
    },
    {
      hostId: 'bad-vps-04',
      reportedAt: now,
      online: true,
      uptimeSec: 2 * 86400 + 4 * 3600,
      cpuPct: 79.5,
      memUsedMb: 912,
      memTotalMb: 1024,
      swapUsedMb: 256,
      diskUsedPct: 84.3,
      netRxBps: 18.6 * 1024 * 1024,
      netTxBps: 21.4 * 1024 * 1024,
      monthRxBytes: 470 * GIB,
      monthTxBytes: 495 * GIB,
      carrierRttMs: { CT: 295, CU: 268, CM: 332 },
      lossPct: 9.8,
      agentVersion: 'cfsm-1.4.2',
      sparkline: buildSparkline(295, 268, 332, 80),
    },
  ];

  const frames = new Map<string, HostTelemetryFrame>();
  for (const f of seededFrames) {
    frames.set(f.hostId, f);
  }

  const resolved = resolveBackend(config);
  const status: ProbeHubStatus = {
    configuredMode: config.mode,
    activeBackend: resolved.backend,
    activeEndpoint: resolved.endpoint,
    connectionState: resolved.backend === 'none' ? 'disabled' : 'connected',
    lastPushAt: now,
    onlineHosts: seededFrames.filter((f) => f.online).length,
    totalHosts: seededFrames.length,
    lastError: '',
    wsReconnectCount: 0,
  };

  return { config, status, frames, tokenRev: 1 };
}

let state: StandaloneProbeState | null = null;

function getState(): StandaloneProbeState {
  if (!state) {
    state = createInitialState();
  }
  return state;
}

export function resetStandaloneProbeState(): void {
  state = createInitialState();
}

export function standaloneGetProbeHubConfig(): ProbeHubSettings {
  return deepClone(getState().config);
}

export function standaloneGetHubStatus(): ProbeHubStatus {
  const st = getState();
  const resolved = resolveBackend(st.config);
  const list = Array.from(st.frames.values());
  st.status = {
    ...st.status,
    configuredMode: st.config.mode,
    activeBackend: resolved.backend,
    activeEndpoint: resolved.endpoint,
    connectionState:
      st.config.mode === 'disabled'
        ? 'disabled'
        : resolved.backend === 'none'
          ? 'disconnected'
          : st.status.connectionState === 'disabled'
            ? 'connected'
            : st.status.connectionState,
    onlineHosts: list.filter((f) => f.online).length,
    totalHosts: list.length,
  };
  return deepClone(normalizeProbeHubStatus(st.status));
}

export function standaloneGetAllTelemetry(): HostTelemetryFrame[] {
  return Array.from(getState().frames.values()).map((f) =>
    deepClone(normalizeHostTelemetryFrame(f)),
  );
}

export function standaloneGetHostTelemetry(hostId: string): HostTelemetryFrame | null {
  const found = getState().frames.get(hostId);
  return found ? deepClone(normalizeHostTelemetryFrame(found)) : null;
}

export function standaloneSaveHubConfig(cfg: ProbeHubSettings): ProbeHubSettings {
  const st = getState();
  const port = cfg.fallbackPort ?? DEFAULT_PROBE_FALLBACK_PORT;
  if (!Number.isInteger(port) || port < 1024 || port > 65535) {
    throw new Error('fallbackPort must be between 1024 and 65535');
  }
  const warnPct = cfg.monthlyQuotaWarnPct ?? DEFAULT_MONTHLY_QUOTA_WARN_PCT;
  if (!Number.isInteger(warnPct) || warnPct < 50 || warnPct > 100) {
    throw new Error('monthlyQuotaWarnPct must be between 50 and 100');
  }
  st.config = {
    ...st.config,
    ...cfg,
    cfWorkerName: (cfg.cfWorkerName || DEFAULT_PROBE_WORKER_NAME).trim(),
    fallbackPort: port,
    monthlyQuotaWarnPct: warnPct,
  };
  const resolved = resolveBackend(st.config);
  st.status = {
    ...st.status,
    configuredMode: st.config.mode,
    activeBackend: resolved.backend,
    activeEndpoint: resolved.endpoint,
    connectionState:
      st.config.mode === 'disabled'
        ? 'disabled'
        : resolved.backend === 'none'
          ? 'disconnected'
          : 'connected',
    lastError: '',
  };
  return deepClone(st.config);
}

export function standaloneDeployCloudflareHub(
  req: DeployCloudflareHubRequest,
): DeployCloudflareHubResult {
  const st = getState();
  const acct = req.accountId.trim();
  if (!acct) throw new Error('Cloudflare Account ID is required');
  if (!req.apiToken?.trim() && !req.tokenSecretRef?.trim() && !st.config.cfTokenSecretRef) {
    throw new Error('Cloudflare API Token is required');
  }
  const workerName = (req.workerName || st.config.cfWorkerName || DEFAULT_PROBE_WORKER_NAME).trim();
  const workerUrl = req.customDomain?.trim()
    ? req.customDomain.trim()
    : `https://${workerName}.${acct.slice(0, 8)}.workers.dev`;
  st.config = {
    ...st.config,
    cfAccountId: acct,
    cfTokenSecretRef: req.tokenSecretRef?.trim() || st.config.cfTokenSecretRef || 'vault://probe/cf_api_token',
    cfWorkerName: workerName,
    cfWorkerUrl: workerUrl,
    cfCustomDomain: req.customDomain?.trim() || '',
    writeSecretRef: st.config.writeSecretRef || 'vault://probe/hub_write_master',
    readSecretRef: st.config.readSecretRef || 'vault://probe/hub_read_token',
  };
  const now = new Date().toISOString();
  st.status = {
    ...standaloneGetHubStatus(),
    activeBackend: st.config.mode === 'host' ? 'host' : 'cloudflare',
    activeEndpoint: st.config.mode === 'host' ? (st.config.fallbackPublicBaseUrl || workerUrl) : workerUrl,
    connectionState: 'connected',
    lastPushAt: now,
    lastError: '',
  };
  return {
    ok: true,
    workerUrl,
    healthOk: true,
    writeSecretRef: st.config.writeSecretRef,
    readSecretRef: st.config.readSecretRef,
    tokenSecretRef: st.config.cfTokenSecretRef,
    message: 'Cloudflare Worker + ProbeHubDO (SQLite) deployed and /healthz verified',
    status: deepClone(st.status),
  };
}

export function standaloneDeployHostHub(req: DeployHostHubRequest): DeployHostHubResult {
  const st = getState();
  if (!req.hostId.trim()) throw new Error('fallback hostId is required');
  if (!req.confirmCaddyInit) {
    throw new Error('Explicit confirmation (confirmCaddyInit=true) is required to configure host Caddy /probe/* route');
  }
  const port = req.port ?? st.config.fallbackPort ?? DEFAULT_PROBE_FALLBACK_PORT;
  const endpoint = (req.publicBaseUrl || st.config.fallbackPublicBaseUrl || `https://${req.hostId}.example.com/probe`).trim();
  st.config = {
    ...st.config,
    fallbackHostId: req.hostId.trim(),
    fallbackPublicBaseUrl: endpoint,
    fallbackPort: port,
    writeSecretRef: st.config.writeSecretRef || 'vault://probe/hub_write_master',
    readSecretRef: st.config.readSecretRef || 'vault://probe/hub_read_token',
  };
  const now = new Date().toISOString();
  st.status = {
    ...standaloneGetHubStatus(),
    connectionState: 'connected',
    lastPushAt: now,
    lastError: '',
  };
  return {
    ok: true,
    endpoint,
    healthOk: true,
    caddyConfigured: true,
    writeSecretRef: st.config.writeSecretRef,
    readSecretRef: st.config.readSecretRef,
    message: `Host probe hub running on 127.0.0.1:${port} behind managed Caddy /probe/* block and /probe/healthz verified`,
    status: deepClone(st.status),
  };
}

export function standaloneTestHubConnection(): TestHubConnectionResult {
  const status = standaloneGetHubStatus();
  if (status.activeBackend === 'none') {
    return {
      ok: false,
      activeBackend: 'none',
      endpoint: '',
      latencyMs: 0,
      onlineHosts: 0,
      message: 'No active probe hub configured',
      error: 'Configure Cloudflare Worker or a fallback public host first',
    };
  }
  return {
    ok: true,
    activeBackend: status.activeBackend,
    endpoint: status.activeEndpoint,
    latencyMs: status.activeBackend === 'cloudflare' ? 28 : 44,
    onlineHosts: status.onlineHosts,
    message: `WebSocket & /healthz PASS (${status.activeBackend})`,
  };
}

export function standaloneReconnectHub(): ProbeHubStatus {
  const st = getState();
  const status = standaloneGetHubStatus();
  if (status.activeBackend !== 'none') {
    st.status = {
      ...status,
      connectionState: 'connected',
      lastPushAt: new Date().toISOString(),
      lastError: '',
      wsReconnectCount: status.wsReconnectCount + 1,
    };
  }
  return deepClone(st.status);
}

export function standaloneRotateHubTokens(confirm: boolean): RotateHubTokensResult {
  if (!confirm) {
    throw new Error('Explicit confirmation is required to rotate probe hub secrets');
  }
  const st = getState();
  st.tokenRev += 1;
  st.config.writeSecretRef = `vault://probe/hub_write_master_v${st.tokenRev}`;
  st.config.readSecretRef = `vault://probe/hub_read_token_v${st.tokenRev}`;
  const status = standaloneReconnectHub();
  return {
    ok: true,
    writeSecretRef: st.config.writeSecretRef,
    readSecretRef: st.config.readSecretRef,
    redeployedHosts: st.frames.size,
    warnings: [],
    message: `Rotated HMAC write master & read token (rev ${st.tokenRev}) and reconnected WS receiver`,
    status,
  };
}

export function standaloneDeployProbeToHosts(
  req: DeployProbeToHostsRequest,
): DeployProbeToHostsResult {
  const st = getState();
  const ids = Array.isArray(req.hostIds) ? req.hostIds.filter(Boolean) : [];
  if (ids.length === 0) throw new Error('Select at least one host to deploy probe agent');
  const now = new Date().toISOString();
  const results = ids.map((hostId) => {
    if (!st.frames.has(hostId)) {
      st.frames.set(hostId, {
        hostId,
        reportedAt: now,
        online: true,
        uptimeSec: 3600,
        cpuPct: 12,
        memUsedMb: 256,
        memTotalMb: 2048,
        swapUsedMb: 0,
        diskUsedPct: 15,
        netRxBps: 512 * 1024,
        netTxBps: 640 * 1024,
        monthRxBytes: 12 * GIB,
        monthTxBytes: 18 * GIB,
        carrierRttMs: { CT: 45, CU: 42, CM: 51 },
        lossPct: 0,
        agentVersion: 'cfsm-1.4.2',
        sparkline: buildSparkline(45, 42, 51, 12),
      });
    }
    return {
      hostId,
      ok: true,
      message: 'Installed lightweight probe agent with derived per-host HMAC write token',
    };
  });
  return {
    total: results.length,
    succeeded: results.length,
    failed: 0,
    results,
    message: `Deployed probe agent to ${results.length}/${results.length} host(s)`,
  };
}
