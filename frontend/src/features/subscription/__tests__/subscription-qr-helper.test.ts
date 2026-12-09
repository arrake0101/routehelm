import { beforeEach, describe, expect, it } from 'vitest';
import {
  SUBSCRIPTION_QR_PREF_KEY,
  buildSubscriptionQrOptions,
  encodeBase64Utf8,
  readStoredQrMode,
  resolveDefaultQrMode,
  writeStoredQrMode,
} from '../subscriptionQrHelper';

describe('subscriptionQrHelper', () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it('returns all 4 modes with ?format= pinning and %20 fragment encoding for cloudflare_worker fallback synthesis', () => {
    const baseUrl = 'https://sub.example.com/s/tok_secret_123456';
    const options = buildSubscriptionQrOptions({
      subscribeUrl: baseUrl,
      deployMode: 'cloudflare_worker',
      targetFormat: 'singbox_mobile',
      profileName: 'My Mobile Sub',
    });

    expect(options.map((o) => o.mode)).toEqual(['singbox', 'clash', 'shadowrocket', 'url']);

    const sb = options.find((o) => o.mode === 'singbox')!;
    expect(sb.payload).toBe(
      `sing-box://import-remote-profile?url=${encodeURIComponent(`${baseUrl}?format=singbox`)}#My%20Mobile%20Sub`,
    );
    expect(sb.payload).not.toContain('#My+Mobile+Sub');

    const clash = options.find((o) => o.mode === 'clash')!;
    expect(clash.payload).toBe(
      `clash://install-config?url=${encodeURIComponent(`${baseUrl}?format=clash`)}&name=My%20Mobile%20Sub`,
    );

    const sr = options.find((o) => o.mode === 'shadowrocket')!;
    expect(sr.payload).toBe(
      `shadowrocket://add/sub://${encodeBase64Utf8(`${baseUrl}?format=uri`)}?remark=My%20Mobile%20Sub`,
    );

    const raw = options.find((o) => o.mode === 'url')!;
    expect(raw.payload).toBe(baseUrl);
  });

  it('preserves backend-supplied scheme URLs when present', () => {
    const baseUrl = 'https://sub.example.com/s/tok_backend';
    const options = buildSubscriptionQrOptions({
      subscribeUrl: baseUrl,
      singboxImportUrl: 'sing-box://import-remote-profile?url=https%3A%2F%2Fsub.example.com%2Fs%2Ftok_backend%3Fformat%3Dsingbox#Custom%20Name',
      clashImportUrl: 'clash://install-config?url=https%3A%2F%2Fsub.example.com%2Fs%2Ftok_backend%3Fformat%3Dclash&name=Custom+Name',
      shadowrocketImportUrl: `shadowrocket://add/sub://${encodeBase64Utf8(`${baseUrl}?format=uri`)}?remark=Custom+Name`,
      deployMode: 'cloudflare_worker',
      targetFormat: 'clash_mihomo',
      profileName: 'Custom Name',
    });

    expect(options.map((o) => o.mode)).toEqual(['singbox', 'clash', 'shadowrocket', 'url']);
    expect(options[0].payload).toContain('format%3Dsingbox');
    expect(options[0].payload).toContain('#Custom%20Name');
    expect(options[1].payload).toContain('format%3Dclash');
    expect(options[2].payload).toMatch(/^shadowrocket:\/\/add\/sub:\/\//);
    expect(options[3].payload).toBe(baseUrl);
  });

  it('filters sftp_static options strictly to supported protocol plus raw url', () => {
    const sbOpts = buildSubscriptionQrOptions({
      subscribeUrl: 'https://static.example.com/s/tok/mobile.json',
      deployMode: 'sftp_static',
      targetFormat: 'singbox_mobile',
      profileName: 'Static Mobile',
    });
    expect(sbOpts.map((o) => o.mode)).toEqual(['singbox', 'url']);
    expect(sbOpts[0].payload).toBe(
      `sing-box://import-remote-profile?url=${encodeURIComponent('https://static.example.com/s/tok/mobile.json')}#Static%20Mobile`,
    );
    expect(sbOpts[0].payload).not.toContain('format%3D');

    const clashOpts = buildSubscriptionQrOptions({
      subscribeUrl: 'https://static.example.com/s/tok/desktop.yaml',
      deployMode: 'sftp_static',
      targetFormat: 'clash_mihomo',
      profileName: 'Static Clash',
    });
    expect(clashOpts.map((o) => o.mode)).toEqual(['clash', 'url']);
    expect(clashOpts[0].payload).toBe(
      `clash://install-config?url=${encodeURIComponent('https://static.example.com/s/tok/desktop.yaml')}&name=Static%20Clash`,
    );

    const uriOpts = buildSubscriptionQrOptions({
      subscribeUrl: 'https://static.example.com/s/tok/nodes.txt',
      deployMode: 'sftp_static',
      targetFormat: 'uri_list',
      profileName: 'Static Rocket',
    });
    expect(uriOpts.map((o) => o.mode)).toEqual(['shadowrocket', 'url']);
    expect(uriOpts[0].payload).toBe(
      `shadowrocket://add/sub://${encodeBase64Utf8('https://static.example.com/s/tok/nodes.txt')}?remark=Static%20Rocket`,
    );
  });

  it('resolves default QR mode from localStorage preference first, then targetFormat, then url', () => {
    const all4: Array<'singbox' | 'clash' | 'shadowrocket' | 'url'> = [
      'singbox',
      'clash',
      'shadowrocket',
      'url',
    ];

    expect(resolveDefaultQrMode('singbox_mobile', all4)).toBe('singbox');
    expect(resolveDefaultQrMode('singbox_desktop', all4)).toBe('singbox');
    expect(resolveDefaultQrMode('clash_mihomo', all4)).toBe('clash');
    expect(resolveDefaultQrMode('uri_list', all4)).toBe('shadowrocket');
    expect(resolveDefaultQrMode(undefined, all4)).toBe('url');

    writeStoredQrMode('shadowrocket');
    expect(readStoredQrMode()).toBe('shadowrocket');
    expect(window.localStorage.getItem(SUBSCRIPTION_QR_PREF_KEY)).toBe('shadowrocket');
    expect(resolveDefaultQrMode('singbox_mobile', all4)).toBe('shadowrocket');

    expect(resolveDefaultQrMode('clash_mihomo', ['clash', 'url'])).toBe('clash');

    window.localStorage.setItem(SUBSCRIPTION_QR_PREF_KEY, 'invalid-mode');
    expect(readStoredQrMode()).toBeNull();
  });
});
