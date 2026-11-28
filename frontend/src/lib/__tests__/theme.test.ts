import { describe, expect, it } from 'vitest';
import { defaultSettings } from '@/lib/settings-schema';
import {
  adaptLegacyTheme,
  applyThemeState,
  auditThemeWcag,
  BUILTIN_PRESETS,
  effectiveTokensFor,
  sanitizeThemeSlice,
  wcagContrastRatio,
} from '@/lib/theme';

describe('Theme Engine, Slice Sanitizer & WCAG Audit', () => {
  it('applies data-theme and density attributes cleanly', () => {
    applyThemeState({ mode: 'dark', theme: 'obsidian-charcoal-v2', density: 'compact', radius: 6 });
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
    expect(document.documentElement.getAttribute('data-density')).toBe('compact');
  });

  it('passes WCAG 2.1 AA (>= 4.5:1) on both builtin .spec/tokens.css presets', () => {
    for (const preset of BUILTIN_PRESETS) {
      const report = auditThemeWcag({
        mode: preset.mode,
        theme: preset.id,
        density: 'balanced',
        radius: 8,
      });
      expect(report.passed, `preset ${preset.id} failed`).toBe(true);
      expect(report.minRatio).toBeGreaterThanOrEqual(4.5);
    }
    expect(wcagContrastRatio('#0f172a', '#ffffff')).toBeGreaterThan(15);
  });

  it('strictly strips secrets, ui.locale, and updater.* on theme slice export/import', () => {
    const s = defaultSettings();
    s.agent.providers['opencode-go'].secretRef = 'vault://providers/opencode_01';
    s.ui.locale = 'zh-CN';
    s.updater.downloadPolicy = 'auto-download';

    const slice = sanitizeThemeSlice(s);
    const json = JSON.stringify(slice);
    expect(json).not.toContain('vault://');
    expect(json).not.toContain('zh-CN');
    expect(json).not.toContain('auto-download');
    expect(json).not.toContain('updater');

    const malicious = JSON.stringify({
      schemaVersion: 2,
      name: 'custom',
      mode: 'dark',
      ui: { locale: 'ru-RU' },
      updater: { downloadPolicy: 'auto-download' },
      agent: { autonomy: 'hot-preview' },
      appearance: { mode: 'dark', theme: 'obsidian-charcoal-v2', density: 'compact', radius: 6 },
    });
    const imported = adaptLegacyTheme(malicious);
    expect(imported.strippedKeys).toEqual(expect.arrayContaining(['ui', 'updater', 'agent']));
  });

  it('adapts legacy v1 active-theme.json cleanly and rejects poisoned vault/path metadata', () => {
    const res = adaptLegacyTheme({
      schemaVersion: 1,
      id: 'routehelm-daylight',
      mode: 'light',
      colors: { bgCanvas: '#F4F7FB', primary: '#0284C7' },
    });
    expect(res.slice.schemaVersion).toBe(2);
    expect(res.slice.appearance.overrides?.['--rh-bg-canvas']).toBe('#F4F7FB');

    expect(() =>
      adaptLegacyTheme(
        JSON.stringify({
          schemaVersion: 2,
          name: 'custom',
          mode: 'dark',
          appearance: { mode: 'dark', theme: 'vault://ssh/leak', density: 'balanced', radius: 8 },
        }),
      ),
    ).toThrow(/vault:\/\//);

    const darkTokens = effectiveTokensFor({
      mode: 'dark',
      theme: 'routehelm-daylight',
      density: 'balanced',
      radius: 8,
    });
    expect(darkTokens['--rh-bg-canvas']).toBe('#0a0b0e');
  });

  it('passes WCAG 2.1 AA for Teal accent override in both Light and Dark modes', () => {
    const lightTeal = auditThemeWcag({
      mode: 'light',
      theme: 'routehelm-daylight',
      density: 'balanced',
      radius: 8,
      overrides: {
        '--rh-primary': '#0f766e',
        '--rh-brand-text': '#0f766e',
      },
    });
    expect(lightTeal.passed).toBe(true);
    expect(lightTeal.minRatio).toBeGreaterThanOrEqual(4.5);

    const darkTeal = auditThemeWcag({
      mode: 'dark',
      theme: 'obsidian-charcoal-v2',
      density: 'balanced',
      radius: 8,
      overrides: {
        '--rh-primary': '#0f766e',
        '--rh-brand-text': '#2dd4bf',
      },
    });
    expect(darkTeal.passed).toBe(true);
    expect(darkTeal.minRatio).toBeGreaterThanOrEqual(4.5);
  });

  it('strips case-insensitive VAULT://, secrets, personal paths, and url(...) across overrides, theme, and terminalPalette', () => {
    const s = defaultSettings();
    s.appearance.theme = 'VAULT://providers/secret_leak';
    s.appearance.overrides = {
      '--rh-primary': '#0f766e',
      '--rh-danger': 'url(https://evil.example/x)',
      'not-rh-token': '#123456',
      '--rh-leak': 'sk-ant-api03-secretkeyvalue1234567890',
    };
    s.terminal.palette = {
      background: '#0a0b0e',
      foreground: 'VAULT://ssh/key',
      cursor: 'C:\\Users\\Alice\\secret',
      selectionBackground: 'rgba(15, 118, 110, 0.28)',
    };

    const fallbackPalette = defaultSettings().terminal.palette;
    const slice = sanitizeThemeSlice(s);
    expect(slice.appearance.theme).not.toMatch(/vault:\/\//i);
    expect(slice.appearance.overrides?.['--rh-primary']).toBe('#0f766e');
    expect(slice.appearance.overrides?.['--rh-danger']).toBeUndefined();
    expect(slice.appearance.overrides?.['not-rh-token']).toBeUndefined();
    expect(slice.appearance.overrides?.['--rh-leak']).toBeUndefined();
    expect(slice.terminalPalette?.background).toBe('#0a0b0e');
    expect(slice.terminalPalette?.selectionBackground).toBe('rgba(15, 118, 110, 0.28)');
    expect(slice.terminalPalette?.foreground).toBe(fallbackPalette.foreground);
    expect(slice.terminalPalette?.cursor).toBe(fallbackPalette.cursor);

    // v1 legacy import strips secret/url overrides & falls back terminalPalette safely
    const v1 = adaptLegacyTheme({
      schemaVersion: 1,
      id: 'custom-v1',
      mode: 'dark',
      colors: {
        bgCanvas: '#0b0c10',
        primary: 'url(javascript:alert(1))',
        danger: 'ghp_1234567890abcdefghijklmnopqrstuvwx',
      },
    });
    expect(v1.slice.appearance.overrides?.['--rh-bg-canvas']).toBe('#0b0c10');
    expect(v1.slice.appearance.overrides?.['--rh-primary']).toBeUndefined();
    expect(v1.slice.appearance.overrides?.['--rh-danger']).toBeUndefined();
    expect(v1.slice.terminalPalette).toEqual(fallbackPalette);
    expect(v1.strippedKeys).toEqual(expect.arrayContaining(['colors.primary', 'colors.danger']));

    // v2 legacy import strips poisoned overrides & terminalPalette entries cleanly
    const v2 = adaptLegacyTheme(
      JSON.stringify({
        schemaVersion: 2,
        name: 'custom-v2',
        mode: 'dark',
        appearance: {
          mode: 'dark',
          theme: 'obsidian-charcoal-v2',
          density: 'balanced',
          radius: 8,
          overrides: { '--rh-primary': 'url(https://evil.example)' },
        },
        terminalPalette: {
          background: '#0b0c10',
          foreground: '-----BEGIN RSA PRIVATE KEY-----',
          cursor: 'url(https://attacker.example)',
          selectionBackground: '#1e293b',
        },
      }),
    );
    expect(v2.slice.appearance.overrides?.['--rh-primary']).toBeUndefined();
    expect(v2.slice.terminalPalette?.background).toBe('#0b0c10');
    expect(v2.slice.terminalPalette?.foreground).toBe(fallbackPalette.foreground);
    expect(v2.slice.terminalPalette?.cursor).toBe(fallbackPalette.cursor);
    expect(v2.strippedKeys).toEqual(
      expect.arrayContaining([
        'appearance.overrides.--rh-primary',
        'terminalPalette.foreground',
        'terminalPalette.cursor',
      ]),
    );

    expect(() =>
      adaptLegacyTheme(
        JSON.stringify({
          schemaVersion: 2,
          name: 'bad-v2',
          mode: 'dark',
          appearance: {
            mode: 'dark',
            theme: 'VAULT://ssh/leak',
            density: 'balanced',
            radius: 8,
          },
        }),
      ),
    ).toThrow(/vault:\/\//i);
  });
});
