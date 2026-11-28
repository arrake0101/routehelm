import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  assertAsciiOnly,
  hasCjk,
  registerExternalLocale,
  renderRefundTicketHeader,
  resolveEffectiveLocale,
  stripCjkInMono,
  translate,
} from '@/lib/i18n';

describe('i18n Multi-Locale Engine & ASCII Mono Guard', () => {
  it('switches cleanly between zh-CN and en-US and falls back for partial external packs', () => {
    expect(translate('zh-CN', 'core.settings.title')).toBe('设置');
    expect(translate('en-US', 'core.settings.title')).toBe('Settings');

    registerExternalLocale('ja-JP', {
      '_meta.name': '日本語',
      'core.shell.nav.hosts': 'ホスト',
    });
    expect(translate('ja-JP', 'core.shell.nav.hosts')).toBe('ホスト');
    expect(translate('ja-JP', 'core.settings.title')).toBe('Settings');
  });

  it('renders refund ticket header using export.refundTicketLocale independently of ui.locale', () => {
    const header = renderRefundTicketHeader('en-US', 'jp-tokyo-01', 'packet loss > 35%');
    expect(header).toContain('REFUND EVIDENCE TICKET');
    expect(header).toContain('jp-tokyo-01');
  });

  it('detects CJK in monospace zones via hasCjk and assertAsciiOnly', () => {
    expect(hasCjk('vault://ssh/abc12345 [REDACTED_SECRET]')).toBe(false);
    expect(hasCjk('status: 正常')).toBe(true);
    expect(() => assertAsciiOnly('mono', 'error: 中文')).toThrow();
    expect(stripCjkInMono('host=ホスト — ok')).toBe('host=[non-ascii-redacted] [non-ascii-redacted] ok');
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('resolveEffectiveLocale(auto) matches registered external locale packs before falling back', () => {
    registerExternalLocale('fr-FR', {
      '_meta.name': 'Français',
      'core.settings.title': 'Paramètres',
    });
    const langSpy = vi.spyOn(window.navigator, 'language', 'get');

    langSpy.mockReturnValue('fr-FR');
    expect(resolveEffectiveLocale('auto')).toBe('fr-FR');

    langSpy.mockReturnValue('fr-CA');
    expect(resolveEffectiveLocale('auto')).toBe('fr-FR');

    langSpy.mockReturnValue('de-DE');
    expect(resolveEffectiveLocale('auto')).toBe('en-US');

    langSpy.mockReturnValue('zh-TW');
    expect(resolveEffectiveLocale('auto')).toBe('zh-CN');
  });
});
