import { formatHostAddress } from '../host-format';
import { parseHostAutoTags } from '../host-tags';
import type {
  ApplyCFSMThemeRequest,
  ApplyCFSMThemeResult,
  ClearDeployCFTokenResult,
  ConnectCFServerMonitorRequest,
  ConnectCFServerMonitorResult,
  DeployCFServerMonitorRequest,
  DeployCFServerMonitorResult,
  ProbeHubSettings,
  SetLocalCFSMThemeRequest,
  SetLocalCFSMThemeResult,
} from '../probe-types';
import type {
  ActiveSessionInfo,
  AddHostInput,
  AddHostResult,
  HostLogRecord,
  HostRecord,
  PhysicalDirectResult,
  PhysicalNICInfo,
  ProbeSnapshot,
  SshSessionSnapshot,
  UpdateHostInput,
} from '../bridge/types';
import { emitStandalone, loadStandaloneRuntime, LogsApi } from '../bridge/shared';
import { defaultSftpFs, makeSeededProbe, scrubStandalone, standalone } from '../standalone-bridge-state';
import { HostsApi } from '../bridge/host';
import { VaultApi } from '../bridge/settings';

export const standaloneHostsApi = {
  async list(): Promise<HostRecord[]> {
    return standalone.hosts.map((h) => ({ ...h }));
  },

  async get(id: string): Promise<HostRecord> {
    const found = standalone.hosts.find((h) => h.id === id);
    if (!found) throw new Error(`Host not found: ${id}`);
    return { ...found };
  },

  async create(input: AddHostInput): Promise<AddHostResult> {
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
      hostKeyFp: targetEndpointChanged || input.resetHostKey ? '' : cur.hostKeyFp,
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

  async resetHostKey(id: string): Promise<HostRecord> {
    const idx = standalone.hosts.findIndex((h) => h.id === id);
    if (idx < 0) throw new Error(`Host not found: ${id}`);
    const cur = standalone.hosts[idx];
    const now = new Date().toISOString();
    const updated: HostRecord = {
      ...cur,
      hostKeyFp: '',
      updatedAt: now,
    };
    standalone.hosts[idx] = updated;
    standalone.sshSessions.delete(id);
    standalone.hostLogs.unshift({
      id: `hlog-${Date.now()}`,
      hostId: id,
      category: 'system',
      level: 'info',
      source: 'host.reset_key',
      message: `Reset SSH host key fingerprint for ${cur.name}`,
      metaJson: '{}',
      createdAt: now,
    });
    LogsApi.publishLocal('system', 'info', 'host.reset_key', `Reset SSH host key fingerprint for ${cur.name}`);
    emitStandalone('vps:updated', updated);
    return { ...updated };
  },

  async delete(id: string): Promise<void> {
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

  async setHostMutedAutoTags(hostId: string, cleanMuted: string[]): Promise<HostRecord> {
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
    return [
      { name: 'WLAN', ipv4: ['192.168.1.24'], isUp: true, isDefault: true },
      { name: 'Ethernet', ipv4: ['192.168.1.10'], isUp: true, isDefault: false },
    ];
  },

  async probePhysicalDirect(hostId: string, preferredNic = ''): Promise<PhysicalDirectResult> {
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
    const merged: Partial<ProbeSnapshot> = { ...prev, hostId, directProbe: direct, probedAt: now };
    host.probeJson = JSON.stringify(merged);
    emitStandalone('probe:updated', merged);
    emitStandalone('vps:updated', host);
    return direct;
  },

  async runReadOnlyAudit(hostId: string, preferredNic = ''): Promise<ProbeSnapshot> {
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

  async listLogs(hostId: string, limit = 100): Promise<HostLogRecord[]> {
    return standalone.hostLogs.filter((l) => l.hostId === hostId).slice(0, limit);
  },
};

export const standaloneSshApi = {
  async openOrAttach(hostId: string, cols = 100, rows = 30): Promise<SshSessionSnapshot> {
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
    const sess = Array.from(standalone.sshSessions.values()).find((s) => s.sessionId === sessionId);
    if (!sess) return;
    const out = data.includes('\n') || data.includes('\r') ? `${data.trim()}\r\n${sess.hostId}:${sess.cwd}# ` : data;
    sess.scrollback += out;
    sess.seq += 1;
    emitStandalone('ssh:data', { type: 'data', sessionId, hostId: sess.hostId, data: out, seq: sess.seq });
  },

  async resize(sessionId: string, cols: number, rows: number): Promise<void> {
    const sess = Array.from(standalone.sshSessions.values()).find((s) => s.sessionId === sessionId);
    if (sess) {
      sess.cols = cols;
      sess.rows = rows;
    }
  },

  async closeSession(sessionId: string): Promise<void> {
    for (const [hid, s] of standalone.sshSessions.entries()) {
      if (s.sessionId === sessionId) {
        standalone.sshSessions.delete(hid);
        emitStandalone('ssh:state', { type: 'state', sessionId, hostId: hid, state: 'disconnected' });
      }
    }
  },

  async listActiveSessions(): Promise<ActiveSessionInfo[]> {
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

  async prepareAgentDiagnostic(excerpt: string): Promise<string> {
    return scrubStandalone(excerpt);
  },
};

export const standaloneProbeSettingsSync = {
  async saveHubConfig(cfg: ProbeHubSettings): Promise<ProbeHubSettings> {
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

  async deployCFServerMonitor(req: DeployCFServerMonitorRequest): Promise<DeployCFServerMonitorResult> {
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

  async connectCFServerMonitor(req: ConnectCFServerMonitorRequest): Promise<ConnectCFServerMonitorResult> {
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

  async applyCFSMTheme(req: ApplyCFSMThemeRequest): Promise<ApplyCFSMThemeResult> {
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneApplyCFSMTheme(req);
    if (res.defaultSaved) {
      standalone.settings = { ...standalone.settings, probeHub: rt.standaloneGetProbeHubConfig() };
      emitStandalone('settings:updated', standalone.settings);
    }
    return res;
  },

  async setLocalCFSMTheme(req: SetLocalCFSMThemeRequest): Promise<SetLocalCFSMThemeResult> {
    const rt = await import('../probe-standalone');
    const res = rt.standaloneSetLocalCFSMTheme(req);
    if (req.persist !== false) {
      standalone.settings = { ...standalone.settings, probeHub: rt.standaloneGetProbeHubConfig() };
      emitStandalone('settings:updated', standalone.settings);
    }
    return res;
  },
};
