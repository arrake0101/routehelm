import QRCode from 'qrcode';
import { describe, expect, it } from 'vitest';
import {
  encodeQrMatrix,
  qrSvg,
  renderQrSvg,
  renderQrSvgDataUri,
  type QrErrorCorrectionLevel,
} from '../qr-svg';
import { generateOfflineQrDataUri } from '@/features/flow/flowUtils';

const utf8Encoder = new TextEncoder();
const utf8Decoder = new TextDecoder('utf-8', { fatal: true });

function assertMatrixMatchesQrCodeByteMode(
  text: string,
  errorCorrectionLevel: QrErrorCorrectionLevel = 'M',
) {
  const actual = encodeQrMatrix(text, errorCorrectionLevel);
  const expected = QRCode.create([{ data: utf8Encoder.encode(text), mode: 'byte' }], {
    errorCorrectionLevel,
  });

  expect(actual.version).toBe(expected.version);
  expect(actual.size).toBe(expected.modules.size);
  expect(actual.mask).toBe(expected.maskPattern);
  expect(Array.from(actual.modules)).toEqual(Array.from(expected.modules.data));
}

function assertMatrixMatchesQrCodeDefault(
  text: string,
  errorCorrectionLevel: QrErrorCorrectionLevel = 'M',
) {
  const actual = encodeQrMatrix(text, errorCorrectionLevel);
  const expected = QRCode.create(text, { errorCorrectionLevel });

  expect(actual.version).toBe(expected.version);
  expect(actual.size).toBe(expected.modules.size);
  expect(actual.mask).toBe(expected.maskPattern);
  expect(Array.from(actual.modules)).toEqual(Array.from(expected.modules.data));
}

