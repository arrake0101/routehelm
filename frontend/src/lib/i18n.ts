import { enUS } from './locales/en-US';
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

const catalogs: Record<string, Record<string, string>> = {
  'en-US': { ...enUS },
  'zh-CN': { ...zhCN },
};

export function registerExternalLocale(code: string, pack: Record<string, string>): void {
  catalogs[code] = { ...enUS, ...pack };
}

export function resolveEffectiveLocale(setting: string): string {
  if (!setting || setting === 'auto') {
    const nav = typeof navigator !== 'undefined' ? navigator.language : 'zh-CN';
    const navLower = nav.toLowerCase();
    const keys = Object.keys(catalogs);
    const exact = keys.find((k) => k.toLowerCase() === navLower);
    if (exact) return exact;
    const prefix = navLower.split('-')[0];
    if (prefix) {
      const prefixMatch = keys.find((k) => k.toLowerCase().split('-')[0] === prefix);
      if (prefixMatch) return prefixMatch;
    }
    return navLower.startsWith('zh') ? 'zh-CN' : 'en-US';
  }
  if (catalogs[setting]) return setting;
  if (setting.toLowerCase().startsWith('zh')) return 'zh-CN';
  return 'en-US';
}

export function translate(
  locale: string,
  key: string,
  vars?: Record<string, string | number>,
  overrideCatalog?: Record<string, string>,
): string {
  const resolved = resolveEffectiveLocale(locale);
  let val =
    overrideCatalog?.[key] ??
    catalogs[resolved]?.[key] ??
    enUS[key] ??
    key;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      val = val.replaceAll(`{{${k}}}`, String(v));
    }
  }
  return val;
}

export function renderRefundTicketHeader(
  exportLocale: string,
  host: string,
  reason: string,
): string {
  return translate(exportLocale || 'en-US', 'export.refund.header', { host, reason });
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
