import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test as base, expect, type Page } from '@playwright/test';
import type { E2eEnvReadyPayload } from './global-setup';
import { attachErrorTracker, assertScreenInvariants, type ErrorTracker } from './invariants';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
export const REPO_ROOT = path.resolve(__dirname, '..', '..');
export const LEGACY_DATA_DIR = path.join(REPO_ROOT, 'data');

export interface StartedAppInstance {
  instanceId: string;
  appUrl: string;
  tmpProfile: string;
  homeDir: string;
}

export interface DataFileSnapshot {
  sha256: string;
  mtime?: string | number;
  size?: number;
}

export function getE2eEnv(): E2eEnvReadyPayload {
  if (process.env.RH_E2E_ENV_JSON) {
    return JSON.parse(process.env.RH_E2E_ENV_JSON) as E2eEnvReadyPayload;
  }
  if (process.env.RH_E2E_ENV_FILE && fs.existsSync(process.env.RH_E2E_ENV_FILE)) {
    return JSON.parse(fs.readFileSync(process.env.RH_E2E_ENV_FILE, 'utf8')) as E2eEnvReadyPayload;
  }
  throw new Error('E2E env not initialized. Ensure globalSetup ran or RH_E2E_ENV_JSON is set.');
}

async function httpJson<T = unknown>(
  url: string,
  method = 'GET',
  body?: unknown,
): Promise<{ status: number; data: T }> {
  const res = await fetch(url, {
    method,
    headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  const text = await res.text();
  let parsed: T;
  try {
    parsed = (text ? JSON.parse(text) : {}) as T;
  } catch {
    parsed = { raw: text } as unknown as T;
  }
  return { status: res.status, data: parsed };
}

export class CtrlClient {
  constructor(public readonly env: E2eEnvReadyPayload) {}

  get ctrlUrl(): string {
    return this.env.ctrlUrl.replace(/\/+$/, '');
  }

  async startApp(opts?: {
    envOverrides?: Record<string, string>;
    preSeedLocales?: Record<string, string>;
    preSeedSettingsJson?: string;
  }): Promise<StartedAppInstance> {
    const { status, data } = await httpJson<StartedAppInstance>(
      `${this.ctrlUrl}/app/start`,
      'POST',
      opts ?? {},
    );
    if (status >= 400 || !data.appUrl) {
      throw new Error(`POST /app/start failed (${status}): ${JSON.stringify(data)}`);
    }
    return data;
  }

  async stopApp(instanceId: string): Promise<void> {
    await httpJson(`${this.ctrlUrl}/app/stop`, 'POST', { instanceId });
  }

  async restartApp(
    instanceId: string,
    envOverrides?: Record<string, string>,
  ): Promise<StartedAppInstance> {
    const { status, data } = await httpJson<StartedAppInstance>(
      `${this.ctrlUrl}/app/restart`,
      'POST',
      { instanceId, envOverrides },
    );
    if (status >= 400 || !data.appUrl) {
      throw new Error(`POST /app/restart failed (${status}): ${JSON.stringify(data)}`);
    }
    return data;
  }

  async sshReset(): Promise<void> {
    await httpJson(`${this.ctrlUrl}/ssh/reset`, 'POST', {});
  }

  async sshForceAuthFail(hostId: string, fail: boolean): Promise<void> {
    await httpJson(`${this.ctrlUrl}/ssh/force-auth-fail`, 'POST', { hostId, fail });
  }

  async sshJournalErrors(hostId: string, enabled: boolean): Promise<void> {
    await httpJson(`${this.ctrlUrl}/ssh/journal-errors`, 'POST', { hostId, enabled });
  }

  async sshBannerDrop(hostId: string, drop: boolean): Promise<void> {
    await httpJson(`${this.ctrlUrl}/ssh/banner-drop`, 'POST', { hostId, drop });
  }

  async sshServiceFault(
    hostId: string,
    serviceFault: boolean,
    failE2E = false,
  ): Promise<void> {
    await httpJson(`${this.ctrlUrl}/ssh/service-fault`, 'POST', {
      hostId,
      serviceFault,
      failE2E,
    });
  }

  async sshSpeedtestFault(
    hostId: string,
    exitCode: number,
    errMsg = '',
    malformed = false,
  ): Promise<void> {
    await httpJson(`${this.ctrlUrl}/ssh/speedtest-fault`, 'POST', {
      hostId,
      exitCode,
      errMsg,
      malformed,
    });
  }

  async sshReturnRouteFault(hostId: string, fail: boolean): Promise<void> {
    await httpJson(`${this.ctrlUrl}/ssh/return-route-fault`, 'POST', { hostId, fail });
  }

  async sshDrop(hostId: string): Promise<void> {
    await httpJson(`${this.ctrlUrl}/ssh/drop`, 'POST', { hostId });
  }

  async sshRegisterProfile(profile: Record<string, unknown>): Promise<Record<string, unknown>> {
    const { status, data } = await httpJson<Record<string, unknown>>(
      `${this.ctrlUrl}/ssh/register-profile`,
      'POST',
      profile,
    );
    if (status >= 400) {
      throw new Error(`POST /ssh/register-profile failed (${status}): ${JSON.stringify(data)}`);
    }
    return data;
  }

  async sshAudit(
    hostId: string,
  ): Promise<{ hostId?: string; entries: Array<Record<string, unknown>>; mutatingCount: number }> {
    const { data } = await httpJson<{
      hostId?: string;
      entries?: Array<Record<string, unknown>>;
      mutatingCount?: number;
    }>(`${this.ctrlUrl}/ssh/audit?hostId=${encodeURIComponent(hostId)}`);
    return {
      hostId: data.hostId ?? hostId,
      entries: data.entries ?? [],
      mutatingCount: data.mutatingCount ?? 0,
    };
  }

  async snapshotDataHashes(): Promise<Record<string, DataFileSnapshot>> {
    const { status, data } = await httpJson<{
      root?: string;
      count?: number;
      files?: Record<string, DataFileSnapshot>;
    }>(`${this.ctrlUrl}/data/snapshot-hashes`, 'POST', {});
    if (status >= 400) {
      throw new Error(`POST /data/snapshot-hashes failed (${status})`);
    }
    return data.files ?? {};
  }

  // Fixture #2 (agentHttp) helpers
  get agentControlUrl(): string {
    const ah = (this.env.agentHttp ?? {}) as Record<string, string>;
    const url = ah.controlUrl || ah.oaiUrl || ah.openaiUrl || '';
    return url.replace(/\/v1\/?$/, '').replace(/\/+$/, '');
  }

  async setMagpieState(opts: {
    running: boolean;
    models?: string[];
    latencyMs?: number;
  }): Promise<void> {
    await httpJson(`${this.agentControlUrl}/__test__/magpie/state`, 'POST', opts);
  }

  async setModelsDevMode(mode: 'ok' | 'http500' | 'timeout' | 'malformed_json'): Promise<void> {
    await httpJson(`${this.agentControlUrl}/__test__/modelsdev/mode`, 'POST', { mode });
  }

  async setLlmRules(rules: Array<Record<string, unknown>>): Promise<void> {
    await httpJson(`${this.agentControlUrl}/__test__/llm/rules`, 'POST', { rules });
  }

  async clearLlmRules(): Promise<void> {
    await httpJson(`${this.agentControlUrl}/__test__/llm/rules`, 'DELETE');
  }

  async registerInspectorSecrets(
    secrets: Array<{
      id?: string;
      value: string;
      allowedTarget?: string;
      allowedHeader?: string;
      allowedProvider?: string;
    }>,
  ): Promise<void> {
    const normalized = secrets.map((s) => {
      const target = s.allowedTarget ?? s.allowedProvider ?? '';
      return {
        value: s.value,
        allowedTarget: target,
        allowedHeader: s.allowedHeader ?? (target ? 'Authorization' : ''),
      };
    });
    await httpJson(`${this.agentControlUrl}/__test__/inspector/register-secrets`, 'POST', {
      secrets: normalized,
    });
  }

  async getInspectorRequests(): Promise<Array<Record<string, unknown>>> {
    const { data } = await httpJson<{ requests?: Array<Record<string, unknown>> } | Array<Record<string, unknown>>>(
      `${this.agentControlUrl}/__test__/inspector/requests`,
    );
    return Array.isArray(data) ? data : (data.requests ?? []);
  }

  async clearInspectorRequests(): Promise<void> {
    await httpJson(`${this.agentControlUrl}/__test__/inspector/requests`, 'DELETE');
  }

  async assertInspectorNoLeaks(): Promise<void> {
    const { status, data } = await httpJson<{ ok?: boolean; violations?: unknown[] }>(
      `${this.agentControlUrl}/__test__/inspector/assert-no-leaks`,
      'POST',
      {},
    );
    expect(status, `inspector assert-no-leaks failed: ${JSON.stringify(data)}`).toBe(200);
    expect(data.ok).toBe(true);
  }

  // Fixture #3 (releaseServer) helpers
  get releaseBaseUrl(): string {
    const rel = (this.env.release ?? {}) as Record<string, string>;
    const url = rel.baseUrl || rel.releasesUrl || '';
    return url.replace(/\/releases\/?$/, '').replace(/\/+$/, '');
  }

  async setReleaseMode(
    mode:
      | 'normal'
      | 'tampered_sha256'
      | 'tampered_ed25519_sig'
      | 'malformed_manifest'
      | 'missing_sig'
      | 'network_timeout'
      | 'mid_stream_abort'
      | 'http_503'
      | 'downgrade_version',
  ): Promise<void> {
    await httpJson(`${this.releaseBaseUrl}/_test/mode`, 'POST', { mode });
  }

  async setReleaseVersion(channel: 'stable' | 'beta', version: string): Promise<void> {
    await httpJson(`${this.releaseBaseUrl}/_test/version`, 'POST', { channel, version });
  }

  async getReleaseRequests(): Promise<Array<Record<string, unknown>>> {
    const { data } = await httpJson<{ requests?: Array<Record<string, unknown>> } | Array<Record<string, unknown>>>(
      `${this.releaseBaseUrl}/_test/requests`,
    );
    return Array.isArray(data) ? data : (data.requests ?? []);
  }

  async clearReleaseRequests(): Promise<void> {
    await httpJson(`${this.releaseBaseUrl}/_test/requests`, 'DELETE');
  }
}

export function appPageUrl(appUrl: string): string {
  const clean = appUrl.replace(/\/+$/, '');
  return `${clean}/?api=${encodeURIComponent(clean)}`;
}

const BOOT_RPC_PATHS = [
  '/api/rpc/SettingsService.GetSettings',
  '/api/rpc/I18nService.ListLocales',
  '/api/rpc/VaultService.ListCredentials',
  '/api/rpc/LogService.ListLogs',
  '/api/rpc/AgentService.UnreadCronCount',
  '/api/rpc/WorkflowService.ListActiveCronSessions',
  '/api/rpc/UpdaterService.GetStatus',
  '/api/rpc/UpdaterService.ListSnapshots',
] as const;

async function waitForAppBoot(page: Page, trigger: () => Promise<unknown>): Promise<void> {
  let navCommitted = false;
  const onNavigated = (frame: import('@playwright/test').Frame) => {
    if (frame === page.mainFrame()) {
      navCommitted = true;
    }
  };
  page.on('framenavigated', onNavigated);
  try {
    const bootPromises = BOOT_RPC_PATHS.map((rpcPath) =>
      page
        .waitForResponse((res) => navCommitted && res.url().includes(rpcPath), {
          timeout: 15_000,
        })
        .then((res) =>
          Promise.race([
            res.finished().then(() => res).catch(() => res),
            new Promise<null>((resolve) => setTimeout(() => resolve(null), 15_000)),
          ]),
        )
        .catch(() => null),
    );
    await trigger();
    await Promise.all(bootPromises);
    await page.waitForTimeout(50);
    await page.evaluate(
      () =>
        new Promise<void>((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
        ),
    );
  } finally {
    page.off('framenavigated', onNavigated);
  }
}

export async function gotoApp(page: Page, appUrl: string): Promise<void> {
  await waitForAppBoot(page, () => page.goto(appPageUrl(appUrl)));
}

export async function reloadApp(page: Page): Promise<void> {
  await waitForAppBoot(page, () => page.reload());
}

const bridgeTokenCache = new Map<string, string>();

async function getBridgeToken(cleanBaseUrl: string, forceRefresh = false): Promise<string> {
  if (!forceRefresh) {
    const cached = bridgeTokenCache.get(cleanBaseUrl);
    if (cached) return cached;
  }
  const resp = await fetch(`${cleanBaseUrl}/`);
  if (!resp.ok) {
    throw new Error(`Failed to fetch ${cleanBaseUrl}/ for bridge token (${resp.status})`);
  }
  const html = await resp.text();
  const match = html.match(/<meta\s+name="rh-bridge-token"\s+content="([^"]+)"/i);
  const tok = match ? match[1].trim() : '';
  if (tok) {
    bridgeTokenCache.set(cleanBaseUrl, tok);
  }
  return tok;
}

export async function rpcRaw<T = unknown>(
  appUrl: string,
  method: string,
  params: Record<string, unknown> = {},
): Promise<{ status: number; result?: T; error?: { code: string; message: string; details?: unknown } }> {
  const clean = appUrl.replace(/\/+$/, '');
  const send = async (tok: string) => {
    const headers: Record<string, string> = { 'Content-Type': 'application/json' };
    if (tok) {
      headers['Authorization'] = `Bearer ${tok}`;
    }
    return fetch(`${clean}/api/rpc/${method}`, {
      method: 'POST',
      headers,
      body: JSON.stringify(params),
    });
  };
  let tok = await getBridgeToken(clean, false);
  let res = await send(tok);
  if (res.status === 401) {
    tok = await getBridgeToken(clean, true);
    res = await send(tok);
  }
  const data = (await res.json()) as {
    result?: T;
    error?: { code: string; message: string; details?: unknown };
  };
  return { status: res.status, ...data };
}

export async function rpc<T = unknown>(
  appUrl: string,
  method: string,
  params: Record<string, unknown> = {},
): Promise<T> {
  const out = await rpcRaw<T>(appUrl, method, params);
  if (out.status >= 400 || out.error) {
    throw new Error(
      `RPC ${method} failed (${out.status}): ${JSON.stringify(out.error ?? out)}`,
    );
  }
  return out.result as T;
}

export function scanDirForPlaintext(dirPath: string, needle: string): string[] {
  const hits: string[] = [];
  if (!fs.existsSync(dirPath)) return hits;
  const walk = (cur: string) => {
    for (const entry of fs.readdirSync(cur, { withFileTypes: true })) {
      const full = path.join(cur, entry.name);
      if (entry.isDirectory()) {
        if (entry.name === 'webview2') continue;
        walk(full);
      } else {
        try {
          const buf = fs.readFileSync(full);
          if (buf.includes(needle)) {
            hits.push(full);
          }
        } catch {
          // ignore unreadable lock files
        }
      }
    }
  };
  walk(dirPath);
  return hits;
}

export function readSettingsJson(homeDir: string): Record<string, unknown> {
  const raw = fs.readFileSync(path.join(homeDir, 'settings.json'), 'utf8');
  return JSON.parse(raw) as Record<string, unknown>;
}

export async function seedStandardVpsFleet(
  appUrl: string,
  env: E2eEnvReadyPayload,
  hostsToSeed: Array<'jp-tokyo-01' | 'sg-bgp-02' | 'us-lax-03' | 'bad-vps-04' | 'lxc-nat-05'> = [
    'jp-tokyo-01',
    'sg-bgp-02',
    'us-lax-03',
    'bad-vps-04',
  ],
): Promise<Record<string, { id: string; port: number; credRef: string }>> {
  const sshInfo = (env.ssh ?? {}) as Record<string, unknown>;
  const ports = (sshInfo.ports ?? {}) as Record<string, number>;
  const defaultPass = String(sshInfo.defaultPassword ?? sshInfo.password ?? 'Tr0ub4dor&3!TestPass');
  const rsaKey = String(sshInfo.rsaKeyPem ?? sshInfo.rsaPrivateKeyPem ?? '');
  const edKey = String(sshInfo.ed25519KeyPem ?? sshInfo.ed25519PrivateKeyPem ?? '');

  const meta: Record<
    string,
    { name: string; username: string; role: string; tags: string[]; authKind: string; secret: string; provider: string; bw: number; portRange?: string }
  > = {
    'jp-tokyo-01': {
      name: 'JP-Tokyo-01',
      username: 'root',
      role: 'direct',
      tags: ['直连', '日本'],
      authKind: 'ssh_password',
      secret: defaultPass,
      provider: 'Vultr',
      bw: 1000,
    },
    'sg-bgp-02': {
      name: 'SG-BGP-02',
      username: 'ubuntu',
      role: 'relay',
      tags: ['中转', '新加坡'],
      authKind: rsaKey ? 'ssh_private_key' : 'ssh_password',
      secret: rsaKey || defaultPass,
      provider: 'AWS-Lightsail',
      bw: 2000,
    },
    'us-lax-03': {
      name: 'US-LAX-03',
      username: 'root',
      role: 'landing',
      tags: ['落地', '美国'],
      authKind: edKey ? 'ssh_private_key' : 'ssh_password',
      secret: edKey || defaultPass,
      provider: 'RackNerd',
      bw: 1500,
    },
    'bad-vps-04': {
      name: 'Bad-VPS-04',
      username: 'root',
      role: 'direct',
      tags: ['直连', '试用'],
      authKind: 'ssh_password',
      secret: defaultPass,
      provider: 'CheapVPS',
      bw: 1000,
    },
    'lxc-nat-05': {
      name: 'LXC-NAT-05',
      username: 'root',
      role: 'general',
      tags: ['通用运维', 'NAT'],
      authKind: 'ssh_password',
      secret: defaultPass,
      provider: 'NAT-Host',
      bw: 500,
      portRange: '10000-10050',
    },
  };

  const out: Record<string, { id: string; port: number; credRef: string }> = {};
  for (const key of hostsToSeed) {
    const port = ports[key];
    if (!port) {
      throw new Error(`Missing Fixture #1 port for profile ${key} in env.ssh.ports`);
    }
    const spec = meta[key];
    const added = await rpc<{ host?: { id: string; credRef: string }; id?: string; credRef?: string }>(
      appUrl,
      'HostService.AddHost',
      {
        name: spec.name,
        host: '127.0.0.1',
        port,
        username: spec.username,
        authKind: spec.authKind,
        secret: spec.secret,
        role: spec.role,
        tags: spec.tags,
        provider: spec.provider,
        monthlyBwGb: spec.bw,
        portRange: spec.portRange,
      },
    );
    const id = added.host?.id ?? added.id ?? '';
    const credRef = added.host?.credRef ?? added.credRef ?? '';
    if (!id) {
      throw new Error(`HostService.AddHost returned unexpected payload: ${JSON.stringify(added)}`);
    }
    out[key] = { id, port, credRef };
  }
  return out;
}

export async function approvePendingSettingsHitlModal(page: Page): Promise<void> {
  const modal = page.getByTestId('hitl-diff-modal');
  await expect(modal).toBeVisible();
  await page.getByTestId('hitl-approve-btn').click();
  await expect(modal).toBeHidden();
}

export async function rejectPendingSettingsHitlModal(page: Page): Promise<void> {
  const modal = page.getByTestId('hitl-diff-modal');
  await expect(modal).toBeVisible();
  await page.getByTestId('hitl-reject-btn').click();
  await expect(modal).toBeHidden();
}

export async function selectCossOption(
  page: Page,
  triggerTestId: string,
  optionLabelOrValue: string | RegExp,
): Promise<void> {
  await page.getByTestId(triggerTestId).click();
  const opt = page.getByRole('option', { name: optionLabelOrValue }).first();
  await expect(opt).toBeVisible();
  await opt.click();
}

export const test = base.extend<{
  env: E2eEnvReadyPayload;
  ctrl: CtrlClient;
  app: StartedAppInstance;
  errors: ErrorTracker;
  checkInvariants: (label?: string, allow5xx?: boolean, allowConsoleErrors?: boolean) => Promise<void>;
}>({
  env: async ({}, use) => {
    await use(getE2eEnv());
  },
  ctrl: async ({ env }, use) => {
    const client = new CtrlClient(env);
    await client.sshReset().catch(() => {});
    await client.clearLlmRules().catch(() => {});
    await client.clearInspectorRequests().catch(() => {});
    await client.setMagpieState({ running: true }).catch(() => {});
    await client.setModelsDevMode('ok').catch(() => {});
    await client.setReleaseMode('normal').catch(() => {});
    await client.clearReleaseRequests().catch(() => {});
    await use(client);
  },
  app: async ({ ctrl }, use) => {
    const instance = await ctrl.startApp();
    try {
      await use(instance);
    } finally {
      await ctrl.stopApp(instance.instanceId).catch(() => {});
    }
  },
  errors: async ({ page, app }, use) => {
    const tracker = attachErrorTracker(page, app.appUrl);
    try {
      await use(tracker);
    } finally {
      tracker.dispose();
    }
  },
  checkInvariants: async ({ page, errors }, use) => {
    await use(async (label?: string, allow5xx = false, allowConsoleErrors = false) => {
      await assertScreenInvariants(page, {
        label,
        tracker: errors,
        allowServer5xx: allow5xx,
        allowConsoleErrors,
      });
    });
  },
});

export { expect };
