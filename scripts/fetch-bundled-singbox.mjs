#!/usr/bin/env node
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import zlib from 'node:zlib';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const REPO_ROOT = path.resolve(__dirname, '..');

export const DEFAULT_SINGBOX_VERSION = '1.14.3';
export const SINGBOX_RELEASE_BASE = 'https://github.com/SagerNet/sing-box/releases/download';
export const SINGBOX_RELEASE_API_BASE = 'https://api.github.com/repos/SagerNet/sing-box/releases/tags';
export const SINGBOX_RAW_BASE = 'https://raw.githubusercontent.com/SagerNet/sing-box';

// Verified pinned SHA-256 archive digests matching internal/probe/singbox_kernel.go
export const PINNED_SINGBOX_SHA256 = Object.freeze({
  '1.14.3': Object.freeze({
    'sing-box-1.14.3-darwin-amd64.tar.gz': '6d002b74d03b478547349cc10af89e007868596e5aa931816d45da9f544715a9',
    'sing-box-1.14.3-darwin-arm64.tar.gz': '0360ce634a04c26a6b4fd957517987bb4f6c8950f63435ce3c5af2fcae5860c5',
    'sing-box-1.14.3-linux-amd64.tar.gz': 'e2bdf179c15a3652955dc44867e33ca0965c9c9b91b34267dcc5a5d639a5feee',
    'sing-box-1.14.3-linux-arm64.tar.gz': '29dae24d76bea3bc62d07dd3e60cfc12003de7debbd6b768df9be9c68360174e',
    'sing-box-1.14.3-windows-amd64.zip': 'd8b86ef58936dba9230ec6a57ffa4243933f3c14ef4809828b6c553440ed1518',
    'sing-box-1.14.3-windows-arm64.zip': '195b35424c6e3f5913954c7f08c5d8ba2d2199f6d18eb27a3972a5a29cdaa78c',
  }),
});

export const WINTUN_VERSION = '0.14.1';
export const WINTUN_URL = `https://www.wintun.net/builds/wintun-${WINTUN_VERSION}.zip`;
export const WINTUN_SHA256 = '07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51';

const MAX_ARCHIVE_BYTES = 100 * 1024 * 1024;
const MAX_ENTRY_BYTES = 128 * 1024 * 1024;
const LICENSE_FILENAME = 'THIRD_PARTY_SINGBOX_LICENSE.txt';
const MANIFEST_FILENAME = '.bundle-manifest.json';
const LOCAL_GPL3_PATH = path.join(REPO_ROOT, 'build', 'licenses', 'GPL-3.0.txt');
const GPL3_CANONICAL_URL = 'https://www.gnu.org/licenses/gpl-3.0.txt';
const GPL3_SHA256 = '3972dc9744f6499f0f9b2dbf76696f2ae7ad8af9b23dde66d6af86c9dfb36986';

const VALID_OS = new Set(['windows', 'darwin', 'linux']);
const VALID_ARCH = new Set(['amd64', 'arm64']);

function detectHostOS() {
  switch (process.platform) {
    case 'win32':
      return 'windows';
    case 'darwin':
      return 'darwin';
    case 'linux':
      return 'linux';
    default:
      throw new Error(`Unsupported host platform: ${process.platform}. Pass --os <windows|darwin|linux>.`);
  }
}

function detectHostArch() {
  switch (process.arch) {
    case 'x64':
      return 'amd64';
    case 'arm64':
      return 'arm64';
    default:
      throw new Error(`Unsupported host architecture: ${process.arch}. Pass --arch <amd64|arm64>.`);
  }
}

function printUsage() {
  console.log(`Usage:
  node scripts/fetch-bundled-singbox.mjs [options]

Options:
  --os <windows|darwin|linux>   Target OS (default: current host)
  --arch <amd64|arm64>          Target architecture (default: current host)
  --out <targetBinDir>          Output directory (default: bin/bin)
  --version <semver>            sing-box version (default: ${DEFAULT_SINGBOX_VERSION})
  --mirror <url>                Optional HTTP(S) mirror prefix or template with {url}
  --force                       Re-download and overwrite even if manifest matches
  -h, --help                    Show this help message`);
}

