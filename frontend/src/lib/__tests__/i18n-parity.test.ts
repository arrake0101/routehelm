import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { enUS } from '../locales/en-US';
import { zhCN } from '../locales/zh-CN';

describe('i18n 4-File Parity (Go JSON <-> TS Dictionaries)', () => {
  it('maintains 100% key parity across en-US.ts, zh-CN.ts, en-US.json, and zh-CN.json', () => {
    const goEnRaw = fs.readFileSync(
      path.resolve(__dirname, '../../../../internal/i18n/locales/en-US.json'),
      'utf8',
    );
    const goZhRaw = fs.readFileSync(
      path.resolve(__dirname, '../../../../internal/i18n/locales/zh-CN.json'),
      'utf8',
    );
    const goEn = JSON.parse(goEnRaw) as Record<string, string>;
    const goZh = JSON.parse(goZhRaw) as Record<string, string>;

    const tsEnKeys = Object.keys(enUS).sort();
    const tsZhKeys = Object.keys(zhCN).sort();
    const goEnKeys = Object.keys(goEn).sort();
    const goZhKeys = Object.keys(goZh).sort();

    expect(tsEnKeys).toEqual(tsZhKeys);
    expect(goEnKeys).toEqual(goZhKeys);
    expect(tsEnKeys).toEqual(goEnKeys);

    for (const k of tsEnKeys) {
      expect(enUS[k]?.trim(), `empty enUS value for ${k}`).toBeTruthy();
      expect(zhCN[k]?.trim(), `empty zhCN value for ${k}`).toBeTruthy();
    }
  });
});
