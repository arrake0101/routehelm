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
});
