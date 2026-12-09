/**
 * Compact ISO/IEC 18004 QR Code encoder (UTF-8 Byte mode, Versions 1–40,
 * ECC levels L/M/Q/H) with crisp SVG and data-URI output.
 */

export type QrErrorCorrectionLevel = 'L' | 'M' | 'Q' | 'H';

export interface QrMatrix {
  version: number;
  size: number;
  mask: number;
  errorCorrectionLevel: QrErrorCorrectionLevel;
  modules: Uint8Array;
}

export interface QrSvgOptions {
  margin?: number;
  width?: number;
  errorCorrectionLevel?: QrErrorCorrectionLevel;
  color?: {
    dark?: string;
    light?: string;
  };
}

const EC_LEVEL_INDEX: Record<QrErrorCorrectionLevel, number> = {
  L: 0,
  M: 1,
  Q: 2,
  H: 3,
};

// ISO/IEC 18004 Table 12 format-info 2-bit ECC indicators: L=01, M=00, Q=11, H=10
const EC_FORMAT_BITS = [1, 0, 3, 2] as const;

// Number of Reed-Solomon blocks per (version 1..40, level L/M/Q/H)
const EC_BLOCKS: readonly (readonly number[])[] = [
  // L
  [
    1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8,
    8, 9, 9, 10, 12, 12, 12, 13, 14, 15, 16, 17, 18, 19, 19, 20, 21, 22, 24, 25,
  ],
  // M
  [
    1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16,
    17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49,
  ],
  // Q
  [
    1, 1, 2, 2, 4, 4, 6, 6, 8, 8, 8, 10, 12, 16, 12, 17, 16, 18, 21, 20,
    23, 23, 25, 27, 29, 34, 34, 35, 38, 40, 43, 45, 48, 51, 53, 56, 59, 62, 65, 68,
  ],
  // H
  [
    1, 1, 2, 4, 4, 4, 5, 6, 8, 8, 11, 11, 16, 16, 18, 16, 19, 21, 25, 25,
    25, 34, 30, 32, 35, 37, 40, 42, 45, 48, 51, 54, 57, 60, 63, 66, 70, 74, 77, 81,
  ],
];

// Error-correction codewords per RS block per (version 1..40, level L/M/Q/H)
const EC_PER_BLOCK: readonly (readonly number[])[] = [
  // L
  [
    7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28,
    28, 28, 30, 30, 26, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30,
  ],
  // M
  [
    10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26,
    26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28,
  ],
  // Q
  [
    13, 22, 18, 26, 18, 24, 18, 22, 20, 24, 28, 26, 24, 20, 30, 24, 28, 28, 26, 30,
    28, 30, 30, 30, 30, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30,
  ],
  // H
  [
    17, 28, 22, 16, 22, 28, 26, 26, 24, 28, 24, 28, 22, 24, 24, 30, 28, 28, 26, 28,
    30, 24, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30,
  ],
];

const utf8Encoder = new TextEncoder();

function getTotalCodewords(version: number): number {
  const size = version * 4 + 17;
  let bits = size * size - 192 - 2 * (size - 16) - 31;
  if (version >= 2) {
    const n = Math.floor(version / 7) + 2;
    bits -= (n * n - 3) * 25 - (n - 2) * 10;
  }
  if (version >= 7) {
    bits -= 36;
  }
  return bits >> 3;
}

function getAlignmentCoords(version: number): number[] {
  if (version === 1) return [];
  const count = Math.floor(version / 7) + 2;
  const size = version * 4 + 17;
  const step = version === 32 ? 26 : Math.ceil((size - 13) / (2 * count - 2)) * 2;
  const coords = new Array<number>(count);
  coords[0] = 6;
  for (let i = count - 1, pos = size - 7; i >= 1; i--, pos -= step) {
    coords[i] = pos;
  }
  return coords;
}

