import { describe, expect, it } from 'vitest';
import { buildDeduplicatedLocaleModules } from '../locale-dedupe';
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
});
