import type {
  AppearanceSettings,
  Settings,
  ThemeImportResult,
  ThemePreset,
  ThemeSlice,
  WCAGPairResult,
  WCAGReport,
} from './settings-schema';
import { defaultSettings } from './settings-schema';

export const BUILTIN_PRESETS: ThemePreset[] = [
  {
    id: 'routehelm-daylight',
    name: 'RouteHelm Daylight',
    mode: 'light',
    description: 'WCAG AA verified daylight workbench theme',
    tokens: {
      '--rh-bg-canvas': '#f7f8fa',
      '--rh-bg-surface': '#ffffff',
      '--rh-bg-subtle': '#f2f4f8',
      '--rh-bg-muted': '#e9eef4',
      '--rh-bg-input': '#ffffff',
      '--rh-bg-terminal': '#0b1220',
      '--rh-border-subtle': '#e5eaf0',
      '--rh-border-default': '#d5dde7',
      '--rh-border-strong': '#b5c2d3',
      '--rh-text-primary': '#0f172a',
      '--rh-text-secondary': '#334155',
      '--rh-text-muted': '#57657a',
      '--rh-text-on-primary': '#ffffff',
      '--rh-primary': '#0369a1',
      '--rh-brand-text': '#075985',
      '--rh-success': '#065f46',
      '--rh-warning': '#92400e',
      '--rh-danger': '#9f1239',
      '--rh-agent': '#7c3aed',
      '--rh-agent-text': '#6d28d9',
      '--rh-node-scope': '#0d9488',
      '--rh-term-fg': '#e2e8f0',
    },
    terminal: {
      background: '#0b1220',
      foreground: '#e2e8f0',
      cursor: '#38bdf8',
      selectionBackground: '#1e3a5f',
    },
  },
  {
    id: 'obsidian-charcoal-v2',
    name: 'Obsidian Charcoal v2',
    mode: 'dark',
    description: 'WCAG AA verified dark obsidian charcoal theme',
    tokens: {
      '--rh-bg-canvas': '#0a0b0e',
      '--rh-bg-surface': '#111317',
      '--rh-bg-subtle': '#181b21',
      '--rh-bg-muted': '#22262f',
      '--rh-bg-input': '#0d0f13',
      '--rh-bg-terminal': '#080a0d',
      '--rh-border-subtle': '#1f232b',
      '--rh-border-default': '#2c313c',
      '--rh-border-strong': '#404756',
      '--rh-text-primary': '#f1f3f5',
      '--rh-text-secondary': '#b4bcc8',
      '--rh-text-muted': '#8891a0',
      '--rh-text-on-primary': '#ffffff',
      '--rh-primary': '#0277b5',
      '--rh-brand-text': '#38bdf8',
      '--rh-success': '#34d399',
      '--rh-warning': '#f59e0b',
      '--rh-danger': '#f87171',
      '--rh-agent': '#7c3aed',
      '--rh-agent-text': '#a78bfa',
      '--rh-node-scope': '#14b8a6',
      '--rh-term-fg': '#e2e8f0',
    },
    terminal: {
      background: '#080a0d',
      foreground: '#e2e8f0',
      cursor: '#38bdf8',
      selectionBackground: '#1e3a5f',
    },
  },
];

const appliedOverrideKeys = new Set<string>();

export function resolveEffectiveMode(mode: AppearanceSettings['mode']): 'light' | 'dark' {
  if (mode === 'dark' || mode === 'light') return mode;
  if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
    return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }
  return 'light';
}

export function applyThemeState(appearance: AppearanceSettings): void {
  if (typeof document === 'undefined') return;
  const root = document.documentElement;
  const effective = resolveEffectiveMode(appearance.mode);
  root.setAttribute('data-theme', effective);
  root.setAttribute('data-density', appearance.density || 'balanced');
  root.style.setProperty('--rh-radius-md', `${appearance.radius || 8}px`);
  try {
    localStorage.setItem('rh-theme-mode', effective);
  } catch {
    // ignore storage failures
  }

  for (const prevKey of appliedOverrideKeys) {
    if (!appearance.overrides || !(prevKey in appearance.overrides)) {
      root.style.removeProperty(prevKey);
      appliedOverrideKeys.delete(prevKey);
    }
  }
  if (appearance.overrides) {
    for (const [k, v] of Object.entries(appearance.overrides)) {
      if (k.startsWith('--rh-')) {
        root.style.setProperty(k, v);
        appliedOverrideKeys.add(k);
      }
    }
  }
}