function gfMul(a: number, b: number): number {
  let result = 0;
  for (let i = 0; i < 8; i++) {
    if (b & 1) result ^= a;
    a = (a << 1) ^ (a & 0x80 ? 0x11d : 0);
    b >>= 1;
  }
  return result;
}

function rsGeneratorPoly(degree: number): Uint8Array {
  const poly = new Uint8Array(degree + 1);
  poly[0] = 1;
  let root = 1;
  for (let i = 0; i < degree; i++) {
    for (let j = i + 1; j >= 1; j--) {
      poly[j] ^= gfMul(poly[j - 1], root);
    }
    root = gfMul(root, 2);
  }
  return poly;
}

function rsRemainder(data: Uint8Array, gen: Uint8Array): Uint8Array {
  const degree = gen.length - 1;
  const rem = new Uint8Array(degree);
  for (let i = 0; i < data.length; i++) {
    const factor = data[i] ^ rem[0];
    rem.copyWithin(0, 1);
    rem[degree - 1] = 0;
    if (factor !== 0) {
      for (let j = 0; j < degree; j++) {
        rem[j] ^= gfMul(gen[j + 1], factor);
      }
    }
  }
  return rem;
}

function getFormatBits(ecBit: number, mask: number): number {
  const data = (ecBit << 3) | mask;
  let rem = data << 10;
  for (let i = 4; i >= 0; i--) {
    if ((rem >>> (i + 10)) & 1) rem ^= 0x537 << i;
  }
  return ((data << 10) | rem) ^ 0x5412;
}

function getVersionBits(version: number): number {
  let rem = version << 12;
  for (let i = 5; i >= 0; i--) {
    if ((rem >>> (i + 12)) & 1) rem ^= 0x1f25 << i;
  }
  return (version << 12) | rem;
}

function isMasked(mask: number, r: number, c: number): boolean {
  switch (mask) {
    case 0:
      return ((r + c) & 1) === 0;
    case 1:
      return (r & 1) === 0;
    case 2:
      return c % 3 === 0;
    case 3:
      return (r + c) % 3 === 0;
    case 4:
      return (((r >> 1) + Math.floor(c / 3)) & 1) === 0;
    case 5:
      return ((r * c) % 2) + ((r * c) % 3) === 0;
    case 6:
      return ((((r * c) % 2) + ((r * c) % 3)) & 1) === 0;
    default:
      return ((((r + c) & 1) + ((r * c) % 3)) & 1) === 0;
  }
}

function evaluatePenalty(modules: Uint8Array, size: number): number {
  let penalty = 0;

  // N1 (adjacent runs >= 5) and N3 (1:1:3:1:1 finder-like patterns)
  for (let i = 0; i < size; i++) {
    let runRow = 0;
    let lastRow = -1;
    let bitsRow = 0;
    let runCol = 0;
    let lastCol = -1;
    let bitsCol = 0;

    for (let j = 0; j < size; j++) {
      const mRow = modules[i * size + j];
      if (mRow === lastRow) {
        runRow++;
      } else {
        if (runRow >= 5) penalty += runRow - 2;
        lastRow = mRow;
        runRow = 1;
      }
      bitsRow = ((bitsRow << 1) & 0x7ff) | mRow;
      if (j >= 10 && (bitsRow === 0x5d0 || bitsRow === 0x05d)) penalty += 40;

      const mCol = modules[j * size + i];
      if (mCol === lastCol) {
        runCol++;
      } else {
        if (runCol >= 5) penalty += runCol - 2;
        lastCol = mCol;
        runCol = 1;
      }
      bitsCol = ((bitsCol << 1) & 0x7ff) | mCol;
      if (j >= 10 && (bitsCol === 0x5d0 || bitsCol === 0x05d)) penalty += 40;
    }

    if (runRow >= 5) penalty += runRow - 2;
    if (runCol >= 5) penalty += runCol - 2;
  }

  // N2 (2x2 uniform blocks)
  for (let r = 0; r < size - 1; r++) {
    const row0 = r * size;
    const row1 = row0 + size;
    for (let c = 0; c < size - 1; c++) {
      const sum =
        modules[row0 + c] +
        modules[row0 + c + 1] +
        modules[row1 + c] +
        modules[row1 + c + 1];
      if (sum === 0 || sum === 4) penalty += 3;
    }
  }

  // N4 (dark/light balance)
  let darkCount = 0;
  const total = modules.length;
  for (let i = 0; i < total; i++) darkCount += modules[i];
  const k = Math.abs(Math.ceil(((darkCount * 100) / total) / 5) - 10);
  penalty += k * 10;

  return penalty;
}