function parseArgs(argv) {
  const opts = {
    os: '',
    arch: '',
    out: '',
    version: DEFAULT_SINGBOX_VERSION,
    mirror: '',
    force: false,
    help: false,
  };

  for (let i = 0; i < argv.length; i += 1) {
    const raw = argv[i];
    if (raw === '-h' || raw === '--help') {
      opts.help = true;
      return opts;
    }
    if (raw === '--force') {
      opts.force = true;
      continue;
    }

    let flag = raw;
    let value;
    const eqIdx = raw.indexOf('=');
    if (eqIdx > 0 && raw.startsWith('--')) {
      flag = raw.slice(0, eqIdx);
      value = raw.slice(eqIdx + 1);
    } else if (raw.startsWith('--')) {
      if (i + 1 >= argv.length) {
        throw new Error(`Missing value for ${flag}`);
      }
      i += 1;
      value = argv[i];
    } else {
      throw new Error(`Unexpected positional argument: ${raw}`);
    }

    switch (flag) {
      case '--os':
        opts.os = String(value).trim().toLowerCase();
        break;
      case '--arch':
        opts.arch = String(value).trim().toLowerCase();
        break;
      case '--out':
        opts.out = String(value).trim();
        break;
      case '--version':
        opts.version = String(value).trim().replace(/^v/i, '');
        break;
      case '--mirror':
        opts.mirror = String(value).trim();
        break;
      default:
        throw new Error(`Unknown option: ${flag}`);
    }
  }

  if (!opts.os) opts.os = detectHostOS();
  if (!opts.arch) opts.arch = detectHostArch();
  if (!opts.out) opts.out = path.join(REPO_ROOT, 'bin', 'bin');

  if (!VALID_OS.has(opts.os)) {
    throw new Error(`Invalid --os "${opts.os}". Expected one of: windows, darwin, linux.`);
  }
  if (!VALID_ARCH.has(opts.arch)) {
    throw new Error(`Invalid --arch "${opts.arch}". Expected one of: amd64, arm64.`);
  }
  if (!/^[0-9A-Za-z._-]+$/.test(opts.version)) {
    throw new Error(`Invalid --version "${opts.version}".`);
  }
  if (opts.mirror && /[\r\n\x00\s]/.test(opts.mirror)) {
    throw new Error('Invalid --mirror: must not contain whitespace or control characters.');
  }

  opts.out = path.resolve(opts.out);
  return opts;
}

function sha256Buffer(buf) {
  return crypto.createHash('sha256').update(buf).digest('hex');
}

function sha256File(filePath) {
  return sha256Buffer(fs.readFileSync(filePath));
}

function isValidSHA256Hex(s) {
  return typeof s === 'string' && /^[0-9a-fA-F]{64}$/.test(s);
}

function applyMirror(canonicalUrl, mirror, { allowReleaseDownloadShorthand = false, version = '', fileName = '' } = {}) {
  const m = (mirror || '').trim();
  if (!m) return canonicalUrl;
  const trimmed = m.replace(/\/+$/, '');
  if (trimmed.includes('{url}')) {
    return trimmed.replaceAll('{url}', canonicalUrl);
  }
  if (allowReleaseDownloadShorthand && trimmed.toLowerCase().endsWith('/releases/download')) {
    return `${trimmed}/v${version}/${fileName}`;
  }
  return `${trimmed}/${canonicalUrl}`;
}

async function fetchBufferWithRetry(url, { maxBytes = MAX_ARCHIVE_BYTES, retries = 3, accept = '*/*' } = {}) {
  let lastErr;
  for (let attempt = 1; attempt <= retries; attempt += 1) {
    try {
      const res = await fetch(url, {
        redirect: 'follow',
        headers: {
          'User-Agent': 'RouteHelm-BundleFetcher/1.0',
          Accept: accept,
        },
      });
      if (!res.ok) {
        const retryable = res.status === 429 || res.status >= 500;
        const err = new Error(`HTTP ${res.status} ${res.statusText} fetching ${url}`);
        err.status = res.status;
        if (!retryable || attempt === retries) {
          throw err;
        }
        lastErr = err;
      } else {
        const contentLength = Number(res.headers.get('content-length') || 0);
        if (contentLength > maxBytes) {
          throw new Error(`Response from ${url} exceeds ${maxBytes} bytes limit (${contentLength} bytes)`);
        }
        const chunks = [];
        let total = 0;
        for await (const chunk of res.body) {
          const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
          total += buf.length;
          if (total > maxBytes) {
            throw new Error(`Downloaded payload from ${url} exceeds ${maxBytes} bytes limit`);
          }
          chunks.push(buf);
        }
        return Buffer.concat(chunks, total);
      }
    } catch (err) {
      lastErr = err;
      if (attempt === retries || (err && err.status && err.status >= 400 && err.status < 500 && err.status !== 429)) {
        throw err;
      }
    }
    const delayMs = 500 * attempt;
    await new Promise((resolve) => setTimeout(resolve, delayMs));
  }
  throw lastErr;
}

function parseSha256Sums(text, assetName) {
  for (const line of text.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const match = trimmed.match(/^([0-9a-fA-F]{64})\s+\*?(.+)$/);
    if (!match) continue;
    const [, hash, rawName] = match;
    const base = path.posix.basename(rawName.trim().replaceAll('\\', '/'));
    if (base === assetName) {
      return hash.toLowerCase();
    }
  }
  return '';
}

