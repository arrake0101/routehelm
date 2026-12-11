import type { AirlockHit, AirlockPreviewResult } from './agent-types';
import type { PreviewPromptAirlockOptions } from './bridge/types';

function maskHintAscii(secret: string): string {
  const s = secret.trim();
  if (s.length <= 4) return '****';
  const head = s.slice(0, 2).replace(/[^\x20-\x7e]/g, '*');
  const tail = s.slice(-2).replace(/[^\x20-\x7e]/g, '*');
  return `${head}****${tail}`;
}

function hasPublicIPv4Standalone(text: string): string {
  const m = text.match(/\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})\b/g);
  if (!m) return '';
  for (const ip of m) {
    const octets = ip.split('.').map(Number);
    if (octets.length !== 4) continue;
    const [a, b] = octets;
    if (a === 10 || a === 127 || a === 0) continue;
    if (a === 192 && b === 168) continue;
    if (a === 172 && b >= 16 && b <= 31) continue;
    return ip;
  }
  return '';
}

export function previewPromptAirlockStandalone(
  raw: string,
  options?: PreviewPromptAirlockOptions,
): AirlockPreviewResult {
  if (!raw || !raw.trim()) {
    return { displayText: raw, llmText: raw, hits: [], hasSecrets: false, hasSuspicious: false };
  }
  const promoteSuspicious = Boolean(options?.promoteSuspicious);
  const spans: Array<{ start: number; end: number; kind: string; confidence: 'high' | 'suspicious' }> = [];
  const hostHint = hasPublicIPv4Standalone(raw);
  const isAlreadyToken = (val: string): boolean =>
    !val ||
    val.startsWith('vault://') ||
    val === '[REDACTED_SECRET]' ||
    /^\{\{[A-Z0-9_]+\}\}$/.test(val);

  const addSpan = (start: number, end: number, kind: string, confidence: 'high' | 'suspicious') => {
    if (start < 0 || end <= start) return;
    for (const s of spans) {
      if (start < s.end && end > s.start) return;
    }
    spans.push({ start, end, kind, confidence });
  };

  // 1. PEM private keys
  const pemRe = /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----/g;
  for (const m of raw.matchAll(pemRe)) {
    if (m.index !== undefined) {
      addSpan(m.index, m.index + m[0].length, 'ssh_private_key', 'high');
    }
  }

  // 2. Named CJK / English passwords & keys
  const namedRe =
    /(?:(?:root\s*|ssh\s*|登录|初始|默认|服务器|主机)?(?:密码|密碼|口令|私钥密码|密钥|私钥)|(?:password|passwd|passphrase|pwd|pass|secret|api[_-]?key|token))["']?[ \t]*(?:[:：=][ \t]*|[为為是][ \t]*[:：]?[ \t]*|[ \t]+)(?:"([^"\r\n]{4,128})"|'([^'\r\n]{4,128})'|([^\s"'`，。；：、]{4,96}))/gi;
  for (const m of raw.matchAll(namedRe)) {
    const val = m[1] || m[2] || m[3] || '';
    if (isAlreadyToken(val)) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 2b. sshpass -p <password>
  const sshpassRe = /\bsshpass\s+-p\s*(?:"([^"\r\n]+)"|'([^'\r\n]+)'|([^\s"'`，。；：、]+))/gi;
  for (const m of raw.matchAll(sshpassRe)) {
    const val = m[1] || m[2] || m[3] || '';
    if (isAlreadyToken(val)) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 2c. Two-line VPS panel copy-paste labels (e.g. "密码\nHk9#mP2$vL8q")
  const twoLineRe =
    /(?:^|\r?\n)[ \t]*(?:(?:root\s*|ssh\s*|登录|初始|默认|服务器|主机|系统|面板)?(?:密码|密碼|口令)|(?:initial\s+|root\s+|ssh\s+)?(?:password|passwd|passphrase))[ \t]*[:：]?[ \t]*\r?\n[ \t]*([^\s"'`，。；：、]{4,96})/gi;
  for (const m of raw.matchAll(twoLineRe)) {
    const val = m[1] || '';
    if (isAlreadyToken(val) || val.includes(':') || val.includes('：')) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 3. Bare VPS tuple: IP [port] user pass
  const bareRe =
    /\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})(?:(?:\s+|[:/])\d{2,5})?(?:\s+|[:/])(root|ubuntu|debian|centos|alpine|admin|ec2-user)(?:\s+|[:/])([^\s"'`，。；：、]{6,96})/gi;
  for (const m of raw.matchAll(bareRe)) {
    const val = m[3] || '';
    if (isAlreadyToken(val)) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 4. Suspicious unlabeled high-entropy token adjacent to a public IPv4
  if (hostHint) {
    const tokRe = /[^\s，。；：、“”‘’（）【】]+/g;
    for (const m of raw.matchAll(tokRe)) {
      const tok = m[0];
      const start = m.index ?? 0;
      const end = start + tok.length;
      if (tok.length < 8 || tok.length > 64 || !/^[\x21-\x7e]+$/.test(tok)) continue;
      if (tok.includes('=') || tok.includes('://') || tok.startsWith('/') || tok.startsWith('@')) continue;
      if (/^\d+\.\d+\.\d+\.\d+(?::\d+)?$/.test(tok)) continue;
      if (/^\d+-\d+$/.test(tok) || isAlreadyToken(tok)) continue;
      let hasUpper = false;
      let hasLower = false;
      let hasDigit = false;
      let hasSym = false;
      for (const ch of tok) {
        if (ch >= 'A' && ch <= 'Z') hasUpper = true;
        else if (ch >= 'a' && ch <= 'z') hasLower = true;
        else if (ch >= '0' && ch <= '9') hasDigit = true;
        else if (ch !== '-' && ch !== '_' && ch !== '.') hasSym = true;
      }
      if (!hasSym && /^[A-Za-z0-9]+(?:[-_.][A-Za-z0-9]+)+$/.test(tok)) continue;
      const classes = Number(hasUpper) + Number(hasLower) + Number(hasDigit) + Number(hasSym);
      if (classes >= 3 && (hasSym || tok.length >= 12)) {
        addSpan(start, end, 'secret', 'suspicious');
      }
    }
  }

  spans.sort((a, b) => a.start - b.start);
  let displayText = '';
  let llmText = '';
  let cursor = 0;
  const hits: AirlockHit[] = [];
  let hasSecrets = false;
  let hasSuspicious = false;
  let passSeq = 0;
  let keySeq = 0;
  let tokenSeq = 0;
  const placeholderBySecret = new Map<string, string>();
  const nextPlaceholder = (kind: string, val: string): string => {
    const existing = placeholderBySecret.get(val);
    if (existing) return existing;
    let ph: string;
    if (kind === 'ssh_private_key') {
      keySeq += 1;
      ph = `{{SSH_PRIVATE_KEY_${keySeq}}}`;
    } else if (kind === 'ssh_password') {
      passSeq += 1;
      ph = `{{SSH_PASSWORD_${passSeq}}}`;
    } else {
      tokenSeq += 1;
      ph = `{{SECRET_TOKEN_${tokenSeq}}}`;
    }
    placeholderBySecret.set(val, ph);
    return ph;
  };

  for (const sp of spans) {
    const val = raw.slice(sp.start, sp.end);
    const promoted = sp.confidence === 'suspicious' && promoteSuspicious;
    const effectiveConfidence: 'high' | 'suspicious' = promoted ? 'high' : sp.confidence;
    const effectiveKind = promoted ? 'ssh_password' : sp.kind;
    if (effectiveConfidence === 'high') {
      const placeholder = nextPlaceholder(effectiveKind, val);
      hits.push({
        kind: effectiveKind,
        confidence: 'high',
        hint: maskHintAscii(val),
        length: Array.from(val).length,
        ...(hostHint ? { hostHint } : {}),
        placeholder,
      });
      hasSecrets = true;
      displayText += raw.slice(cursor, sp.start) + '••••••••';
      llmText += raw.slice(cursor, sp.start) + placeholder;
      cursor = sp.end;
    } else {
      hits.push({
        kind: effectiveKind,
        confidence: 'suspicious',
        hint: maskHintAscii(val),
        length: Array.from(val).length,
        ...(hostHint ? { hostHint } : {}),
      });
      hasSuspicious = true;
    }
  }
  displayText += raw.slice(cursor);
  llmText += raw.slice(cursor);

  return {
    displayText,
    llmText,
    hits,
    hasSecrets,
    hasSuspicious,
  };
}
