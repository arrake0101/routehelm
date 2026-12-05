import { formatHostAddress } from '../host-format';
import { normalizeCFPanelServerDTO, normalizeCFSMThemeState, normalizeCloudflareTokenTemplate, normalizeHostTelemetryFrame, normalizeMonitorSnapshot, normalizeProbeHubStatus, normalizeVerifyCloudflareTokenResult, type AdoptPanelServerRequest, type AdoptPanelServerResult, type ApplyCFSMThemeRequest, type ApplyCFSMThemeResult, type CFPanelServerDTO, type CFSMThemeState, type ClearDeployCFTokenResult, type CloudflareTokenTemplate, type ConnectCFServerMonitorRequest, type ConnectCFServerMonitorResult, type DeployCFServerMonitorRequest, type DeployCFServerMonitorResult, type DeployCloudflareHubRequest, type DeployCloudflareHubResult, type DeployHostHubRequest, type DeployHostHubResult, type DeployProbeToHostsRequest, type DeployProbeToHostsResult, type HostTelemetryFrame, type MonitorSnapshotDTO, type PreviewCFSMThemeResult, type ProbeHubSettings, type ProbeHubStatus, type RotateHubTokensResult, type TestHubConnectionResult, type VerifyCloudflareTokenResult } from '../probe-types';
import { parseHostAutoTags } from '../host-tags';
import { setHostsSnapshot } from '../runtime-stores';
import type { PhysicalNICInfo, PhysicalDirectResult, SingBoxClientBundleRequest, SingBoxClientBundle, SpeedtestV1Request, SpeedtestProtocolMetric, SpeedtestV1Summary, HostRecord, ProbeSnapshot, AddHostInput, AddHostResult, UpdateHostInput, HostLogRecord, HostWorkflowRunRecord, SshSessionSnapshot, ActiveSessionInfo, RemoteFileEntry, SftpProgressEvent, TextPreview, SaveFileResult } from './types';
import { detectRuntimeMode, getHttpApiBase, getHttpBridgeToken, getHttpAuthHeaders, callBackend, makeSeededProbe, defaultSftpFs, standalone, loadStandaloneRuntime, emitStandalone, scrubStandalone, LogsApi } from './shared';
import { VaultApi } from './settings';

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

export const ProbeApi = {
  async getMonitorSnapshot(): Promise<MonitorSnapshotDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeMonitorSnapshot(
        await callBackend<MonitorSnapshotDTO>('ProbeService.GetMonitorSnapshot', {}, []),
      );
    }
    const rt = await import('../probe-standalone');
    return rt.standaloneGetMonitorSnapshot();
  },

  async refreshMonitor(): Promise<MonitorSnapshotDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeMonitorSnapshot(
        await callBackend<MonitorSnapshotDTO>('ProbeService.RefreshMonitor', {}, []),
      );
    }
    const rt = await import('../probe-standalone');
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