async function resolveExpectedSingBoxSha256(version, assetName, mirror) {
  const pinnedForVersion = PINNED_SINGBOX_SHA256[version];
  if (pinnedForVersion && pinnedForVersion[assetName]) {
    return {
      sha256: pinnedForVersion[assetName].toLowerCase(),
      source: 'pinned',
    };
  }

  // Fallback for non-pinned versions: verify against upstream sha256sums.txt or GitHub release API digest.
  // Fails closed if neither returns a valid SHA-256 digest.
  const checksumAsset = `sing-box-${version}-sha256sums.txt`;
  const checksumUrl = applyMirror(
    `${SINGBOX_RELEASE_BASE}/v${version}/${checksumAsset}`,
    mirror,
    { allowReleaseDownloadShorthand: true, version, fileName: checksumAsset },
  );
  try {
    const buf = await fetchBufferWithRetry(checksumUrl, { maxBytes: 4 * 1024 * 1024, retries: 2 });
    const parsed = parseSha256Sums(buf.toString('utf8'), assetName);
    if (isValidSHA256Hex(parsed)) {
      return { sha256: parsed, source: 'sha256sums.txt' };
    }
  } catch (err) {
    if (!err || err.status !== 404) {
      // Continue to GitHub Release API fallback
    }
  }

  const apiUrl = applyMirror(`${SINGBOX_RELEASE_API_BASE}/v${version}`, mirror);
  try {
    const buf = await fetchBufferWithRetry(apiUrl, {
      maxBytes: 4 * 1024 * 1024,
      retries: 2,
      accept: 'application/vnd.github+json',
    });
    const release = JSON.parse(buf.toString('utf8'));
    if (Array.isArray(release.assets)) {
      const asset = release.assets.find((item) => item && item.name === assetName);
      if (asset && typeof asset.digest === 'string') {
        const digest = asset.digest.replace(/^sha256:/i, '').trim().toLowerCase();
        if (isValidSHA256Hex(digest)) {
          return { sha256: digest, source: 'github-api' };
        }
      }
    }
  } catch {
    // Fall through to fail-closed error
  }

  throw new Error(
    `Cannot verify SHA-256 for ${assetName} (version ${version}): not in pinned table and upstream checksums unavailable. Refusing to install unverified binary.`,
  );
}

// Pure-Node CRC32 fallback (used only if zlib.crc32 is unavailable)
let crc32Table = null;
function computeCrc32(buf) {
  if (typeof zlib.crc32 === 'function') {
    return zlib.crc32(buf) >>> 0;
  }
  if (!crc32Table) {
    crc32Table = new Uint32Array(256);
    for (let i = 0; i < 256; i += 1) {
      let c = i;
      for (let j = 0; j < 8; j += 1) {
        c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
      }
      crc32Table[i] = c >>> 0;
    }
  }
  let crc = 0xffffffff;
  for (let i = 0; i < buf.length; i += 1) {
    crc = crc32Table[(crc ^ buf[i]) & 0xff] ^ (crc >>> 8);
  }
  return (crc ^ 0xffffffff) >>> 0;
}

