import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import {
  buildDeduplicatedLocaleModules,
  extractLocaleDictFromSource,
} from '../locale-dedupe';
import { enUS } from '../locales/en-US';
import { zhCN } from '../locales/zh-CN';

describe('build-time locale key-table deduplication', () => {
  it('round-trips every zh-CN and en-US key/value losslessly while stripping duplicate keys from en-US', () => {
    const built = buildDeduplicatedLocaleModules(zhCN, enUS);
    expect(built).not.toBeNull();
    const { zhCode, enCode } = built!;

    // en-US bundle must not contain locale key names
    expect(enCode).not.toContain('core.settings.tab.appearance');
    expect(enCode.length).toBeLessThan(JSON.stringify(enUS).length * 0.65);

    // Execute generated zh-CN module and en-US module to verify 100% lossless hydration
    const zhExec = new Function(
      `${zhCode
        .replace(/export function /g, 'function ')
        .replace(/export const /g, 'const ')}\nreturn { zhCN, __rhInflateLocale };`,
    )() as {
      zhCN: Record<string, string>;
      __rhInflateLocale: (vals: Array<string | 0>) => Record<string, string>;
    };

    const enExec = new Function(
      '__rhInflateLocale',
      `${enCode
        .replace(/^import[^\n]+\n/, '')
        .replace(/export const /g, 'const ')}\nreturn { enUS };`,
    )(zhExec.__rhInflateLocale) as { enUS: Record<string, string> };

    expect(zhExec.zhCN).toEqual(zhCN);
    expect(enExec.enUS).toEqual(enUS);
  });

  it('extracts locale dictionaries via static TS AST without code execution (handles leading comments with "=" and rejects dynamic code)', () => {
    const zhFile = path.resolve(__dirname, '../locales/zh-CN.ts');
    const enFile = path.resolve(__dirname, '../locales/en-US.ts');
    expect(extractLocaleDictFromSource(fs.readFileSync(zhFile, 'utf8'), zhFile)).toEqual(zhCN);
    expect(extractLocaleDictFromSource(fs.readFileSync(enFile, 'utf8'), enFile)).toEqual(enUS);

    // Leading comments containing "=" would have broken the legacy indexOf('=') + new Function parser
    const parsed = extractLocaleDictFromSource(`
      // header comment: mode = strict, version = 2
      /* another = comment */
      export const sample: Record<string, string> = {
        'a.key': 'hello ' + 'world',
        'b.key': \`template value\`,
      } as const;
    `);
    expect(parsed).toEqual({
      'a.key': 'hello world',
      'b.key': 'template value',
    });

    // Dynamic expressions / function calls MUST NOT execute and must return null
    const dynamic = extractLocaleDictFromSource(`
      export const bad = {
        a: (() => { throw new Error('must not run'); })(),
      };
    `);
    expect(dynamic).toBeNull();
  });
});