// Independent SVG path rasterizer -> verifies rendered SVG represents the exact matrix
function parseSvgToMatrix(svg: string, expectedMargin: number): {
  size: number;
  modules: Uint8Array;
} {
  const vbMatch = /viewBox="0 0 (\d+) (\d+)"/.exec(svg);
  expect(vbMatch).not.toBeNull();
  const total = Number(vbMatch![1]);
  expect(Number(vbMatch![2])).toBe(total);
  const size = total - expectedMargin * 2;
  expect(size).toBeGreaterThanOrEqual(21);

  const fgMatch = /<path stroke="[^"]+" d="([^"]+)"\/>/.exec(svg);
  expect(fgMatch).not.toBeNull();
  const d = fgMatch![1];

  const modules = new Uint8Array(size * size);
  const tokenRe = /([Mmh])(-?\d+(?:\.\d+)?)(?: (-?\d+(?:\.\d+)?))?/g;
  let x = 0;
  let y = 0;
  let m: RegExpExecArray | null;
  while ((m = tokenRe.exec(d)) !== null) {
    const cmd = m[1];
    const a = Number(m[2]);
    const b = m[3] !== undefined ? Number(m[3]) : 0;
    if (cmd === 'M') {
      x = a;
      y = b;
    } else if (cmd === 'm') {
      x += a;
      y += b;
    } else if (cmd === 'h') {
      const row = Math.round(y - 0.5) - expectedMargin;
      const colStart = Math.round(x) - expectedMargin;
      const len = Math.round(a);
      for (let k = 0; k < len; k++) {
        const col = colStart + k;
        expect(row).toBeGreaterThanOrEqual(0);
        expect(row).toBeLessThan(size);
        expect(col).toBeGreaterThanOrEqual(0);
        expect(col).toBeLessThan(size);
        modules[row * size + col] = 1;
      }
      x += a;
    }
  }
  return { size, modules };
}

// Independent GF(256) syndrome & byte-mode QR payload verifier
function gfMulTest(a: number, b: number): number {
  let r = 0;
  for (let i = 0; i < 8; i++) {
    if (b & 1) r ^= a;
    a = (a << 1) ^ (a & 0x80 ? 0x11d : 0);
    b >>= 1;
  }
  return r;
}

function gfPowAlpha(exp: number): number {
  let v = 1;
  for (let i = 0; i < exp; i++) v = gfMulTest(v, 2);
  return v;
}

function evalPoly(coeffs: Uint8Array, x: number): number {
  let y = 0;
  for (let i = 0; i < coeffs.length; i++) {
    y = gfMulTest(y, x) ^ coeffs[i];
  }
  return y;
}

function verifyAndDecodeByteQr(modules: Uint8Array, size: number): string {
  const version = (size - 17) / 4;
  expect(Number.isInteger(version)).toBe(true);
  expect(version).toBeGreaterThanOrEqual(1);
  expect(version).toBeLessThanOrEqual(40);

  const get = (r: number, c: number) => modules[r * size + c];

  // Read & verify both copies of 15-bit format info + BCH(15,5)
  let fmtV = 0;
  let fmtH = 0;
  for (let i = 0; i < 15; i++) {
    const vr = i < 6 ? i : i < 8 ? i + 1 : size - 15 + i;
    fmtV |= get(vr, 8) << i;
    const hc = i < 8 ? size - 1 - i : i === 8 ? 7 : 14 - i;
    fmtH |= get(8, hc) << i;
  }
  expect(fmtV).toBe(fmtH);
  expect(get(size - 8, 8)).toBe(1);

  const unmaskedFmt = fmtV ^ 0x5412;
  let fmtRem = unmaskedFmt;
  for (let i = 4; i >= 0; i--) {
    if ((fmtRem >>> (i + 10)) & 1) fmtRem ^= 0x537 << i;
  }
  expect(fmtRem).toBe(0);

  const ecBit = (unmaskedFmt >>> 13) & 3;
  const mask = (unmaskedFmt >>> 10) & 7;
  const ecMap: Record<number, QrErrorCorrectionLevel> = { 1: 'L', 0: 'M', 3: 'Q', 2: 'H' };
  const ecLevel = ecMap[ecBit];
  expect(ecLevel).toBeDefined();

  // Verify version info copies for v >= 7
  if (version >= 7) {
    let ver1 = 0;
    let ver2 = 0;
    for (let i = 0; i < 18; i++) {
      const r = Math.floor(i / 3);
      const c = (i % 3) + size - 11;
      ver1 |= get(r, c) << i;
      ver2 |= get(c, r) << i;
    }
    expect(ver1).toBe(ver2);
    expect(ver1 >>> 12).toBe(version);
    let verRem = ver1;
    for (let i = 5; i >= 0; i--) {
      if ((verRem >>> (i + 12)) & 1) verRem ^= 0x1f25 << i;
    }
    expect(verRem).toBe(0);
  }

  // Mark function regions
  const reserved = new Uint8Array(size * size);
  const mark = (r: number, c: number) => {
    if (r >= 0 && r < size && c >= 0 && c < size) reserved[r * size + c] = 1;
  };
  for (const [fr, fc] of [
    [0, 0],
    [0, size - 7],
    [size - 7, 0],
  ]) {
    for (let dr = -1; dr <= 7; dr++) {
      for (let dc = -1; dc <= 7; dc++) mark(fr + dr, fc + dc);
    }
  }
  for (let i = 8; i < size - 8; i++) {
    mark(i, 6);
    mark(6, i);
  }
  if (version >= 2) {
    const count = Math.floor(version / 7) + 2;
    const step = version === 32 ? 26 : Math.ceil((size - 13) / (2 * count - 2)) * 2;
    const coords = [6];
    for (let i = 1; i < count; i++) coords.push(size - 7 - (count - 1 - i) * step);
    for (let i = 0; i < count; i++) {
      for (let j = 0; j < count; j++) {
        if ((i === 0 && j === 0) || (i === 0 && j === count - 1) || (i === count - 1 && j === 0)) {
          continue;
        }
        for (let dr = -2; dr <= 2; dr++) {
          for (let dc = -2; dc <= 2; dc++) mark(coords[i] + dr, coords[j] + dc);
        }
      }
    }
  }
  for (let i = 0; i < 15; i++) {
    const vr = i < 6 ? i : i < 8 ? i + 1 : size - 15 + i;
    const hc = i < 8 ? size - 1 - i : i === 8 ? 7 : 14 - i;
    mark(vr, 8);
    mark(8, hc);
  }
  mark(size - 8, 8);
  if (version >= 7) {
    for (let i = 0; i < 18; i++) {
      const r = Math.floor(i / 3);
      const c = (i % 3) + size - 11;
      mark(r, c);
      mark(c, r);
    }
  }

  const maskBit = (r: number, c: number): number => {
    switch (mask) {
      case 0: return (r + c) % 2 === 0 ? 1 : 0;
      case 1: return r % 2 === 0 ? 1 : 0;
      case 2: return c % 3 === 0 ? 1 : 0;
      case 3: return (r + c) % 3 === 0 ? 1 : 0;
      case 4: return (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0 ? 1 : 0;
      case 5: return (r * c) % 2 + (r * c) % 3 === 0 ? 1 : 0;
      case 6: return ((r * c) % 2 + (r * c) % 3) % 2 === 0 ? 1 : 0;
      default: return ((r + c) % 2 + (r * c) % 3) % 2 === 0 ? 1 : 0;
    }
  };

  // Extract raw bits in zig-zag order
  const rawBits: number[] = [];
  let dir = -1;
  let row = size - 1;
  for (let col = size - 1; col > 0; col -= 2) {
    if (col === 6) col--;
    while (true) {
      for (let c = 0; c < 2; c++) {
        const cc = col - c;
        if (!reserved[row * size + cc]) {
          rawBits.push(get(row, cc) ^ maskBit(row, cc));
        }
      }
      row += dir;
      if (row < 0 || row >= size) {
        row -= dir;
        dir = -dir;
        break;
      }
    }
  }

  const totalCodewords = Math.floor(rawBits.length / 8);
  const codewords = new Uint8Array(totalCodewords);
  for (let i = 0; i < totalCodewords; i++) {
    let b = 0;
    for (let k = 0; k < 8; k++) b = (b << 1) | rawBits[i * 8 + k];
    codewords[i] = b;
  }

  // Cross-check block structure from reference qrcode metadata via known capacity
  const ref = QRCode.create([{ data: new Uint8Array([65]), mode: 'byte' }], {
    version,
    errorCorrectionLevel: ecLevel,
  });
  expect(ref.modules.size).toBe(size);

  // De-interleave using RS parameters for M (used by roundtrip test)
  const ecBlocksM = [
    1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16,
    17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49,
  ];
  const ecPerBlockM = [
    10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26,
    26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28,
  ];
  expect(ecLevel).toBe('M');
  const blocks = ecBlocksM[version - 1];
  const ecPerBlock = ecPerBlockM[version - 1];
  const dataCodewords = totalCodewords - blocks * ecPerBlock;
  const g2 = totalCodewords % blocks;
  const g1 = blocks - g2;
  const shortLen = Math.floor(dataCodewords / blocks);
  const maxLen = g2 > 0 ? shortLen + 1 : shortLen;

  const blockData: Uint8Array[] = Array.from({ length: blocks }, (_, b) =>
    new Uint8Array((b < g1 ? shortLen : shortLen + 1) + ecPerBlock),
  );

  let idx = 0;
  for (let i = 0; i < maxLen; i++) {
    for (let b = 0; b < blocks; b++) {
      const dLen = b < g1 ? shortLen : shortLen + 1;
      if (i < dLen) blockData[b][i] = codewords[idx++];
    }
  }
  for (let i = 0; i < ecPerBlock; i++) {
    for (let b = 0; b < blocks; b++) {
      const dLen = b < g1 ? shortLen : shortLen + 1;
      blockData[b][dLen + i] = codewords[idx++];
    }
  }

  // Verify every Reed-Solomon block has zero syndrome at alpha^0 .. alpha^(ecPerBlock-1)
  for (let b = 0; b < blocks; b++) {
    for (let s = 0; s < ecPerBlock; s++) {
      expect(evalPoly(blockData[b], gfPowAlpha(s))).toBe(0);
    }
  }

  // Reassemble data stream and decode Byte mode UTF-8 payload
  const stream = new Uint8Array(dataCodewords);
  let pos = 0;
  for (let b = 0; b < blocks; b++) {
    const dLen = b < g1 ? shortLen : shortLen + 1;
    stream.set(blockData[b].subarray(0, dLen), pos);
    pos += dLen;
  }

  let bitCursor = 0;
  const readBits = (n: number) => {
    let val = 0;
    for (let i = 0; i < n; i++) {
      val = (val << 1) | ((stream[bitCursor >> 3] >>> (7 - (bitCursor & 7))) & 1);
      bitCursor++;
    }
    return val;
  };

  expect(readBits(4)).toBe(0b0100);
  const byteLen = readBits(version <= 9 ? 8 : 16);
  const decodedBytes = new Uint8Array(byteLen);
  for (let i = 0; i < byteLen; i++) decodedBytes[i] = readBits(8);
  return utf8Decoder.decode(decodedBytes);
}

describe('qr-svg ISO/IEC 18004 encoder', () => {
  it('matches qrcode byte-mode matrix bit-for-bit across ASCII, UTF-8 CJK, emoji, and proxy/subscription URIs', () => {
    const samples = [
      'a',
      'hello world',
      '0123456789',
      'UPPERCASE ALPHANUMERIC $%*+-./:',
      'https://sub.example.com/s/cf_tok_1234567890abcdef',
      'https://static.example.com/s/st_tok_1234567890/mobile-main.json',
      'sing-box://import-remote-profile?url=https%3A%2F%2Fsub.example.com%2Fs%2Fcf_tok_1234567890abcdef%3Fformat%3Dsingbox#My%20Mobile%20Sub',
      'clash://install-config?url=https%3A%2F%2Fsub.example.com%2Fs%2Fcf_tok_1234567890abcdef%3Fformat%3Dclash&name=My+Mobile+Sub',
      'shadowrocket://add/sub://aHR0cHM6Ly9zdWIuZXhhbXBsZS5jb20vcy9jZl90b2tfMTIzNDU2Nzg5MGFiY2RlZj9mb3JtYXQ9dXJp?remark=My+Mobile+Sub',
      '你好世界 RouteHelm 节点订阅 🚀🔐',
      '日本語テスト・한국어테스트・中文测试・Emoji🎉✨',
      'vless://550e8400-e29b-41d4-a716-446655440000@hk-edge-01.example.com:443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.cloudflare.com&fp=chrome&pbk=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789_-abcde&sid=0123456789abcdef&type=tcp#%E9%A6%99%E6%B8%AF-Reality-01',
      'ss://YWVzLTI1Ni1nY206c3VwZXItc2VjcmV0LXBhc3N3b3Jk@sg-node.example.com:8388?plugin=v2ray-plugin%3Bmode%3Dwebsocket%3Btls%3Bhost%3Dcdn.example.com#%E6%96%B0%E5%8A%A0%E5%9D%A1-SS',
      // Large multi-parameter vless URI (> 500 bytes, version 15+)
      'vless://550e8400-e29b-41d4-a716-446655440000@edge-node.example.com:443?' +
        Array.from({ length: 16 }, (_, i) => `param${i}=val_${'abcdef0123456789'.repeat(2)}`).join('&') +
        '#长节点备注名称测试',
      // Very large payload (~1500 bytes, version 31+)
      'ss://' + 'AbCdEf0123456789'.repeat(90) + '@node.example.com:443#超长节点',
    ];

    for (const sample of samples) {
      assertMatrixMatchesQrCodeByteMode(sample, 'M');
    }
  });

  it('matches qrcode default QRCode.create(text, { errorCorrectionLevel: "M" }) bit-for-bit on pure-byte strings and emits identical SVG', async () => {
    const pureByteSamples = [
      'hello world',
      '你好世界',
      'https://sub.example.com/s/cf-tok-abcdef',
      'vless://abcde-fghij@hk-edge.example.com:443?encryption=none&security=reality&sni=example.com&fp=chrome#hk-node',
      'ss://ywvzlti1ni1ny206c3vwzxits2vjcmv0@sg.example.com:8388#sg-node',
      'sing-box://import-remote-profile?url=https%3a%2f%2fsub.example.com%2fs%2ftok#mobile-sub',
    ];

    for (const sample of pureByteSamples) {
      assertMatrixMatchesQrCodeDefault(sample, 'M');

      const opts = {
        margin: 2,
        width: 168,
        errorCorrectionLevel: 'M' as const,
        color: { dark: '#111827', light: '#ffffff' },
      };
      const expectedSvg = await QRCode.toString(sample, { type: 'svg', ...opts });
      const actualSvg = renderQrSvg(sample, opts);
      expect(actualSvg).toBe(expectedSvg);
    }
  });

  it('matches qrcode bit-for-bit at every single version boundary from Version 1 to Version 40 (ECC M)', () => {
    // Byte-mode max byte capacities for ECC M across Versions 1..40 (ISO/IEC 18004 Table 7)
    const maxBytesM = [
      14, 26, 42, 62, 84, 106, 122, 152, 180, 213,
      251, 287, 331, 362, 412, 450, 504, 560, 624, 666,
      711, 779, 857, 911, 997, 1059, 1125, 1190, 1264, 1370,
      1452, 1538, 1628, 1722, 1809, 1911, 1989, 2099, 2213, 2331,
    ];

    // Use deterministic lowercase ASCII stream (pure byte mode, no numeric/alphanumeric runs)
    const makePayload = (len: number) => {
      const alphabet = 'abcdefghijklmnopqrstuvwxyz';
      let out = '';
      for (let i = 0; i < len; i++) {
        out += alphabet[(i * 7 + (i >> 3)) % alphabet.length];
      }
      return out;
    };

    for (let v = 1; v <= 40; v++) {
      const maxLen = maxBytesM[v - 1];
      const atMax = makePayload(maxLen);
      const encodedMax = encodeQrMatrix(atMax, 'M');
      expect(encodedMax.version).toBe(v);
      assertMatrixMatchesQrCodeByteMode(atMax, 'M');

      if (v < 40) {
        const overOne = makePayload(maxLen + 1);
        const encodedNext = encodeQrMatrix(overOne, 'M');
        expect(encodedNext.version).toBe(v + 1);
        assertMatrixMatchesQrCodeByteMode(overOne, 'M');
      }
    }
  });

  it('matches qrcode bit-for-bit across all 4 ECC levels (L, M, Q, H) including v1, v7, v10, v32, and v40', () => {
    const levels: QrErrorCorrectionLevel[] = ['L', 'M', 'Q', 'H'];
    const lengths = [1, 14, 100, 220, 600, 1273];

    for (const level of levels) {
      for (const len of lengths) {
        const text = 'x'.repeat(len);
        assertMatrixMatchesQrCodeByteMode(text, level);
      }
    }

    // Exact max capacities for v40 across all 4 levels
    assertMatrixMatchesQrCodeByteMode('a'.repeat(2953), 'L');
    assertMatrixMatchesQrCodeByteMode('a'.repeat(2331), 'M');
    assertMatrixMatchesQrCodeByteMode('a'.repeat(1663), 'Q');
    assertMatrixMatchesQrCodeByteMode('a'.repeat(1273), 'H');
  });

  it('emits valid SVG data URIs that independently decode (BCH, Golay, RS zero-syndrome, UTF-8 roundtrip)', async () => {
    const payloads = [
      'hello',
      'https://sub.example.com/s/cf_tok_1234567890abcdef',
      'sing-box://import-remote-profile?url=https%3A%2F%2Fsub.example.com%2Fs%2Ftok%3Fformat%3Dsingbox#%E6%B5%8B%E8%AF%95%E8%AE%A2%E9%98%85',
      'vless://550e8400-e29b-41d4-a716-446655440000@1.2.3.4:443?encryption=none&security=reality&pbk=abc123&sid=ff00#香港节点🚀',
      '长负载测试-'.repeat(120), // Version 32+ (exercises version info + v32 alignment + multi-block RS)
      'a'.repeat(2331), // Version 40 max M capacity
    ];

    for (const payload of payloads) {
      const dataUri = renderQrSvgDataUri(payload, {
        margin: 2,
        width: 164,
        errorCorrectionLevel: 'M',
        color: { dark: '#111827', light: '#ffffff' },
      });

      expect(dataUri.startsWith('data:image/svg+xml;charset=utf-8,')).toBe(true);
      const svg = decodeURIComponent(dataUri.slice('data:image/svg+xml;charset=utf-8,'.length));
      expect(svg).toContain('width="164" height="164"');
      expect(svg).toContain('fill="#ffffff"');
      expect(svg).toContain('stroke="#111827"');
      expect(svg).toContain('shape-rendering="crispEdges"');

      const { size, modules } = parseSvgToMatrix(svg, 2);
      const decoded = verifyAndDecodeByteQr(modules, size);
      expect(decoded).toBe(payload);
    }

    // Verify generateOfflineQrDataUri wrapper preserves format and edge behavior
    const flowUri = await generateOfflineQrDataUri('  https://example.com/sub  ');
    expect(flowUri.startsWith('data:image/svg+xml;charset=utf-8,')).toBe(true);
    const flowSvg = decodeURIComponent(flowUri.slice('data:image/svg+xml;charset=utf-8,'.length));
    expect(flowSvg).toContain('width="168" height="168"');
    const parsedFlow = parseSvgToMatrix(flowSvg, 2);
    expect(verifyAndDecodeByteQr(parsedFlow.modules, parsedFlow.size)).toBe(
      'https://example.com/sub',
    );
    expect(await generateOfflineQrDataUri('   ')).toBe('');
    expect(await generateOfflineQrDataUri('a'.repeat(3000))).toBe('');
  });

  it('rejects empty and over-capacity inputs cleanly', () => {
    expect(() => encodeQrMatrix('', 'M')).toThrow();
    expect(() => encodeQrMatrix('a'.repeat(2332), 'M')).toThrow();
    expect(() => encodeQrMatrix('a'.repeat(2954), 'L')).toThrow();
    expect(() => qrSvg.toSvg('')).toThrow();
  });

  it('validates SVG color and margin options against attribute injection', () => {
    // Valid color formats pass cleanly
    const rgbSvg = renderQrSvg('https://example.com', {
      margin: 2,
      width: 128,
      color: { dark: 'rgb(17, 24, 39)', light: 'transparent' },
    });
    expect(rgbSvg).toContain('stroke="rgb(17, 24, 39)"');
    expect(rgbSvg).not.toContain('fill="transparent"');

    const varSvg = renderQrSvg('https://example.com', {
      color: { dark: 'var(--rh-text-primary)', light: '#fff' },
    });
    expect(varSvg).toContain('stroke="var(--rh-text-primary)"');
    expect(varSvg).toContain('fill="#fff"');

    // Malicious SVG attribute breakout payloads MUST be rejected
    const hostileColors = [
      '#000000" onload="alert(1)',
      '#fff"/><script>alert(1)</script><path d="',
      'url(javascript:alert(1))',
      'red;fill:blue',
      'expression(alert(1))',
      '#12345',
    ];
    for (const bad of hostileColors) {
      expect(() => renderQrSvg('hello', { color: { dark: bad } }), `dark=${bad}`).toThrow(
        /Invalid QR SVG color/,
      );
      expect(() => renderQrSvg('hello', { color: { light: bad } }), `light=${bad}`).toThrow(
        /Invalid QR SVG color/,
      );
    }

    expect(() => renderQrSvg('hello', { margin: -1 })).toThrow(/Invalid QR SVG margin/);
    expect(() => renderQrSvg('hello', { margin: 1.5 })).toThrow(/Invalid QR SVG margin/);
  });
});