export function encodeQrMatrix(
  text: string,
  errorCorrectionLevel: QrErrorCorrectionLevel = 'M',
): QrMatrix {
  if (!text) {
    throw new Error('No input text');
  }

  const ecIdx = EC_LEVEL_INDEX[errorCorrectionLevel];
  const bytes = utf8Encoder.encode(text);

  // Choose smallest version (1..40) that fits byte payload
  let version = 0;
  let totalCodewords = 0;
  let blocks = 0;
  let ecPerBlock = 0;
  let dataCodewords = 0;

  for (let v = 1; v <= 40; v++) {
    const tc = getTotalCodewords(v);
    const b = EC_BLOCKS[ecIdx][v - 1];
    const ec = EC_PER_BLOCK[ecIdx][v - 1];
    const dc = tc - b * ec;
    const headerBits = 4 + (v <= 9 ? 8 : 16);
    if (bytes.length <= ((dc * 8 - headerBits) >> 3)) {
      version = v;
      totalCodewords = tc;
      blocks = b;
      ecPerBlock = ec;
      dataCodewords = dc;
      break;
    }
  }

  if (version === 0) {
    throw new Error('The amount of data is too big to be stored in a QR Code');
  }

  // Pack Byte mode segment + terminator + pad codewords (0xEC / 0x11)
  const dataBuf = new Uint8Array(dataCodewords);
  let bitPos = 0;
  const putBits = (val: number, len: number) => {
    for (let i = len - 1; i >= 0; i--) {
      if ((val >>> i) & 1) {
        dataBuf[bitPos >> 3] |= 0x80 >>> (bitPos & 7);
      }
      bitPos++;
    }
  };

  putBits(0b0100, 4);
  putBits(bytes.length, version <= 9 ? 8 : 16);
  for (let i = 0; i < bytes.length; i++) putBits(bytes[i], 8);
  bitPos = Math.min(bitPos + 4, dataCodewords * 8);
  for (let p = (bitPos + 7) >> 3, pad = 0; p < dataCodewords; p++, pad++) {
    dataBuf[p] = pad & 1 ? 0x11 : 0xec;
  }

  // Reed-Solomon encoding + block interleaving
  const group2Blocks = totalCodewords % blocks;
  const group1Blocks = blocks - group2Blocks;
  const shortDataLen = Math.floor(dataCodewords / blocks);
  const maxDataLen = group2Blocks > 0 ? shortDataLen + 1 : shortDataLen;
  const gen = rsGeneratorPoly(ecPerBlock);

  const dcBlocks: Uint8Array[] = new Array(blocks);
  const ecBlocks: Uint8Array[] = new Array(blocks);
  let offset = 0;
  for (let b = 0; b < blocks; b++) {
    const len = b < group1Blocks ? shortDataLen : shortDataLen + 1;
    const slice = dataBuf.subarray(offset, offset + len);
    dcBlocks[b] = slice;
    ecBlocks[b] = rsRemainder(slice, gen);
    offset += len;
  }

  const codewords = new Uint8Array(totalCodewords);
  let cwIdx = 0;
  for (let i = 0; i < maxDataLen; i++) {
    for (let b = 0; b < blocks; b++) {
      if (i < dcBlocks[b].length) codewords[cwIdx++] = dcBlocks[b][i];
    }
  }
  for (let i = 0; i < ecPerBlock; i++) {
    for (let b = 0; b < blocks; b++) {
      codewords[cwIdx++] = ecBlocks[b][i];
    }
  }

  // Build function modules
  const size = version * 4 + 17;
  const modules = new Uint8Array(size * size);
  const reserved = new Uint8Array(size * size);

  const setFn = (r: number, c: number, dark: boolean) => {
    const idx = r * size + c;
    modules[idx] = dark ? 1 : 0;
    reserved[idx] = 1;
  };

  // Finder patterns + separators
  const finderOrigins = [
    [0, 0],
    [0, size - 7],
    [size - 7, 0],
  ] as const;
  for (const [fr, fc] of finderOrigins) {
    for (let dr = -1; dr <= 7; dr++) {
      const r = fr + dr;
      if (r < 0 || r >= size) continue;
      for (let dc = -1; dc <= 7; dc++) {
        const c = fc + dc;
        if (c < 0 || c >= size) continue;
        const dark =
          (dr >= 0 && dr <= 6 && (dc === 0 || dc === 6)) ||
          (dc >= 0 && dc <= 6 && (dr === 0 || dr === 6)) ||
          (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4);
        setFn(r, c, dark);
      }
    }
  }

  // Timing patterns
  for (let i = 8; i < size - 8; i++) {
    const dark = (i & 1) === 0;
    setFn(i, 6, dark);
    setFn(6, i, dark);
  }

  // Alignment patterns
  const align = getAlignmentCoords(version);
  for (let i = 0; i < align.length; i++) {
    for (let j = 0; j < align.length; j++) {
      if (
        (i === 0 && j === 0) ||
        (i === 0 && j === align.length - 1) ||
        (i === align.length - 1 && j === 0)
      ) {
        continue;
      }
      const ar = align[i];
      const ac = align[j];
      for (let dr = -2; dr <= 2; dr++) {
        for (let dc = -2; dc <= 2; dc++) {
          setFn(ar + dr, ac + dc, Math.max(Math.abs(dr), Math.abs(dc)) !== 1);
        }
      }
    }
  }

  // Format information writer (also reserves cells)
  const ecBit = EC_FORMAT_BITS[ecIdx];
  const writeFormatInfo = (mask: number) => {
    const bits = getFormatBits(ecBit, mask);
    for (let i = 0; i < 15; i++) {
      const dark = ((bits >>> i) & 1) === 1;
      const vr = i < 6 ? i : i < 8 ? i + 1 : size - 15 + i;
      setFn(vr, 8, dark);
      const hc = i < 8 ? size - 1 - i : i === 8 ? 7 : 14 - i;
      setFn(8, hc, dark);
    }
    setFn(size - 8, 8, true);
  };

  writeFormatInfo(0);

  // Version information (versions 7..40)
  if (version >= 7) {
    const vBits = getVersionBits(version);
    for (let i = 0; i < 18; i++) {
      const r = Math.floor(i / 3);
      const c = (i % 3) + size - 11;
      const dark = ((vBits >>> i) & 1) === 1;
      setFn(r, c, dark);
      setFn(c, r, dark);
    }
  }

  // Place interleaved codewords (zig-zag upward/downward, skipping col 6)
  let dir = -1;
  let row = size - 1;
  let byteIdx = 0;
  let bitIdx = 7;

  for (let col = size - 1; col > 0; col -= 2) {
    if (col === 6) col--;
    while (true) {
      for (let c = 0; c < 2; c++) {
        const idx = row * size + (col - c);
        if (!reserved[idx]) {
          if (byteIdx < codewords.length) {
            modules[idx] = (codewords[byteIdx] >>> bitIdx) & 1;
          }
          bitIdx--;
          if (bitIdx < 0) {
            bitIdx = 7;
            byteIdx++;
          }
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

  // Evaluate all 8 masks and apply the lowest-penalty mask
  const applyMask = (mask: number) => {
    for (let r = 0; r < size; r++) {
      const rowOffset = r * size;
      for (let c = 0; c < size; c++) {
        const idx = rowOffset + c;
        if (!reserved[idx] && isMasked(mask, r, c)) {
          modules[idx] ^= 1;
        }
      }
    }
  };

  let bestMask = 0;
  let bestPenalty = Infinity;
  for (let mask = 0; mask < 8; mask++) {
    writeFormatInfo(mask);
    applyMask(mask);
    const penalty = evaluatePenalty(modules, size);
    applyMask(mask);
    if (penalty < bestPenalty) {
      bestPenalty = penalty;
      bestMask = mask;
    }
  }

  applyMask(bestMask);
  writeFormatInfo(bestMask);

  return {
    version,
    size,
    mask: bestMask,
    errorCorrectionLevel,
    modules,
  };
}

function modulesToSvgPath(modules: Uint8Array, size: number, margin: number): string {
  let path = '';
  for (let r = 0; r < size; r++) {
    const rowOffset = r * size;
    let firstRun = true;
    let prevEnd = 0;
    let c = 0;
    while (c < size) {
      if (!modules[rowOffset + c]) {
        c++;
        continue;
      }
      const start = c;
      while (c < size && modules[rowOffset + c]) c++;
      const len = c - start;
      if (firstRun) {
        path += `M${start + margin} ${r + margin + 0.5}h${len}`;
        firstRun = false;
      } else {
        path += `m${start - prevEnd} 0h${len}`;
      }
      prevEnd = c;
    }
  }
  return path;
}

const SAFE_QR_SVG_COLOR_RE =
  /^(?:transparent|none|currentColor|#[0-9a-fA-F]{3,4}|#[0-9a-fA-F]{6}|#[0-9a-fA-F]{8}|[a-zA-Z]{3,20}|(?:rgba?|hsla?)\(\s*[0-9.,%/\s+-]+\s*\)|var\(--[a-zA-Z0-9_-]+\))$/;

function validateQrSvgColor(
  raw: string | undefined,
  fallback: string,
  allowEmpty = false,
): string {
  if (raw === undefined) return fallback;
  const trimmed = raw.trim();
  if (trimmed === '') {
    return allowEmpty ? '' : fallback;
  }
  if (!SAFE_QR_SVG_COLOR_RE.test(trimmed)) {
    throw new Error(`Invalid QR SVG color value: ${trimmed}`);
  }
  return trimmed;
}

export function renderQrSvg(text: string, options: QrSvgOptions = {}): string {
  const ecLevel = options.errorCorrectionLevel ?? 'M';
  const margin = options.margin ?? 4;
  if (!Number.isFinite(margin) || margin < 0 || !Number.isInteger(margin)) {
    throw new Error(`Invalid QR SVG margin: ${String(margin)}`);
  }
  const dark = validateQrSvgColor(options.color?.dark, '#000000', false);
  const light = validateQrSvgColor(options.color?.light, '#ffffff', true);

  const { modules, size } = encodeQrMatrix(text, ecLevel);
  const total = size + margin * 2;
  const widthAttr =
    options.width !== undefined && Number.isFinite(options.width) && options.width > 0
      ? `width="${Number(options.width)}" height="${Number(options.width)}" `
      : '';
  const bg =
    light && light !== 'transparent' && light !== 'none'
      ? `<path fill="${light}" d="M0 0h${total}v${total}H0z"/>`
      : '';
  const fg = `<path stroke="${dark}" d="${modulesToSvgPath(modules, size, margin)}"/>`;

  return `<svg xmlns="http://www.w3.org/2000/svg" ${widthAttr}viewBox="0 0 ${total} ${total}" shape-rendering="crispEdges">${bg}${fg}</svg>\n`;
}

export function renderQrSvgDataUri(text: string, options: QrSvgOptions = {}): string {
  const svg = qrSvg.toSvg(text, options);
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}

export const qrSvg = {
  encode: encodeQrMatrix,
  toSvg: renderQrSvg,
  toDataUri: renderQrSvgDataUri,
};
