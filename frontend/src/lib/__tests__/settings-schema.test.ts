import { afterEach, describe, expect, it } from 'vitest';
import { SettingsApi } from '@/lib/bridge';
import {
  applyOpsToSettings,
  classifyPath,
  defaultSettings,
  diffSettings,
  validatePatchPath,
  validateSettingsClient,
} from '@/lib/settings-schema';

describe('Settings Schema Validation, Diffing & Prototype Pollution Guard', () => {
  afterEach(() => {
    delete (Object.prototype as Record<string, unknown>).polluted;
    delete (Object.prototype as Record<string, unknown>).pwned;
  });

  it('rejects prototype pollution segments in validatePatchPath, applyOpsToSettings, and SettingsApi.patch', async () => {
    for (const badPath of [
      '__proto__.polluted',
      'appearance.__proto__.polluted',
      'constructor.prototype.pwned',
      'ui.prototype.bad',
      '',
      'appearance..mode',
    ]) {
      expect(() => validatePatchPath(badPath)).toThrow();
      expect(() => applyOpsToSettings(defaultSettings(), [{ path: badPath, value: true }])).toThrow();
      await expect(
        SettingsApi.patch({ ops: [{ path: badPath, value: true }], caller: 'user' }),
      ).rejects.toThrow();
    }

    expect(({} as Record<string, unknown>).polluted).toBeUndefined();
    expect(({} as Record<string, unknown>).pwned).toBeUndefined();
  });

  it('rejects forbidden own keys in validateSettingsClient even when parsed from JSON', () => {
    const raw = JSON.parse(
      `{"appearance":${JSON.stringify(defaultSettings().appearance)},"__proto__":{"polluted":true}}`,
    ) as unknown;
    const res = validateSettingsClient(raw);
    expect(res.valid).toBe(false);
    expect(res.errors.some((e) => e.includes('Forbidden key'))).toBe(true);
  });

  it('validates terminal.palette, appearance.overrides, vault:// secretRef, and proxy/mirror URLs', () => {
    const badPalette = defaultSettings();
    badPalette.terminal.palette.background = 'javascript:alert(1)';
    badPalette.terminal.palette.cursor = 'not-a-color';
    const pRes = validateSettingsClient(badPalette);
    expect(pRes.valid).toBe(false);
    expect(pRes.errors).toEqual(
      expect.arrayContaining([
        expect.stringContaining('terminal.palette.background'),
        expect.stringContaining('terminal.palette.cursor'),
      ]),
    );

    const badOverrides = defaultSettings();
    badOverrides.appearance.overrides = { 'bad-key': '#ffffff', '--rh-primary': 'url(x)' };
    const oRes = validateSettingsClient(badOverrides);
    expect(oRes.valid).toBe(false);
    expect(oRes.errors.length).toBeGreaterThanOrEqual(2);

    const badSecret = defaultSettings();
    badSecret.agent.providers['opencode-go'].secretRef = 'sk-plaintext-secret';
    const sRes = validateSettingsClient(badSecret);
    expect(sRes.valid).toBe(false);
    expect(sRes.errors.some((e) => e.includes('vault://'))).toBe(true);

    const traversalSecret = defaultSettings();
    traversalSecret.agent.providers['opencode-go'].secretRef = 'vault://providers/../escape';
    expect(validateSettingsClient(traversalSecret).valid).toBe(false);

    const badUrls = defaultSettings();
    badUrls.updater.customProxyUrl = 'ftp://invalid.example:21';
    badUrls.updater.mirrorUrl = 'file:///etc/passwd';
    const uRes = validateSettingsClient(badUrls);
    expect(uRes.valid).toBe(false);
    expect(uRes.errors).toEqual(
      expect.arrayContaining([
        expect.stringContaining('updater.customProxyUrl'),
        expect.stringContaining('updater.mirrorUrl'),
      ]),
    );
  });

  it('computes leaf diffs accurately and detects high-risk paths in diffSettings', () => {
    const base = defaultSettings();
    const next = defaultSettings();
    next.appearance.mode = 'dark';
    next.appearance.overrides = { '--rh-primary': '#0f766e' };
    next.updater.mirrorUrl = 'https://mirror.example.com/releases';
    next.agent.providers['opencode-go'].enabled = true;

    const diff = diffSettings(base, next);
    const paths = diff.ops.map((o) => o.path);
    expect(paths).toContain('appearance.mode');
    expect(paths).toContain('appearance.overrides');
    expect(paths).toContain('updater.mirrorUrl');
    expect(paths).toContain('agent.providers');
    expect(diff.hasHighRisk).toBe(true);
    expect(diff.diffs.some((d) => d.path === 'updater.mirrorUrl' && d.risk === 'high')).toBe(true);

    const rebuilt = applyOpsToSettings(base, diff.ops);
    expect(rebuilt.appearance.mode).toBe('dark');
    expect(rebuilt.appearance.overrides?.['--rh-primary']).toBe('#0f766e');
    expect(rebuilt.updater.mirrorUrl).toBe('https://mirror.example.com/releases');
  });

  it('accepts clean defaults and legacy export.refundTicketLocale while rejecting invalid export or unknown top-level keys', () => {
    const clean = defaultSettings();
    expect(clean.export).toBeUndefined();
    expect(validateSettingsClient(clean).valid).toBe(true);

    // Real-world pre-Wave-8 ~/.routehelm/settings.json payload returned by Go SettingsService.GetSettings()
    const legacyWithExport = {
      ...defaultSettings(),
      export: { refundTicketLocale: 'zh-CN' },
      connectors: undefined,
    };
    expect(validateSettingsClient(legacyWithExport).valid).toBe(true);
    expect(validateSettingsClient({ ...defaultSettings(), export: {} }).valid).toBe(true);
    expect(validateSettingsClient({ ...defaultSettings(), export: null }).valid).toBe(true);
    expect(validateSettingsClient({ ...defaultSettings(), connectors: null }).valid).toBe(true);

    // Invalid export structure or unknown nested/top-level fields remain strictly rejected
    const badExportNested = {
      ...defaultSettings(),
      export: { refundTicketLocale: 'en-US', unexpectedKey: true },
    };
    const badNestedRes = validateSettingsClient(badExportNested);
    expect(badNestedRes.valid).toBe(false);
    expect(badNestedRes.errors.join(' ')).toContain('Unknown field in export');

    const badExportType = { ...defaultSettings(), export: 'en-US' };
    expect(validateSettingsClient(badExportType).valid).toBe(false);

    const unknownTopLevel = { ...defaultSettings(), unknownLegacyField: 123 };
    const unknownRes = validateSettingsClient(unknownTopLevel);
    expect(unknownRes.valid).toBe(false);
    expect(unknownRes.errors.join(' ')).toContain('Unknown top-level field: unknownLegacyField');
  });

  it('maintains Go <-> Frontend schema round-trip parity for Go-serialized Settings, nullables, palette, workflow, and connectors', () => {
    // Exact shape produced by Go json.Marshal(config.DefaultSettings()) + legacy export + valid connector
    const goSerialized = JSON.parse(
      JSON.stringify({
        $schema: 'routehelm://schemas/settings.v1.json',
        appearance: {
          mode: 'light',
          theme: 'routehelm-daylight',
          density: 'balanced',
          radius: 8,
        },
        terminal: {
          fontSize: 12,
          heartbeatSec: 30,
          scrollback: 5000,
          palette: {
            background: '#0b1220',
            foreground: '#e2e8f0',
            cursor: '',
            selectionBackground: '#1e3a5f',
          },
        },
        ui: {
          locale: 'zh-CN',
          railExpanded: false,
          logBarExpanded: false,
        },
        export: {
          refundTicketLocale: 'zh-CN',
        },
        agent: {
          autonomy: 'controlled',
          replyLanguage: 'follow-prompt',
          capabilities: {
            uiNav: true,
            settingsPatch: true,
            vpsRead: true,
            vpsManage: true,
            vaultInput: true,
            logSearch: true,
            workflowEdit: true,
            workflowDispatch: true,
            sshExec: true,
            sftpTransfer: false,
            apiConnectors: false,
          },
          providers: {
            'magpie-local': {
              kind: 'magpie',
              endpoint: 'http://127.0.0.1:3425/v1',
              enabled: true,
              priority: 1,
              models: ['magpie-default'],
            },
            'opencode-go': {
              kind: 'opencode-go',
              endpoint: 'https://opencode.ai/zen/v1',
              secretRef: 'vault://providers/opencode_01',
              enabled: false,
              priority: 2,
              models: ['glm-5', 'kimi-k2.5'],
            },
          },
          routing: {
            primary: 'magpie-local',
            fallback: 'opencode-go',
            patrolModel: 'magpie-local',
          },
        },
        connectors: [
          {
            id: 'narwhal',
            name: 'Narwhal API',
            baseUrl: 'https://api.narwhal.test/v2',
            allowedHosts: ['api.narwhal.test'],
            authType: 'header',
            secretRef: 'vault://connector/narwhal',
            enabled: true,
          },
        ],
        workflow: {
          autoBackup: true,
          defaultMode: 'canary',
          defaultFailPolicy: 'stop_on_error',
        },
        updater: {
          channel: 'stable',
          checkInterval: 'daily',
          downloadPolicy: 'notify-only',
          proxyMode: 'system',
          autoBackupConfig: true,
          installOnQuit: false,
        },
      }),
    );
    expect(validateSettingsClient(goSerialized).valid).toBe(true);

    // Reject mismatches that Go also rejects (wrong $schema, workflow enum, provider kind/scope, embedded creds, null provider)
    const badSchema = { ...defaultSettings(), $schema: 'routehelm://schemas/unknown.json' };
    expect(validateSettingsClient(badSchema).valid).toBe(false);

    const badWorkflow = defaultSettings();
    (badWorkflow.workflow as unknown as Record<string, unknown>).defaultMode = 'invalid';
    expect(validateSettingsClient(badWorkflow).valid).toBe(false);

    const badProviderScope = defaultSettings();
    badProviderScope.agent.providers['opencode-go'].secretRef = 'vault://ssh/wrong_scope';
    expect(validateSettingsClient(badProviderScope).valid).toBe(false);

    const badProviderCredUrl = defaultSettings();
    badProviderCredUrl.agent.providers['opencode-go'].endpoint = 'https://user:pass@opencode.ai/zen/v1';
    expect(validateSettingsClient(badProviderCredUrl).valid).toBe(false);

    const nullProviderEntry = defaultSettings();
    (nullProviderEntry.agent.providers as unknown as Record<string, unknown>).broken = null;
    expect(validateSettingsClient(nullProviderEntry).valid).toBe(false);

    const badConnector = defaultSettings();
    badConnector.connectors = [
      {
        id: 'dup',
        name: 'A',
        baseUrl: 'https://api.example.com',
        allowedHosts: ['api.example.com'],
        authType: 'bearer',
        secretRef: 'vault://providers/wrong_scope',
        enabled: true,
      },
      {
        id: 'dup',
        name: 'B',
        baseUrl: 'https://api.example.com',
        allowedHosts: [],
        authType: 'bearer',
        enabled: true,
      },
    ];
    const connRes = validateSettingsClient(badConnector);
    expect(connRes.valid).toBe(false);
    expect(connRes.errors.join(' ')).toContain('vault://connector/');
    expect(connRes.errors.join(' ')).toContain('duplicate connector id');
    expect(connRes.errors.join(' ')).toContain('allowedHosts');
  });

  it('classifies agent.maxToolRounds as low risk and validates integer range 0..500', () => {
    expect(classifyPath('agent.maxToolRounds')).toBe('low');
    expect(defaultSettings().agent.maxToolRounds).toBe(0);

    for (const validVal of [0, 30, 500]) {
      const s = defaultSettings();
      s.agent.maxToolRounds = validVal;
      expect(validateSettingsClient(s).valid).toBe(true);
    }

    for (const invalidVal of [-1, 501, 12.5, '20']) {
      const s = defaultSettings();
      (s.agent as unknown as Record<string, unknown>).maxToolRounds = invalidVal;
      const res = validateSettingsClient(s);
      expect(res.valid).toBe(false);
      expect(res.errors.join(' ')).toContain('agent.maxToolRounds');
    }
  });
});
