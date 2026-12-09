import { zhCN } from './locales/zh-CN';

export interface LocaleInfo {
  code: string;
  name: string;
  builtIn: boolean;
  coverage: number;
  valid: boolean;
  error?: string;
}

const CJK_RE = /[\u4e00-\u9fff\u3400-\u4dbf]/;

export const LOCALE_STORAGE_KEY = 'rh-locale';

const catalogs: Record<string, Record<string, string>> = {
  'zh-CN': zhCN,
};

let catalogVersion = 0;
let cachedAutoNav = '';
let cachedAutoVersion = -1;
let cachedAutoLocale = 'zh-CN';

let enUSLoadPromise: Promise<Record<string, string>> | null = null;

/**
 * Reads the cached UI locale hint persisted in `localStorage` (`rh-locale`).
 * Used on startup (before first paint) to preload `en-US` and avoid flashing
 * default `zh-CN` strings on direct `en-US` reloads, while keeping cold boot
 * on default `zh-CN` completely zero-fetch.
 */
export function readCachedLocaleHint(): string {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return '';
    const raw = (window.localStorage.getItem(LOCALE_STORAGE_KEY) ?? '').trim();
    return raw;
  } catch {
    return '';
  }
}

export function persistLocaleHint(setting?: string): void {
  if (!setting) return;
  try {
    const resolved =
      setting === 'auto' ? resolveEffectiveLocale('auto') : setting.trim();
    if (!resolved) return;
    if (typeof window !== 'undefined' && window.localStorage) {
      window.localStorage.setItem(LOCALE_STORAGE_KEY, resolved);
    }
    if (typeof document !== 'undefined' && document.documentElement) {
      document.documentElement.lang = resolved;
    }
  } catch {
    // ignore storage errors in restricted environments
  }
}

export function registerExternalLocale(code: string, pack: Record<string, string>): void {
  catalogVersion += 1;
  if (code === 'en-US') {
    catalogs['en-US'] = { ...pack };
    return;
  }
  const fallback = catalogs['en-US'] ?? {};
  catalogs[code] = { ...fallback, ...pack };
}

export function resolveEffectiveLocale(setting: string): string {
  if (setting === 'zh-CN' || setting === 'en-US') return setting;
  if (!setting || setting === 'auto') {
    const nav = typeof navigator !== 'undefined' ? navigator.language : 'zh-CN';
    if (nav === cachedAutoNav && catalogVersion === cachedAutoVersion) {
      return cachedAutoLocale;
    }
    const navLower = nav.toLowerCase();
    const keys = Object.keys(catalogs);
    const exact = keys.find((k) => k.toLowerCase() === navLower);
    let resolved: string;
    if (exact) {
      resolved = exact;
    } else {
      const prefix = navLower.split('-')[0];
      const prefixMatch = prefix
        ? keys.find((k) => k.toLowerCase().split('-')[0] === prefix)
        : undefined;
      resolved = prefixMatch ?? (navLower.startsWith('zh') ? 'zh-CN' : 'en-US');
    }
    cachedAutoNav = nav;
    cachedAutoVersion = catalogVersion;
    cachedAutoLocale = resolved;
    return resolved;
  }
  if (catalogs[setting]) return setting;
  if (setting.toLowerCase().startsWith('zh')) return 'zh-CN';
  return 'en-US';
}

export function isLocaleLoaded(setting?: string): boolean {
  const resolved = resolveEffectiveLocale(setting ?? 'zh-CN');
  return Boolean(catalogs[resolved]);
}

/**
 * Lazily loads the inactive built-in locale chunk (`en-US`) on demand.
 * In default `zh-CN` sessions this returns immediately without fetching `en-US`.
 */
export async function ensureLocaleLoaded(setting?: string): Promise<Record<string, string>> {
  const resolved = resolveEffectiveLocale(setting ?? 'zh-CN');
  if (catalogs[resolved]) {
    return catalogs[resolved];
  }
  if (resolved === 'en-US') {
    if (!enUSLoadPromise) {
      enUSLoadPromise = import('./locales/en-US')
        .then((mod) => {
          catalogs['en-US'] = mod.enUS;
          catalogVersion += 1;
          return catalogs['en-US'];
        })
        .catch((err) => {
          enUSLoadPromise = null;
          throw err;
        });
    }
    return enUSLoadPromise;
  }
  return catalogs[resolved] ?? catalogs['zh-CN'] ?? {};
}

export function translate(
  locale: string,
  key: string,
  vars?: Record<string, string | number>,
  overrideCatalog?: Record<string, string>,
): string {
  const resolved =
    locale === 'zh-CN' || locale === 'en-US'
      ? locale
      : resolveEffectiveLocale(locale);
  let val =
    (overrideCatalog ? overrideCatalog[key] : undefined) ??
    catalogs[resolved]?.[key] ??
    catalogs['en-US']?.[key] ??
    zhCN[key] ??
    key;
  if (vars) {
    for (const k in vars) {
      if (Object.prototype.hasOwnProperty.call(vars, k)) {
        val = val.replaceAll(`{{${k}}}`, String(vars[k]));
      }
    }
  }
  return val;
}

export function translateWithFallback(
  locale: string,
  key: string,
  zhFallback: string,
  enFallback: string,
  vars?: Record<string, string | number>,
): string {
  const resolved = translate(locale, key, vars);
  if (resolved !== key) return resolved;
  let out = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh')
    ? zhFallback
    : enFallback;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      out = out.replaceAll(`{{${k}}}`, String(v)).replaceAll(`{${k}}`, String(v));
    }
  }
  return out;
}

export function hasCjk(text: string): boolean {
  return CJK_RE.test(text);
}

export function assertAsciiOnly(zone: string, text: string): void {
  if (hasCjk(text) || /[^\x00-\x7f]/.test(text)) {
    throw new Error(`Non-ASCII character detected in ${zone}`);
  }
}

export function stripCjkInMono(text: string): string {
  return text.replace(/[^\x00-\x7f]+/g, '[non-ascii-redacted]');
}

export function isZhLocale(locale: string): boolean {
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');
}

export function isAsciiOnly(raw: string): boolean {
  return !/[^\x00-\x7f]/.test(raw);
}

export function toStrictAsciiMono(raw: string): string {
  if (!raw) return '';
  const normalized = raw
    .replace(/·/g, '|')
    .replace(/→/g, '->')
    .replace(/←/g, '<-')
    .replace(/…/g, '...')
    .replace(/[•●]/g, '*')
    .replace(/[—–]/g, '-')
    .replace(/[“”「」『』]/g, '"')
    .replace(/[‘’]/g, "'")
    .replace(/[：]/g, ':')
    .replace(/[（]/g, '(')
    .replace(/[）]/g, ')')
    .replace(/[【]/g, '[')
    .replace(/[】]/g, ']');
  const stripped = stripCjkInMono(normalized);
  let out = '';
  for (let i = 0; i < stripped.length; i += 1) {
    const code = stripped.charCodeAt(i);
    if (code === 9 || code === 10 || code === 13 || (code >= 32 && code <= 126)) {
      out += stripped[i];
    } else {
      out += '*';
    }
  }
  return out;
}
