import type { SshRouteMode } from './bridge/types';

export function normalizeSshRouteMode(raw?: string): SshRouteMode {
  if (raw === 'proxy' || raw === 'jump' || raw === 'direct_nic') return raw;
  return 'system';
}

/**
 * Normalizes a host address by stripping optional surrounding IPv6 brackets
 * (e.g. "[2001:db8::1]" -> "2001:db8::1") while leaving IPv4 and hostnames intact.
 */
export function formatHostAddress(host: string): string {
  const trimmed = (host || '').trim();
  if (!trimmed) return '';
  if (trimmed.startsWith('[') && trimmed.endsWith(']') && trimmed.length > 2) {
    return trimmed.slice(1, -1).trim();
  }
  return trimmed;
}

/**
 * Formats host + port safely for IPv4, hostnames, and IPv6 literals.
 * Bare or bracketed IPv6 addresses render as "[2001:db8::1]:22" instead of "2001:db8::1:22".
 */
export function formatHostPort(host: string, port?: number | string): string {
  const raw = formatHostAddress(host);
  if (!raw) return '';
  const hasPort = port !== undefined && port !== null && String(port).trim() !== '';
  if (!hasPort) {
    return raw;
  }
  const isIpv6 = raw.includes(':');
  return isIpv6 ? `[${raw}]:${port}` : `${raw}:${port}`;
}

export function formatUserHostPort(
  username: string | undefined,
  host: string,
  port?: number | string,
): string {
  const target = formatHostPort(host, port);
  const user = (username || '').trim();
  return user && target ? `${user}@${target}` : target;
}

const HOST_KEY_MISMATCH_RE =
  /host key fingerprint mismatch|ErrHostKeyMismatch|host_key_mismatch/i;

export function isHostKeyMismatchError(msg?: string | null): boolean {
  if (!msg) return false;
  return HOST_KEY_MISMATCH_RE.test(msg);
}
