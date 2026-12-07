import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  ProbeApi,
  normalizeCFPanelServerDTO,
  normalizeCFSMThemeState,
  normalizeCloudflareTokenTemplate,
  normalizeProbeHubStatus,
  normalizeVerifyCloudflareTokenResult,
  type ProbeHubStatus,
} from '../bridge';
import { resetStandaloneProbeState } from '../probe-standalone';
import { applyMonitorSnapshot, getMonitorMetaSnapshot, isSameProbeHubStatus, resetRuntimeStores } from '../runtime-stores';
import { classifyPath, defaultSettings, validateSettingsClient } from '../settings-schema';

describe('Wave 30 Native CF-Server-Monitor ProbeApi & Schema Contract', () => {
  beforeEach(() => {
    resetStandaloneProbeState();
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('standalone getCloudflareTokenTemplate builds Feishu-style pre-filled CF URL with base and optional custom-domain permissions', async () => {
    const baseTpl = await ProbeApi.getCloudflareTokenTemplate(false);
    expect(baseTpl.includeCustomDomain).toBe(false);
    expect(baseTpl.name).toBe('RouteHelm-CF-Server-Monitor-Deploy');
    expect(baseTpl.url).toContain('https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=');
    expect(baseTpl.url).toContain('accountId=*&zoneId=all');
    expect(baseTpl.permissions.map((p) => `${p.key}:${p.type}`)).toEqual([
      'workers_scripts:edit',
      'd1:edit',
      'workers_routes:edit',
      'account_settings:read',
    ]);

    const customTpl = await ProbeApi.getCloudflareTokenTemplate(true);
    expect(customTpl.includeCustomDomain).toBe(true);
    expect(customTpl.permissions.map((p) => `${p.key}:${p.type}`)).toEqual([
      'workers_scripts:edit',
      'd1:edit',
      'workers_routes:edit',
      'account_settings:read',
      'zone:read',
      'dns:edit',
    ]);
  });

  it('standalone verify, deploy, connect, clearDeployCFToken, and listPanelServers obey #685 contract', async () => {
    const invalid = await ProbeApi.verifyCloudflareToken('invalid');
    expect(invalid.valid).toBe(false);
    expect(invalid.accounts).toEqual([]);

    const valid = await ProbeApi.verifyCloudflareToken('cf-scoped-demo-token-123456');
    expect(valid.valid).toBe(true);
    expect(valid.accounts.length).toBeGreaterThan(0);
    expect(valid.zones.length).toBeGreaterThan(0);
    expect(valid.hasCustomDomainPerm).toBe(true);

    const deployed = await ProbeApi.deployCFServerMonitor({
      apiToken: 'cf-scoped-demo-token-123456',
      accountId: valid.accounts[0].id,
      workerName: 'cf-server-monitor',
      customDomain: 'status.example.com',
      keepDeployToken: true,
    });
    expect(deployed.ok).toBe(true);
    expect(deployed.panelUrl).toBe('https://status.example.com');
    expect(deployed.apiSecretRef).toBe('vault://probe/cfsm_api_secret');
    expect(deployed.customDomainBound).toBe(true);
    expect(deployed.status?.hasApiSecret).toBe(true);
    expect(deployed.status?.hasDeployToken).toBe(true);
    expect(deployed.status?.protocol).toBe('cfsm');

    const cleared = await ProbeApi.clearDeployCFToken();
    expect(cleared.ok).toBe(true);
    expect(cleared.clearedCount).toBe(1);
    const statusAfterClear = await ProbeApi.getHubStatus();
    expect(statusAfterClear.hasDeployToken).toBe(false);
    expect(statusAfterClear.hasApiSecret).toBe(true);

    const connected = await ProbeApi.connectCFServerMonitor({
      panelUrl: 'https://panel.example.com/',
      apiSecret: 'my-secret-value',
    });
    expect(connected.ok).toBe(true);
    expect(connected.panelUrl).toBe('https://panel.example.com');
    expect(connected.apiSecretRef).toBe('vault://probe/cfsm_api_secret');
    expect(connected.onlineCount).toBeGreaterThan(0);

    const servers = await ProbeApi.listPanelServers();
    expect(servers.length).toBeGreaterThan(0);
    expect(servers[0]).toMatchObject({
      serverId: expect.any(String),
      name: expect.any(String),
      online: true,
    });
  });

  it('normalizers guard null slices/fields and isSameProbeHubStatus tracks additive CFSM fields', () => {
    const tpl = normalizeCloudflareTokenTemplate({
      url: 'https://dash.cloudflare.com',
      name: 'test',
      includeCustomDomain: false,
      permissions: null as unknown as [],
    });
    expect(tpl.permissions).toEqual([]);

    const verify = normalizeVerifyCloudflareTokenResult({
      valid: true,
      status: 'active',
      accounts: null as unknown as [],
      zones: null as unknown as [],
      hasCustomDomainPerm: false,
    });
    expect(verify.accounts).toEqual([]);
    expect(verify.zones).toEqual([]);

    const srv = normalizeCFPanelServerDTO({
      serverId: 'srv-1',
      name: 'Node 1',
      online: true,
      cpuPct: 12.5,
      memPct: 30,
      memUsedMb: 512,
      memTotalMb: 2048,
      diskUsedPct: 15,
      netInSpeed: 1024,
      netOutSpeed: 2048,
      lastUpdated: '2026-12-03T00:00:00Z',
    });
    expect(srv.serverId).toBe('srv-1');

    const a: ProbeHubStatus = normalizeProbeHubStatus({
      configuredMode: 'cfsm',
      activeBackend: 'cfsm',
      activeEndpoint: 'https://status.example.com',
      connectionState: 'connected',
      lastPushAt: '2026-12-03T00:00:00Z',
      onlineHosts: 1,
      totalHosts: 1,
      lastError: '',
      wsReconnectCount: 0,
      panelUrl: 'https://status.example.com',
      hasApiSecret: true,
      hasDeployToken: true,
      protocol: 'cfsm',
    });
    const b: ProbeHubStatus = { ...a, hasDeployToken: false };
    expect(isSameProbeHubStatus(a, a)).toBe(true);
    expect(isSameProbeHubStatus(a, b)).toBe(false);
  });

  it('validateSettingsClient accepts additive CFSM ProbeHubSettings and rejects plaintext secrets', () => {
    const validSettings = defaultSettings();
    validSettings.probeHub = {
      ...validSettings.probeHub,
      mode: 'cfsm',
      endpoint: 'https://status.example.com',
      apiSecretRef: 'vault://probe/cfsm_api_secret',
      appPasswordRef: 'vault://probe/cfsm_app_password',
      d1DatabaseId: 'd1-uuid-1234',
    };
    const okRes = validateSettingsClient(validSettings);
    expect(okRes.valid).toBe(true);

    const badSettings = defaultSettings();
    badSettings.probeHub = {
      ...badSettings.probeHub,
      mode: 'cfsm',
      endpoint: 'https://status.example.com',
      apiSecretRef: 'raw-plaintext-secret-not-vault',
    };
    const badRes = validateSettingsClient(badSettings);
    expect(badRes.valid).toBe(false);
    expect(badRes.errors.join(' ')).toContain('probeHub.apiSecretRef');

    const themeLayoutSettings = defaultSettings();
    themeLayoutSettings.probeHub = {
      ...themeLayoutSettings.probeHub,
      mode: 'cfsm',
      defaultThemeUrl: 'https://raw.githubusercontent.com/huilang-me/CFSM-Theme-Store/main/themes/aurora/index.html',
      dashboardLayout: 'atlas',
    };
    expect(validateSettingsClient(themeLayoutSettings).valid).toBe(true);

    const badLayoutSettings = defaultSettings();
    badLayoutSettings.probeHub = {
      ...badLayoutSettings.probeHub,
      mode: 'cfsm',
      dashboardLayout: 'invalid_layout' as 'cards',
    };
    const badLayoutRes = validateSettingsClient(badLayoutSettings);
    expect(badLayoutRes.valid).toBe(false);
    expect(badLayoutRes.errors.join(' ')).toContain('probeHub.dashboardLayout');

    for (const skin of [
      'sync',
      'routehelm',
      'lumina',
      'horizon',
      'atlas',
      'crt',
      'official-default',
      'emerald',
      'luminaplus',
      'ascii-pond',
      'stardew-monitor',
      'glyphscape',
      'custom',
    ]) {
      const s = defaultSettings();
      s.probeHub = { ...s.probeHub, mode: 'cfsm', dashboardTheme: skin };
      expect(validateSettingsClient(s).valid).toBe(true);
    }

    const badThemeSettings = defaultSettings();
    badThemeSettings.probeHub = {
      ...badThemeSettings.probeHub,
      mode: 'cfsm',
      dashboardTheme: '../bad theme!',
    };
    const badThemeRes = validateSettingsClient(badThemeSettings);
    expect(badThemeRes.valid).toBe(false);
    expect(badThemeRes.errors.join(' ')).toContain('probeHub.dashboardTheme');

    const localThemeUrlSettings = defaultSettings();
    localThemeUrlSettings.probeHub = {
      ...localThemeUrlSettings.probeHub,
      mode: 'cfsm',
      localThemeUrl: 'https://github.com/volcano-1025/CFSM-Theme-LuminaPlus/tree/dist',
    };
    expect(validateSettingsClient(localThemeUrlSettings).valid).toBe(true);

    const badLocalUrlSettings = defaultSettings();
    badLocalUrlSettings.probeHub = {
      ...badLocalUrlSettings.probeHub,
      mode: 'cfsm',
      localThemeUrl: 'http://insecure.example.com/theme',
    };
    const badLocalUrlRes = validateSettingsClient(badLocalUrlSettings);
    expect(badLocalUrlRes.valid).toBe(false);
    expect(badLocalUrlRes.errors.join(' ')).toContain('probeHub.localThemeUrl');

    const badLocalHostSettings = defaultSettings();
    badLocalHostSettings.probeHub = {
      ...badLocalHostSettings.probeHub,
      mode: 'cfsm',
      localThemeUrl: 'https://evil.example.com/theme',
    };
    const badLocalHostRes = validateSettingsClient(badLocalHostSettings);
    expect(badLocalHostRes.valid).toBe(false);
    expect(badLocalHostRes.errors.join(' ')).toContain('probeHub.localThemeUrl');

    expect(classifyPath('probeHub.dashboardLayout')).toBe('low');
    expect(classifyPath('probeHub.dashboardTheme')).toBe('low');
    expect(classifyPath('probeHub.localThemeUrl')).toBe('low');
    expect(classifyPath('probeHub.endpoint')).toBe('high');
  });

  it('standalone CFSM theme catalog has all 19 real themes (15 bundled, 4 on-demand) and supports getLocalPanelInfo/setLocalCFSMTheme', async () => {
    const initialThemes = await ProbeApi.listCFSMThemes();
    expect(initialThemes.themes).toHaveLength(19);
    expect(initialThemes.themes.filter((t) => t.bundled)).toHaveLength(15);
    expect(initialThemes.themes.filter((t) => !t.bundled).map((t) => t.id)).toEqual([
      'pulse',
      'stardew-monitor',
      'emerald-light',
      'cfsmonond',
    ]);

    const initialLocal = await ProbeApi.getLocalPanelInfo();
    expect(initialLocal.activeThemeId).toBe('official-default');
    expect(initialLocal.iframeUrl).toBe('/__cfsm_preview/official-default/?v=1');
    expect(initialLocal.bundledThemes).toHaveLength(15);

    const switched = await ProbeApi.setLocalCFSMTheme({
      themeId: 'luminaplus',
      themeOptions: { layout: 'compact' },
      persist: true,
    });
    expect(switched.applied).toBe(true);
    expect(switched.info.activeThemeId).toBe('luminaplus');
    expect(switched.info.themeSource).toBe('bundled');
    expect(switched.info.iframeUrl).toBe('/__cfsm_preview/luminaplus/?v=2');
    const mirrored = JSON.parse(
      window.localStorage.getItem('rh-cfsm-standalone-theme-options') || '{}',
    ) as Record<string, Record<string, unknown>>;
    expect(mirrored.luminaplus).toEqual({ layout: 'compact' });

    const aliased = await ProbeApi.setLocalCFSMTheme({ themeId: 'atlas', persist: true });
    expect(aliased.info.activeThemeId).toBe('emerald');
    expect(aliased.info.iframeUrl).toBe('/__cfsm_preview/emerald/?v=3');

    await ProbeApi.setLocalCFSMTheme({ themeId: 'sync', persist: true });

    const horizon = initialThemes.themes.find((t) => t.id === 'horizon')!;
    await ProbeApi.applyCFSMTheme({
      themeUrl: horizon.themeUrl,
      siteTitle: 'RouteHelm Edge Grid',
      saveAsDefault: true,
    });
    const syncedLocal = await ProbeApi.getLocalPanelInfo();
    expect(syncedLocal.activeThemeId).toBe('horizon');
    expect(syncedLocal.iframeUrl).toContain('/__cfsm_preview/horizon/');

    const snap = await ProbeApi.getMonitorSnapshot();
    expect(snap.activeThemeUrl).toBe(horizon.themeUrl);
    expect(snap.activeThemeName).toBe('Horizon');
    expect(snap.siteTitle).toBe('RouteHelm Edge Grid');

    resetRuntimeStores();
    applyMonitorSnapshot(snap);
    expect(getMonitorMetaSnapshot().activeThemeUrl).toBe(horizon.themeUrl);

    await ProbeApi.applyCFSMTheme({
      themeUrl: '',
      siteTitle: '',
    });
    const resetSnap = await ProbeApi.getMonitorSnapshot();
    expect(resetSnap.activeThemeUrl).toBe('');
    expect(resetSnap.activeThemeName).toBe('Official Default');
    expect(resetSnap.siteTitle).toBe('');

    applyMonitorSnapshot(resetSnap);
    expect(getMonitorMetaSnapshot().activeThemeUrl).toBe('');
    expect(getMonitorMetaSnapshot().activeThemeName).toBe('Official Default');
    expect(getMonitorMetaSnapshot().siteTitle).toBe('');
  });

  it('Wave 30B standalone listCFSMThemes, applyCFSMTheme, previewCFSMTheme, adoptPanelServer & deploy themeUrl work end-to-end', async () => {
    const initialThemes = await ProbeApi.listCFSMThemes();
    expect(initialThemes.themes.length).toBeGreaterThanOrEqual(2);
    expect(initialThemes.canManage).toBe(true);

    const customTheme = initialThemes.themes.find((item) => Boolean(item.themeUrl))!;
    const preview = await ProbeApi.previewCFSMTheme(customTheme.themeUrl);
    expect(preview.ok).toBe(true);
    expect(preview.previewUrl).toContain('theme_url=');

    const applied = await ProbeApi.applyCFSMTheme({
      themeUrl: customTheme.themeUrl,
      siteTitle: 'My Fleet Status',
      themeOptions: { accent: '#2563eb' },
      saveAsDefault: true,
    });
    expect(applied.ok).toBe(true);
    expect(applied.activeThemeUrl).toBe(customTheme.themeUrl);
    expect(applied.defaultSaved).toBe(true);

    const refreshedThemes = await ProbeApi.listCFSMThemes();
    expect(refreshedThemes.activeThemeUrl).toBe(customTheme.themeUrl);
    expect(refreshedThemes.defaultThemeUrl).toBe(customTheme.themeUrl);
    expect(refreshedThemes.siteTitle).toBe('My Fleet Status');

    const deployed = await ProbeApi.deployCFServerMonitor({
      apiToken: 'cf-scoped-demo-token-123456',
      workerName: 'cf-server-monitor',
      themeUrl: customTheme.themeUrl,
    });
    expect(deployed.ok).toBe(true);
    expect(deployed.appliedThemeUrl).toBe(customTheme.themeUrl);

    const serversBefore = await ProbeApi.listPanelServers();
    const unbound = serversBefore.find((s) => !s.boundHostId);
    expect(unbound).toBeDefined();
    expect(unbound?.uptimeSec).toBeGreaterThan(0);

    const adopted = await ProbeApi.adoptPanelServer({
      serverId: unbound!.serverId,
      name: unbound!.name,
      ip: unbound!.ip,
      os: unbound!.os,
    });
    expect(adopted.ok).toBe(true);
    expect(adopted.action).toBe('adopted');
    expect(adopted.hostId).toBeTruthy();

    const serversAfter = await ProbeApi.listPanelServers();
    const nowBound = serversAfter.find((s) => s.serverId === unbound!.serverId);
    expect(nowBound?.boundHostId).toBe(adopted.hostId);

    const linked = await ProbeApi.adoptPanelServer({
      serverId: unbound!.serverId,
      hostId: 'jp-tokyo-01',
    });
    expect(linked.ok).toBe(true);
    expect(linked.action).toBe('linked');
    expect(linked.hostId).toBe('jp-tokyo-01');

    const normalizedNullThemes = normalizeCFSMThemeState({
      panelUrl: 'https://status.example.org',
      activeThemeUrl: '',
      activeThemeName: 'Official Default',
      themes: null as unknown as [],
      catalogSource: 'builtin',
      canManage: false,
    });
    expect(normalizedNullThemes.themes).toEqual([]);
  });
});
