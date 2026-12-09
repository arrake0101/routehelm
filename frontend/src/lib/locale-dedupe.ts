/**
 * Build-time locale key-table deduplication helper.
 * Imported only by Vite build config and unit tests (never bundled into app runtime).
 */
export function buildDeduplicatedLocaleModules(
  zh: Record<string, string>,
  en: Record<string, string>,
): { zhCode: string; enCode: string } | null {
  const keys = Object.keys(zh).sort();
  const enKeys = Object.keys(en).sort();
  if (keys.length === 0 || keys.length !== enKeys.length) return null;
  for (let i = 0; i < keys.length; i++) {
    if (keys[i] !== enKeys[i]) return null;
    if (keys[i].includes('\n') || keys[i].includes(' ')) return null;
  }

  let prev = '';
  const deltaLines: string[] = new Array(keys.length);
  const zhVals: string[] = new Array(keys.length);
  const enVals: Array<string | 0> = new Array(keys.length);
  for (let i = 0; i < keys.length; i++) {
    const k = keys[i];
    let p = 0;
    const max = Math.min(prev.length, k.length);
    while (p < max && prev.charCodeAt(p) === k.charCodeAt(p)) p++;
    deltaLines[i] = `${p} ${k.slice(p)}`;
    prev = k;
    const zv = zh[k];
    const ev = en[k];
    zhVals[i] = zv;
    enVals[i] = ev === zv ? 0 : ev;
  }

  const zhCode = [
    'const __k = [];',
    '{',
    '  let p = "";',
    `  const raw = ${JSON.stringify(deltaLines.join('\n'))};`,
    '  for (let i = 0, len = raw.length; i < len; ) {',
    '    const sp = raw.indexOf(" ", i);',
    '    let nl = raw.indexOf("\\n", sp + 1);',
    '    if (nl < 0) nl = len;',
    '    p = p.slice(0, Number(raw.slice(i, sp))) + raw.slice(sp + 1, nl);',
    '    __k.push(p);',
    '    i = nl + 1;',
    '  }',
    '}',
    `const __zhVals = ${JSON.stringify(zhVals)};`,
    'export function __rhInflateLocale(vals) {',
    '  const out = {};',
    '  for (let i = 0; i < __k.length; i++) {',
    '    const v = vals[i];',
    '    out[__k[i]] = v === 0 ? __zhVals[i] : v;',
    '  }',
    '  return out;',
    '}',
    'export const zhCN = __rhInflateLocale(__zhVals);',
  ].join('\n');

  const enCode = [
    'import { __rhInflateLocale } from "./zh-CN";',
    `export const enUS = __rhInflateLocale(${JSON.stringify(enVals)});`,
  ].join('\n');

  return { zhCode, enCode };
}