const CSS_COLOR_RE =
  /^(#[0-9a-fA-F]{3,8}|rgba?\(\s*\d+\s*,\s*\d+\s*,\s*\d+(?:\s*,\s*[\d.]+\s*)?\))$/;

function hasUnsafeThemeText(value: string): boolean {
  const trimmed = value.trim();
  if (!trimmed) return false;
  const lower = trimmed.toLowerCase();
  if (lower.includes('vault://') || lower.includes('url(')) {
    return true;
  }
  if (
    /(?:^|[\s"'=])[a-z]:[\\/]/i.test(trimmed) ||
    /\\\\[a-zA-Z0-9_.-]+\\/.test(trimmed) ||
    /(?:^|[\s"'=])\/(?:Users|home)\/[^\s/]+/i.test(trimmed) ||
    trimmed.startsWith('~/')
  ) {
    return true;
  }
  if (/sk-[A-Za-z0-9_-]{8,}|ghp_[A-Za-z0-9]{12,}|-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----/.test(trimmed)) {
    return true;
  }
  return false;
}

function sanitizeOverridesMap(
  rawOverrides: Record<string, unknown> | undefined,
  strippedKeys?: string[],
): Record<string, string> {
  const safe: Record<string, string> = {};
  if (!rawOverrides || typeof rawOverrides !== 'object') return safe;
  for (const [k, v] of Object.entries(rawOverrides)) {
    const strVal = typeof v === 'string' ? v.trim() : '';
    if (
      k.startsWith('--rh-') &&
      strVal !== '' &&
      CSS_COLOR_RE.test(strVal) &&
      !hasUnsafeThemeText(strVal)
    ) {
      safe[k] = strVal;
    } else {
      strippedKeys?.push(`appearance.overrides.${k}`);
    }
  }
  return safe;
}

function sanitizeTerminalPalette(
  rawPalette: unknown,
  strippedKeys?: string[],
): Settings['terminal']['palette'] {
  const fallback = defaultSettings().terminal.palette;
  if (!rawPalette || typeof rawPalette !== 'object') return { ...fallback };
  const src = rawPalette as Record<string, unknown>;
  const out = { ...fallback };
  for (const key of ['background', 'foreground', 'cursor', 'selectionBackground'] as const) {
    const rawVal = typeof src[key] === 'string' ? src[key].trim() : '';
    if (rawVal !== '' && CSS_COLOR_RE.test(rawVal) && !hasUnsafeThemeText(rawVal)) {
      out[key] = rawVal;
    } else if (key in src) {
      strippedKeys?.push(`terminalPalette.${key}`);
    }
  }
  return out;
}

export function sanitizeThemeSlice(settings: Settings): ThemeSlice {
  const safeOverrides = sanitizeOverridesMap(settings.appearance.overrides);
  const mode = settings.appearance.mode;
  const fallbackTheme = mode === 'dark' ? 'obsidian-charcoal-v2' : 'routehelm-daylight';
  const safeTheme =
    settings.appearance.theme && !hasUnsafeThemeText(settings.appearance.theme)
      ? settings.appearance.theme
      : fallbackTheme;
  return {
    schemaVersion: 2,
    name: safeTheme,
    mode,
    appearance: {
      mode,
      theme: safeTheme,
      density: settings.appearance.density,
      radius: settings.appearance.radius,
      ...(Object.keys(safeOverrides).length > 0 ? { overrides: safeOverrides } : {}),
    },
    terminalPalette: sanitizeTerminalPalette(settings.terminal.palette),
  };
}

const FORBIDDEN_SLICE_KEYS = new Set([
  'ui',
  'agent',
  'updater',
  'workflow',
  'export',
  'vault',
  'paths',
  'providers',
  'secretRef',
  'endpoint',
]);
const FORBIDDEN_SLICE_PREFIXES = ['ui.', 'agent.', 'updater.', 'workflow.', 'export.', 'vault.', 'paths.', 'providers.'];

function validateSafeThemeText(field: string, value: string): void {
  const trimmed = value.trim();
  if (!trimmed) return;
  if (trimmed.toLowerCase().includes('vault://')) {
    throw new Error(`${field} cannot contain vault:// references`);
  }
  if (
    /(?:^|[\s"'=])[a-z]:[\\/]/i.test(trimmed) ||
    /\\\\[a-zA-Z0-9_.-]+\\/.test(trimmed) ||
    /(?:^|[\s"'=])\/(?:Users|home)\/[^\s/]+/i.test(trimmed) ||
    trimmed.startsWith('~/')
  ) {
    throw new Error(`${field} cannot contain personal filesystem paths`);
  }
  if (/sk-[A-Za-z0-9_-]{8,}|ghp_[A-Za-z0-9]{12,}|-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----/.test(trimmed)) {
    throw new Error(`${field} cannot contain secret patterns`);
  }
}

export function adaptLegacyTheme(rawInput: string | Record<string, unknown>): ThemeImportResult {
  const parsed =
    typeof rawInput === 'string' ? (JSON.parse(rawInput) as Record<string, unknown>) : { ...rawInput };

  if (parsed.schemaVersion === 1) {
    const strippedKeys: string[] = [];
    const colors = (parsed.colors ?? {}) as Record<string, unknown>;
    const overrides: Record<string, string> = {};
    const map: Record<string, string> = {
      bgCanvas: '--rh-bg-canvas',
      bgSurface: '--rh-bg-surface',
      bgSubtle: '--rh-bg-subtle',
      bgMuted: '--rh-bg-muted',
      borderDefault: '--rh-border-default',
      textPrimary: '--rh-text-primary',
      textSecondary: '--rh-text-secondary',
      textMuted: '--rh-text-muted',
      primary: '--rh-primary',
      success: '--rh-success',
      warning: '--rh-warning',
      danger: '--rh-danger',
    };
    for (const [src, dst] of Object.entries(map)) {
      const val = colors[src];
      if (typeof val === 'string') {
        const trimmed = val.trim();
        if (CSS_COLOR_RE.test(trimmed) && !hasUnsafeThemeText(trimmed)) {
          overrides[dst] = trimmed;
        } else {
          strippedKeys.push(`colors.${src}`);
        }
      }
    }
    const mode = parsed.mode === 'dark' ? 'dark' : 'light';
    const name = String(parsed.name ?? parsed.id ?? 'routehelm-daylight');
    validateSafeThemeText('name', name);
    const slice: ThemeSlice = {
      schemaVersion: 2,
      name,
      mode,
      appearance: {
        mode,
        theme: mode === 'dark' ? 'obsidian-charcoal-v2' : 'routehelm-daylight',
        density: 'balanced',
        radius: 8,
        overrides,
      },
      terminalPalette: defaultSettings().terminal.palette,
    };
    return {
      slice,
      ...(strippedKeys.length > 0 ? { strippedKeys } : {}),
      audit: auditThemeWcag(slice.appearance),
    };
  }

  const strippedKeys: string[] = [];
  for (const key of Object.keys(parsed)) {
    if (FORBIDDEN_SLICE_KEYS.has(key) || FORBIDDEN_SLICE_PREFIXES.some((p) => key.startsWith(p))) {
      strippedKeys.push(key);
      delete parsed[key];
    }
  }
  const app = { ...((parsed.appearance ?? {}) as Record<string, unknown>) };
  for (const fk of ['secretRef', 'endpoint', 'locale', 'updater']) {
    if (fk in app) {
      strippedKeys.push(`appearance.${fk}`);
      delete app[fk];
    }
  }
  const typedApp = app as Partial<AppearanceSettings>;
  const mode =
    typedApp.mode === 'dark' || typedApp.mode === 'auto'
      ? typedApp.mode
      : parsed.mode === 'dark'
        ? 'dark'
        : 'light';
  const name = String(parsed.name ?? typedApp.theme ?? 'routehelm-daylight');
  const author = typeof parsed.author === 'string' ? parsed.author : '';
  const theme = String(
    typedApp.theme ?? (mode === 'dark' ? 'obsidian-charcoal-v2' : 'routehelm-daylight'),
  );
  validateSafeThemeText('name', name);
  validateSafeThemeText('author', author);
  validateSafeThemeText('appearance.theme', theme);
  const safeOverrides = sanitizeOverridesMap(
    typedApp.overrides as Record<string, unknown> | undefined,
    strippedKeys,
  );
  const safePalette = sanitizeTerminalPalette(parsed.terminalPalette, strippedKeys);
  const slice: ThemeSlice = {
    schemaVersion: 2,
    name,
    ...(author ? { author } : {}),
    mode,
    appearance: {
      mode,
      theme,
      density:
        typedApp.density === 'compact' || typedApp.density === 'comfortable'
          ? typedApp.density
          : 'balanced',
      radius: typedApp.radius === 6 || typedApp.radius === 12 ? typedApp.radius : 8,
      ...(Object.keys(safeOverrides).length > 0 ? { overrides: safeOverrides } : {}),
    },
    terminalPalette: safePalette,
  };
  return {
    slice,
    strippedKeys,
    audit: auditThemeWcag(slice.appearance),
  };
}

function parseRgb(color: string): [number, number, number] | null {
  const s = color.trim();
  if (s.startsWith('#')) {
    const h = s.slice(1);
    if (h.length === 3) {
      return [
        parseInt(h[0] + h[0], 16),
        parseInt(h[1] + h[1], 16),
        parseInt(h[2] + h[2], 16),
      ];
    }
    if (h.length >= 6) {
      return [
        parseInt(h.slice(0, 2), 16),
        parseInt(h.slice(2, 4), 16),
        parseInt(h.slice(4, 6), 16),
      ];
    }
  }
  const m = s.match(/^rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)/);
  if (m) {
    return [Number(m[1]), Number(m[2]), Number(m[3])];
  }
  return null;
}

function luminance([r, g, b]: [number, number, number]): number {
  const conv = (c: number) => {
    const v = c / 255;
    return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * conv(r) + 0.7152 * conv(g) + 0.0722 * conv(b);
}

export function wcagContrastRatio(fgHex: string, bgHex: string): number {
  const fg = parseRgb(fgHex);
  const bg = parseRgb(bgHex);
  if (!fg || !bg) return 1;
  const l1 = luminance(fg);
  const l2 = luminance(bg);
  const hi = Math.max(l1, l2);
  const lo = Math.min(l1, l2);
  return Math.round(((hi + 0.05) / (lo + 0.05)) * 100) / 100;
}

export function effectiveTokensFor(appearance: AppearanceSettings): Record<string, string> {
  const effectiveMode = resolveEffectiveMode(appearance.mode);
  const preset =
    BUILTIN_PRESETS.find((p) => p.id === appearance.theme && p.mode === effectiveMode) ??
    BUILTIN_PRESETS.find((p) => p.mode === effectiveMode) ??
    BUILTIN_PRESETS[0];
  return {
    ...preset.tokens,
    ...(appearance.overrides ?? {}),
  };
}

export function auditThemeWcag(appearance: AppearanceSettings): WCAGReport {
  const tokens = effectiveTokensFor(appearance);
  const specs: Array<[string, string, string]> = [
    ['text-primary/bg-canvas', '--rh-text-primary', '--rh-bg-canvas'],
    ['text-primary/bg-surface', '--rh-text-primary', '--rh-bg-surface'],
    ['text-secondary/bg-surface', '--rh-text-secondary', '--rh-bg-surface'],
    ['text-muted/bg-surface', '--rh-text-muted', '--rh-bg-surface'],
    ['text-on-primary/primary', '--rh-text-on-primary', '--rh-primary'],
    ['brand-text/bg-surface', '--rh-brand-text', '--rh-bg-surface'],
    ['success/bg-surface', '--rh-success', '--rh-bg-surface'],
    ['warning/bg-surface', '--rh-warning', '--rh-bg-surface'],
    ['danger/bg-surface', '--rh-danger', '--rh-bg-surface'],
    ['agent-text/bg-surface', '--rh-agent-text', '--rh-bg-surface'],
    ['term-fg/bg-terminal', '--rh-term-fg', '--rh-bg-terminal'],
  ];
  let passed = true;
  let minRatio = 21;
  const pairs: WCAGPairResult[] = specs.map(([name, fgKey, bgKey]) => {
    const fg = tokens[fgKey] ?? '#0f172a';
    const bg = tokens[bgKey] ?? '#ffffff';
    const ratio = wcagContrastRatio(fg, bg);
    const passAA = ratio >= 4.5;
    if (!passAA) passed = false;
    if (ratio < minRatio) minRatio = ratio;
    return { name, foreground: fg, background: bg, ratio, passAA };
  });
  return { passed, minRatio, pairs };
}