function normalizeArchivePath(rawName) {
  const slash = rawName.replaceAll('\\', '/').replace(/^\.\//, '');
  if (!slash || slash.startsWith('/') || slash.includes('\0')) {
    return '';
  }
  const parts = slash.split('/').filter(Boolean);
  if (parts.some((part) => part === '..' || part === '.')) {
    return '';
  }
  return parts.join('/');
}

/**
 * Pure zero-dependency ZIP central directory reader supporting Store (0) and Deflate (8).
 * Returns a Map<normalizedPath, Buffer> only for entries matching predicate(normalizedPath).
 */
function extractZipEntries(zipBuf, predicate) {
  // Locate End of Central Directory (EOCD) signature 0x06054b50 from end of buffer
  const minEocdSize = 22;
  const maxCommentLen = 65535;
  const searchStart = Math.max(0, zipBuf.length - minEocdSize - maxCommentLen);
  let eocdOffset = -1;
  for (let pos = zipBuf.length - minEocdSize; pos >= searchStart; pos -= 1) {
    if (zipBuf.readUInt32LE(pos) === 0x06054b50) {
      const commentLen = zipBuf.readUInt16LE(pos + 20);
      if (pos + minEocdSize + commentLen === zipBuf.length) {
        eocdOffset = pos;
        break;
      }
    }
  }
  if (eocdOffset < 0) {
    throw new Error('Invalid ZIP archive: End of Central Directory record not found');
  }

  const totalEntries = zipBuf.readUInt16LE(eocdOffset + 10);
  const cdSize = zipBuf.readUInt32LE(eocdOffset + 12);
  const cdOffset = zipBuf.readUInt32LE(eocdOffset + 16);
  if (cdOffset + cdSize > zipBuf.length) {
    throw new Error('Invalid ZIP archive: Central Directory out of bounds');
  }

  const results = new Map();
  let cursor = cdOffset;
  for (let i = 0; i < totalEntries; i += 1) {
    if (cursor + 46 > zipBuf.length || zipBuf.readUInt32LE(cursor) !== 0x02014b50) {
      throw new Error(`Invalid ZIP archive: corrupt Central Directory header at entry ${i}`);
    }
    const method = zipBuf.readUInt16LE(cursor + 10);
    const expectedCrc = zipBuf.readUInt32LE(cursor + 16);
    const compressedSize = zipBuf.readUInt32LE(cursor + 20);
    const uncompressedSize = zipBuf.readUInt32LE(cursor + 24);
    const nameLen = zipBuf.readUInt16LE(cursor + 28);
    const extraLen = zipBuf.readUInt16LE(cursor + 30);
    const commentLen = zipBuf.readUInt16LE(cursor + 32);
    const localHeaderOffset = zipBuf.readUInt32LE(cursor + 42);

    const rawName = zipBuf.subarray(cursor + 46, cursor + 46 + nameLen).toString('utf8');
    cursor += 46 + nameLen + extraLen + commentLen;

    if (rawName.endsWith('/')) continue;
    const normName = normalizeArchivePath(rawName);
    if (!normName || !predicate(normName)) continue;

    if (uncompressedSize > MAX_ENTRY_BYTES) {
      throw new Error(`ZIP entry ${normName} exceeds ${MAX_ENTRY_BYTES} bytes safety cap`);
    }
    if (localHeaderOffset + 30 > zipBuf.length || zipBuf.readUInt32LE(localHeaderOffset) !== 0x04034b50) {
      throw new Error(`Invalid ZIP archive: corrupt Local File Header for ${normName}`);
    }
    const localNameLen = zipBuf.readUInt16LE(localHeaderOffset + 26);
    const localExtraLen = zipBuf.readUInt16LE(localHeaderOffset + 28);
    const dataStart = localHeaderOffset + 30 + localNameLen + localExtraLen;
    const dataEnd = dataStart + compressedSize;
    if (dataEnd > zipBuf.length) {
      throw new Error(`Invalid ZIP archive: truncated data for ${normName}`);
    }

    const compressed = zipBuf.subarray(dataStart, dataEnd);
    let data;
    if (method === 0) {
      data = Buffer.from(compressed);
    } else if (method === 8) {
      data = zlib.inflateRawSync(compressed, { maxOutputLength: MAX_ENTRY_BYTES });
    } else {
      throw new Error(`Unsupported ZIP compression method ${method} for ${normName}`);
    }

    if (data.length !== uncompressedSize) {
      throw new Error(`ZIP size mismatch for ${normName}: got ${data.length}, expected ${uncompressedSize}`);
    }
    const actualCrc = computeCrc32(data);
    if (actualCrc !== expectedCrc) {
      throw new Error(
        `ZIP CRC-32 mismatch for ${normName}: got 0x${actualCrc.toString(16)}, expected 0x${expectedCrc.toString(16)}`,
      );
    }
    results.set(normName, data);
  }
  return results;
}

function readTarString(buf, start, len) {
  const slice = buf.subarray(start, start + len);
  const nul = slice.indexOf(0);
  return (nul >= 0 ? slice.subarray(0, nul) : slice).toString('utf8');
}

function readTarOctal(buf, start, len) {
  const raw = readTarString(buf, start, len).trim();
  if (!raw) return 0;
  return Number.parseInt(raw, 8);
}

function parsePaxPath(paxBuf) {
  const text = paxBuf.toString('utf8');
  let offset = 0;
  while (offset < text.length) {
    const space = text.indexOf(' ', offset);
    if (space < 0) break;
    const recLen = Number.parseInt(text.slice(offset, space), 10);
    if (!Number.isFinite(recLen) || recLen <= 0) break;
    const record = text.slice(space + 1, offset + recLen).replace(/\n$/, '');
    if (record.startsWith('path=')) {
      return record.slice('path='.length);
    }
    offset += recLen;
  }
  return '';
}

/**
 * Pure zero-dependency .tar.gz reader supporting POSIX/USTAR, GNU LongName ('L'), and PAX ('x').
 * Returns a Map<normalizedPath, Buffer> only for regular file entries matching predicate(normalizedPath).
 */
function extractTarGzEntries(tarGzBuf, predicate) {
  const tarBuf = zlib.gunzipSync(tarGzBuf, { maxOutputLength: 256 * 1024 * 1024 });
  const results = new Map();
  let offset = 0;
  let nextLongName = '';
  let nextPaxPath = '';

  while (offset + 512 <= tarBuf.length) {
    const header = tarBuf.subarray(offset, offset + 512);
    // Two zero blocks signal end-of-archive
    let allZero = true;
    for (let i = 0; i < 512; i += 1) {
      if (header[i] !== 0) {
        allZero = false;
        break;
      }
    }
    if (allZero) break;

    const nameField = readTarString(header, 0, 100);
    const size = readTarOctal(header, 124, 12);
    const typeFlag = String.fromCharCode(header[156] || 0x30);
    const prefix = readTarString(header, 345, 155);

    offset += 512;
    const dataEnd = offset + size;
    if (dataEnd > tarBuf.length) {
      throw new Error('Invalid tar.gz archive: truncated entry payload');
    }
    const payload = tarBuf.subarray(offset, dataEnd);
    const paddedSize = Math.ceil(size / 512) * 512;
    offset += paddedSize;

    if (typeFlag === 'L') {
      nextLongName = payload.toString('utf8').replace(/\0+$/, '');
      continue;
    }
    if (typeFlag === 'x') {
      const paxPath = parsePaxPath(payload);
      if (paxPath) nextPaxPath = paxPath;
      continue;
    }

    const rawName = nextPaxPath || nextLongName || (prefix ? `${prefix}/${nameField}` : nameField);
    nextLongName = '';
    nextPaxPath = '';

    // Regular file only ('0' or NUL)
    if (typeFlag !== '0' && typeFlag !== '\0') continue;
    const normName = normalizeArchivePath(rawName);
    if (!normName || !predicate(normName)) continue;
    if (size > MAX_ENTRY_BYTES) {
      throw new Error(`tar entry ${normName} exceeds ${MAX_ENTRY_BYTES} bytes safety cap`);
    }
    results.set(normName, Buffer.from(payload));
  }
  return results;
}

function writeFileAtomic(targetPath, data, mode) {
  const dir = path.dirname(targetPath);
  fs.mkdirSync(dir, { recursive: true });
  const tmpPath = path.join(dir, `.${path.basename(targetPath)}.${process.pid}.${Date.now()}.tmp`);
  try {
    fs.writeFileSync(tmpPath, data);
    if (mode !== undefined && process.platform !== 'win32') {
      fs.chmodSync(tmpPath, mode);
    }
    fs.renameSync(tmpPath, targetPath);
    if (mode !== undefined && process.platform !== 'win32') {
      fs.chmodSync(targetPath, mode);
    }
  } catch (err) {
    try {
      fs.rmSync(tmpPath, { force: true });
    } catch {
      // Ignore cleanup errors
    }
    throw err;
  }
}

async function fetchUpstreamSingBoxNotice(version, mirror) {
  const canonicalUrl = `${SINGBOX_RAW_BASE}/v${version}/LICENSE`;
  const trimmedMirror = (mirror || '').trim().replace(/\/+$/, '');
  const useMirror = trimmedMirror && !trimmedMirror.toLowerCase().endsWith('/releases/download');
  const url = useMirror ? applyMirror(canonicalUrl, mirror) : canonicalUrl;
  const buf = await fetchBufferWithRetry(url, { maxBytes: 1024 * 1024, retries: 3 });
  return buf.toString('utf8').replace(/\r\n/g, '\n').trim();
}

async function loadFullGPL3Text() {
  if (fs.existsSync(LOCAL_GPL3_PATH)) {
    const buf = fs.readFileSync(LOCAL_GPL3_PATH);
    if (sha256Buffer(buf) === GPL3_SHA256) {
      return buf.toString('utf8').replace(/\r\n/g, '\n').trim();
    }
  }
  const buf = await fetchBufferWithRetry(GPL3_CANONICAL_URL, { maxBytes: 1024 * 1024, retries: 3 });
  const actual = sha256Buffer(buf);
  if (actual !== GPL3_SHA256) {
    throw new Error(`Fetched GPL-3.0 text SHA-256 mismatch: got ${actual}, expected ${GPL3_SHA256}`);
  }
  return buf.toString('utf8').replace(/\r\n/g, '\n').trim();
}

function buildThirdPartyLicenseNotice({
  targetOS,
  targetArch,
  singBoxVersion,
  singBoxAsset,
  singBoxArchiveSha256,
  singBoxBinaryName,
  singBoxBinarySha256,
  wintunDllSha256,
  upstreamNoticeText,
  gplLicenseText,
}) {
  const lines = [
    'RouteHelm Third-Party Sidecar License & Source Compliance Notice',
    '================================================================',
    '',
    'RouteHelm itself is licensed under the MIT License.',
    '',
    '1. sing-box (External Sidecar Executable — GPL-3.0-or-later)',
    '------------------------------------------------------------',
    'RouteHelm bundles `sing-box` ONLY as an independent, standalone external',
    'executable located alongside RouteHelm (never statically linked or compiled',
    'into the RouteHelm binary) and communicates with it strictly via process',
    'execution, JSON configuration files, and local IPC/HTTP APIs.',
    '',
    `  Component:        sing-box v${singBoxVersion}`,
    `  Target Platform:  ${targetOS}/${targetArch}`,
    `  Bundled Binary:   ${singBoxBinaryName}`,
    `  Binary SHA-256:   ${singBoxBinarySha256}`,
    `  Upstream Archive: ${singBoxAsset}`,
    `  Archive SHA-256:  ${singBoxArchiveSha256}`,
    `  License:          GNU General Public License v3.0 or later (GPL-3.0-or-later)`,
    `  Upstream Repo:    https://github.com/SagerNet/sing-box`,
    `  Release Tag:      https://github.com/SagerNet/sing-box/releases/tag/v${singBoxVersion}`,
    `  Source Tarball:   https://github.com/SagerNet/sing-box/archive/refs/tags/v${singBoxVersion}.tar.gz`,
    '',
  ];

  if (targetOS === 'windows') {
    lines.push(
      '2. WireGuard Wintun Driver Library (Windows — GPL-2.0 / Prebuilt License)',
      '-------------------------------------------------------------------------',
      'On Windows, RouteHelm also bundles the official signed WireGuard `wintun.dll`',
      'alongside `sing-box.exe` to enable TUN mode without runtime extraction.',
      '',
      `  Component:        Wintun v${WINTUN_VERSION}`,
      `  Target Arch:      ${targetArch}`,
      `  Bundled Library:  wintun.dll`,
      `  DLL SHA-256:      ${wintunDllSha256}`,
      `  Upstream Archive: ${WINTUN_URL}`,
      `  Archive SHA-256:  ${WINTUN_SHA256}`,
      '  License:          GNU General Public License v2.0 / WireGuard Wintun Prebuilt Driver License',
      '  Upstream Home:    https://www.wintun.net/',
      '  Source Repo:      https://git.zx2c4.com/wintun/about/',
      '',
    );
  }

  if (upstreamNoticeText) {
    lines.push(
      '================================================================',
      `Upstream SagerNet/sing-box v${singBoxVersion} LICENSE Notice`,
      '================================================================',
      '',
      upstreamNoticeText.trim(),
      '',
    );
  }

  lines.push(
    '================================================================',
    'Full GNU General Public License Version 3 (GPL-3.0)',
    '================================================================',
    '',
    gplLicenseText.trim(),
    '',
  );

  return lines.join('\n');
}

function checkIdempotentCache(outDir, { targetOS, targetArch, version, expectedSingBoxArchiveSha256 }) {
  const manifestPath = path.join(outDir, MANIFEST_FILENAME);
  if (!fs.existsSync(manifestPath)) return null;

  let manifest;
  try {
    manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
  } catch {
    return null;
  }

  if (
    manifest?.schemaVersion !== 1 ||
    manifest?.os !== targetOS ||
    manifest?.arch !== targetArch ||
    manifest?.singBox?.version !== version
  ) {
    return null;
  }

  if (
    expectedSingBoxArchiveSha256 &&
    manifest?.singBox?.archiveSha256?.toLowerCase() !== expectedSingBoxArchiveSha256.toLowerCase()
  ) {
    return null;
  }

  const singBoxBinaryName = targetOS === 'windows' ? 'sing-box.exe' : 'sing-box';
  const singBoxPath = path.join(outDir, singBoxBinaryName);
  const licensePath = path.join(outDir, LICENSE_FILENAME);

  if (!fs.existsSync(singBoxPath) || !fs.existsSync(licensePath)) return null;
  if (sha256File(singBoxPath) !== manifest?.singBox?.binarySha256) return null;
  if (sha256File(licensePath) !== manifest?.license?.sha256) return null;

  if (targetOS === 'windows') {
    const wintunPath = path.join(outDir, 'wintun.dll');
    if (
      manifest?.wintun?.version !== WINTUN_VERSION ||
      manifest?.wintun?.archiveSha256?.toLowerCase() !== WINTUN_SHA256.toLowerCase() ||
      !fs.existsSync(wintunPath) ||
      sha256File(wintunPath) !== manifest?.wintun?.dllSha256
    ) {
      return null;
    }
  }

  return manifest;
}

export async function fetchBundledSingBox(opts) {
  const targetOS = opts.os;
  const targetArch = opts.arch;
  const version = opts.version;
  const outDir = opts.out;
  const mirror = opts.mirror || '';
  const force = Boolean(opts.force);

  const archiveExt = targetOS === 'windows' ? 'zip' : 'tar.gz';
  const singBoxBinaryName = targetOS === 'windows' ? 'sing-box.exe' : 'sing-box';
  const singBoxAsset = `sing-box-${version}-${targetOS}-${targetArch}.${archiveExt}`;

  const pinnedArchiveSha = PINNED_SINGBOX_SHA256[version]?.[singBoxAsset] || '';

  if (!force) {
    const cached = checkIdempotentCache(outDir, {
      targetOS,
      targetArch,
      version,
      expectedSingBoxArchiveSha256: pinnedArchiveSha,
    });
    if (cached) {
      console.log(
        `[fetch-bundled-singbox] Up-to-date (${targetOS}/${targetArch}, sing-box v${version}${
          targetOS === 'windows' ? ` + wintun v${WINTUN_VERSION}` : ''
        }) in ${outDir}`,
      );
      return { skipped: true, manifest: cached };
    }
  }

  fs.mkdirSync(outDir, { recursive: true });

  // 1. Resolve and enforce expected SHA-256 for sing-box archive (fail closed)
  const expected = await resolveExpectedSingBoxSha256(version, singBoxAsset, mirror);
  const singBoxUrl = applyMirror(`${SINGBOX_RELEASE_BASE}/v${version}/${singBoxAsset}`, mirror, {
    allowReleaseDownloadShorthand: true,
    version,
    fileName: singBoxAsset,
  });

  console.log(`[fetch-bundled-singbox] Downloading ${singBoxAsset} (${expected.source} SHA-256)...`);
  const singBoxArchiveBuf = await fetchBufferWithRetry(singBoxUrl, { maxBytes: MAX_ARCHIVE_BYTES });
  const actualSingBoxSha = sha256Buffer(singBoxArchiveBuf);
  if (actualSingBoxSha !== expected.sha256) {
    throw new Error(
      `SHA-256 mismatch for ${singBoxAsset}: got ${actualSingBoxSha}, expected ${expected.sha256}`,
    );
  }
  console.log(`[fetch-bundled-singbox] Verified ${singBoxAsset} SHA-256: ${actualSingBoxSha}`);

  // 2. Extract sing-box executable (and upstream LICENSE if present in archive)
  const matcher = (entryPath) => {
    const base = path.posix.basename(entryPath);
    return base === singBoxBinaryName || base.toUpperCase() === 'LICENSE';
  };
  const extracted =
    archiveExt === 'zip'
      ? extractZipEntries(singBoxArchiveBuf, matcher)
      : extractTarGzEntries(singBoxArchiveBuf, matcher);

  let singBoxBinBuf = null;
  let archiveLicenseBuf = null;
  for (const [entryPath, data] of extracted.entries()) {
    const base = path.posix.basename(entryPath);
    if (base === singBoxBinaryName && !singBoxBinBuf) {
      singBoxBinBuf = data;
    } else if (base.toUpperCase() === 'LICENSE' && !archiveLicenseBuf) {
      archiveLicenseBuf = data;
    }
  }
  if (!singBoxBinBuf || singBoxBinBuf.length === 0) {
    throw new Error(`Archive ${singBoxAsset} did not contain ${singBoxBinaryName}`);
  }

  const singBoxOutPath = path.join(outDir, singBoxBinaryName);
  writeFileAtomic(singBoxOutPath, singBoxBinBuf, targetOS === 'windows' ? undefined : 0o755);
  const singBoxBinarySha256 = sha256Buffer(singBoxBinBuf);

  // 3. On Windows, download & verify WireGuard wintun.dll (v0.14.1)
  let wintunDllSha256 = '';
  if (targetOS === 'windows') {
    console.log(`[fetch-bundled-singbox] Downloading wintun-${WINTUN_VERSION}.zip (pinned SHA-256)...`);
    let wintunArchiveBuf;
    try {
      wintunArchiveBuf = await fetchBufferWithRetry(WINTUN_URL, { maxBytes: 16 * 1024 * 1024 });
    } catch (directErr) {
      const trimmedMirror = mirror.trim().replace(/\/+$/, '');
      if (trimmedMirror && !trimmedMirror.toLowerCase().endsWith('/releases/download')) {
        wintunArchiveBuf = await fetchBufferWithRetry(applyMirror(WINTUN_URL, mirror), {
          maxBytes: 16 * 1024 * 1024,
        });
      } else {
        throw directErr;
      }
    }
    const actualWintunSha = sha256Buffer(wintunArchiveBuf);
    if (actualWintunSha !== WINTUN_SHA256) {
      throw new Error(
        `SHA-256 mismatch for wintun-${WINTUN_VERSION}.zip: got ${actualWintunSha}, expected ${WINTUN_SHA256}`,
      );
    }
    console.log(`[fetch-bundled-singbox] Verified wintun-${WINTUN_VERSION}.zip SHA-256: ${actualWintunSha}`);

    const wantedWintunPath = `wintun/bin/${targetArch}/wintun.dll`;
    const wintunEntries = extractZipEntries(
      wintunArchiveBuf,
      (entryPath) => entryPath.toLowerCase() === wantedWintunPath,
    );
    const wintunDllBuf = [...wintunEntries.values()][0];
    if (!wintunDllBuf || wintunDllBuf.length === 0) {
      throw new Error(`wintun-${WINTUN_VERSION}.zip did not contain ${wantedWintunPath}`);
    }

    const wintunOutPath = path.join(outDir, 'wintun.dll');
    writeFileAtomic(wintunOutPath, wintunDllBuf);
    wintunDllSha256 = sha256Buffer(wintunDllBuf);
  }

  // 4. Write GPL-3.0 compliance & source notice (THIRD_PARTY_SINGBOX_LICENSE.txt)
  let upstreamNoticeText = '';
  let gplLicenseText = '';
  if (archiveLicenseBuf) {
    const candidate = archiveLicenseBuf.toString('utf8').replace(/\r\n/g, '\n').trim();
    if (candidate.includes('GNU GENERAL PUBLIC LICENSE') && candidate.includes('Version 3, 29 June 2007')) {
      gplLicenseText = candidate;
    } else if (candidate.length > 0) {
      upstreamNoticeText = candidate;
    }
  }
  if (!upstreamNoticeText && !gplLicenseText) {
    try {
      upstreamNoticeText = await fetchUpstreamSingBoxNotice(version, mirror);
    } catch {
      // Upstream notice is supplemental when full GPL-3.0 text is embedded below
    }
  }
  if (!gplLicenseText) {
    gplLicenseText = await loadFullGPL3Text();
  }

  const noticeText = buildThirdPartyLicenseNotice({
    targetOS,
    targetArch,
    singBoxVersion: version,
    singBoxAsset,
    singBoxArchiveSha256: actualSingBoxSha,
    singBoxBinaryName,
    singBoxBinarySha256,
    wintunDllSha256,
    upstreamNoticeText,
    gplLicenseText,
  });
  const noticeBuf = Buffer.from(noticeText, 'utf8');
  const licenseOutPath = path.join(outDir, LICENSE_FILENAME);
  writeFileAtomic(licenseOutPath, noticeBuf, 0o644);
  const licenseSha256 = sha256Buffer(noticeBuf);

  // 5. Write idempotency manifest
  const manifest = {
    schemaVersion: 1,
    os: targetOS,
    arch: targetArch,
    singBox: {
      version,
      asset: singBoxAsset,
      archiveSha256: actualSingBoxSha,
      binary: singBoxBinaryName,
      binarySha256: singBoxBinarySha256,
    },
    ...(targetOS === 'windows'
      ? {
          wintun: {
            version: WINTUN_VERSION,
            archiveSha256: WINTUN_SHA256,
            dll: 'wintun.dll',
            dllSha256: wintunDllSha256,
          },
        }
      : {}),
    license: {
      file: LICENSE_FILENAME,
      sha256: licenseSha256,
    },
  };
  writeFileAtomic(
    path.join(outDir, MANIFEST_FILENAME),
    Buffer.from(`${JSON.stringify(manifest, null, 2)}\n`, 'utf8'),
    0o644,
  );

  console.log(
    `[fetch-bundled-singbox] Bundled ${singBoxBinaryName}${
      targetOS === 'windows' ? ' + wintun.dll' : ''
    } + ${LICENSE_FILENAME} into ${outDir}`,
  );
  return { skipped: false, manifest };
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  if (opts.help) {
    printUsage();
    return;
  }
  await fetchBundledSingBox(opts);
}

function isMainModule() {
  if (!process.argv[1]) return false;
  try {
    const argvPath = fs.realpathSync(path.resolve(process.argv[1]));
    const selfPath = fs.realpathSync(__filename);
    return process.platform === 'win32'
      ? argvPath.toLowerCase() === selfPath.toLowerCase()
      : argvPath === selfPath;
  } catch {
    const argvPath = path.resolve(process.argv[1]);
    return process.platform === 'win32'
      ? argvPath.toLowerCase() === __filename.toLowerCase()
      : argvPath === __filename;
  }
}

if (isMainModule()) {
  main().catch((err) => {
    const cause = err?.cause?.code || err?.cause?.message || '';
    const detail = cause ? `${err?.message || err} (${cause})` : `${err?.message || err}`;
    console.error(`[fetch-bundled-singbox] Error: ${detail}`);
    process.exit(1);
  });
}
