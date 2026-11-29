import { afterEach, describe, expect, it } from 'vitest';
import { SettingsApi } from '@/lib/bridge';
import {
  applyOpsToSettings,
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

  it('accepts both legacy settings.json with export.refundTicketLocale and new settings.json without export', () => {
    const withoutExport = defaultSettings();
    delete withoutExport.export;
    expect(validateSettingsClient(withoutExport).valid).toBe(true);

    const legacyWithExport = {
      ...defaultSettings(),
      export: { refundTicketLocale: 'en-US' },
    };
    const res = validateSettingsClient(legacyWithExport);
    expect(res.valid).toBe(true);
    expect(res.settings?.export?.refundTicketLocale).toBe('en-US');
  });
});
