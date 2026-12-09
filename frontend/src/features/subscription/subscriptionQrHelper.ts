export type SubscriptionQrMode = 'singbox' | 'clash' | 'shadowrocket' | 'url';

export const SUBSCRIPTION_QR_PREF_KEY = 'routehelm.subscription.qrClientMode';

export interface SubscriptionQrOption {
  mode: SubscriptionQrMode;
  payload: string;
  labelKey: string;
}

export interface SubscriptionQrBuildInput {
  subscribeUrl?: string;
  singboxImportUrl?: string;
  clashImportUrl?: string;
  shadowrocketImportUrl?: string;
  deployMode?: string;
  targetFormat?: string;
  profileName?: string;
}

const VALID_QR_MODES: ReadonlySet<string> = new Set<SubscriptionQrMode>([
  'singbox',
  'clash',
  'shadowrocket',
  'url',
]);

const QR_MODE_LABEL_KEYS: Record<SubscriptionQrMode, string> = {
  singbox: 'sub.publish.qrModeSingbox',
  clash: 'sub.publish.qrModeClash',
  shadowrocket: 'sub.publish.qrModeShadowrocket',
  url: 'sub.publish.qrModeUrl',
};

export function encodeBase64Utf8(value: string): string {
  if (typeof TextEncoder !== 'undefined' && typeof btoa === 'function') {
    const bytes = new TextEncoder().encode(value);
    let binary = '';
    for (let i = 0; i < bytes.length; i += 1) {
      binary += String.fromCharCode(bytes[i]);
    }
    return btoa(binary);
  }
  return '';
}

export function readStoredQrMode(): SubscriptionQrMode | null {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return null;
    const raw = window.localStorage.getItem(SUBSCRIPTION_QR_PREF_KEY);
    if (raw && VALID_QR_MODES.has(raw)) {
      return raw as SubscriptionQrMode;
    }
  } catch {
    return null;
  }
  return null;
}

export function writeStoredQrMode(mode: SubscriptionQrMode): void {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return;
    window.localStorage.setItem(SUBSCRIPTION_QR_PREF_KEY, mode);
  } catch {
    return;
  }
}

export function resolveDefaultQrMode(
  targetFormat: string | undefined,
  availableModes: SubscriptionQrMode[],
): SubscriptionQrMode {
  const stored = readStoredQrMode();
  if (stored && availableModes.includes(stored)) {
    return stored;
  }
  const fmt = (targetFormat ?? '').trim().toLowerCase();
  if (fmt.startsWith('singbox') && availableModes.includes('singbox')) {
    return 'singbox';
  }
  if ((fmt === 'clash_mihomo' || fmt === 'clash') && availableModes.includes('clash')) {
    return 'clash';
  }
  if ((fmt === 'uri_list' || fmt === 'uri') && availableModes.includes('shadowrocket')) {
    return 'shadowrocket';
  }
  if (availableModes.includes('url')) {
    return 'url';
  }
  return availableModes[0] ?? 'url';
}

function appendQueryFormat(baseUrl: string, fmt: 'singbox' | 'clash' | 'uri'): string {
  try {
    const parsed = new URL(baseUrl);
    parsed.searchParams.set('format', fmt);
    return parsed.toString();
  } catch {
    const sep = baseUrl.includes('?') ? '&' : '?';
    return `${baseUrl}${sep}format=${fmt}`;
  }
}

function buildSingboxImportUrl(targetUrl: string, name: string): string {
  return `sing-box://import-remote-profile?url=${encodeURIComponent(targetUrl)}#${encodeURIComponent(name)}`;
}

function buildClashImportUrl(targetUrl: string, name: string): string {
  return `clash://install-config?url=${encodeURIComponent(targetUrl)}&name=${encodeURIComponent(name)}`;
}

function buildShadowrocketImportUrl(targetUrl: string, name: string): string {
  return `shadowrocket://add/sub://${encodeBase64Utf8(targetUrl)}?remark=${encodeURIComponent(name)}`;
}

function inferFormatFromUrl(subscribeUrl: string): string {
  const clean = subscribeUrl.split(/[?#]/, 1)[0].toLowerCase();
  if (clean.endsWith('.yaml') || clean.endsWith('.yml')) return 'clash_mihomo';
  if (clean.endsWith('.txt')) return 'uri_list';
  if (clean.endsWith('.json')) return 'singbox_mobile';
  return '';
}

export function buildSubscriptionQrOptions(
  input: SubscriptionQrBuildInput,
): SubscriptionQrOption[] {
  const subscribeUrl = (input.subscribeUrl ?? '').trim();
  const profileName = (input.profileName ?? '').trim() || 'RouteHelm';
  const deployMode = (input.deployMode ?? '').trim().toLowerCase();
  const explicitFormat = (input.targetFormat ?? '').trim().toLowerCase();
  const inferredFormat = inferFormatFromUrl(subscribeUrl);
  const effectiveFormat = explicitFormat || inferredFormat;

  const isCloudflare =
    deployMode === 'cloudflare_worker' ||
    (deployMode === '' && inferredFormat === '' && subscribeUrl.includes('/s/'));

  const options: SubscriptionQrOption[] = [];
  const pushOption = (mode: SubscriptionQrMode, payload: string) => {
    const trimmed = payload.trim();
    if (!trimmed) return;
    options.push({
      mode,
      payload: trimmed,
      labelKey: QR_MODE_LABEL_KEYS[mode],
    });
  };

  if (isCloudflare) {
    const sbPayload =
      (input.singboxImportUrl ?? '').trim() ||
      (subscribeUrl
        ? buildSingboxImportUrl(appendQueryFormat(subscribeUrl, 'singbox'), profileName)
        : '');
    const clashPayload =
      (input.clashImportUrl ?? '').trim() ||
      (subscribeUrl
        ? buildClashImportUrl(appendQueryFormat(subscribeUrl, 'clash'), profileName)
        : '');
    const srPayload =
      (input.shadowrocketImportUrl ?? '').trim() ||
      (subscribeUrl
        ? buildShadowrocketImportUrl(appendQueryFormat(subscribeUrl, 'uri'), profileName)
        : '');

    pushOption('singbox', sbPayload);
    pushOption('clash', clashPayload);
    pushOption('shadowrocket', srPayload);
    pushOption('url', subscribeUrl);
    return options;
  }

  if (effectiveFormat === 'clash_mihomo' || effectiveFormat === 'clash') {
    const clashPayload =
      (input.clashImportUrl ?? '').trim() ||
      (subscribeUrl ? buildClashImportUrl(subscribeUrl, profileName) : '');
    pushOption('clash', clashPayload);
    pushOption('url', subscribeUrl);
    return options;
  }

  if (effectiveFormat === 'uri_list' || effectiveFormat === 'uri') {
    const srPayload =
      (input.shadowrocketImportUrl ?? '').trim() ||
      (subscribeUrl ? buildShadowrocketImportUrl(subscribeUrl, profileName) : '');
    pushOption('shadowrocket', srPayload);
    pushOption('url', subscribeUrl);
    return options;
  }

  const sbPayload =
    (input.singboxImportUrl ?? '').trim() ||
    (subscribeUrl ? buildSingboxImportUrl(subscribeUrl, profileName) : '');
  pushOption('singbox', sbPayload);
  pushOption('url', subscribeUrl);
  return options;
}
