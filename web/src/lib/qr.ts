// Minimal ISO/IEC 18004 QR Code generator (Byte mode, ECC Level M, Versions 1..10, up to 213 UTF-8 bytes).
// Zero external dependencies; outputs a boolean module matrix and crisp SVG markup.

// [totalCodewords, ecPerBlock, numBlocksGroup1, dataPerBlockGroup1, numBlocksGroup2, dataPerBlockGroup2]
const VERSION_M: ReadonlyArray<readonly [number, number, number, number, number, number]> = [
  [0, 0, 0, 0, 0, 0], // placeholder for 1-indexing
  [26, 10, 1, 16, 0, 0],     // V1  (21x21, cap 14B)
  [44, 16, 1, 28, 0, 0],     // V2  (25x25, cap 26B)
  [70, 26, 1, 44, 0, 0],     // V3  (29x29, cap 42B)
  [100, 18, 2, 32, 0, 0],    // V4  (33x33, cap 62B)
  [134, 24, 2, 43, 0, 0],    // V5  (37x37, cap 84B)
  [172, 16, 4, 27, 0, 0],    // V6  (41x41, cap 106B)
  [196, 18, 4, 31, 0, 0],    // V7  (45x45, cap 122B)
  [242, 22, 2, 38, 2, 39],   // V8  (49x49, cap 152B)
  [292, 22, 3, 36, 2, 37],   // V9  (53x53, cap 180B)
  [346, 26, 4, 43, 1, 44],   // V10 (57x57, cap 213B)
];

const ALIGN_POS: ReadonlyArray<readonly number[]> = [
  [], [], [6, 18], [6, 22], [6, 26], [6, 30], [6, 34], [6, 22, 38], [6, 24, 42], [6, 26, 46], [6, 28, 50],
];

// GF(256) with primitive polynomial 0x11d
const GF_EXP = new Uint8Array(512);
const GF_LOG = new Uint8Array(256);
{
  let x = 1;
  for (let i = 0; i < 255; i++) {
    GF_EXP[i] = x;
    GF_LOG[x] = i;
    x <<= 1;
    if (x & 0x100) x ^= 0x11d;
  }
  for (let i = 255; i < 512; i++) GF_EXP[i] = GF_EXP[i - 255];
}

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0;
  return GF_EXP[GF_LOG[a] + GF_LOG[b]];
}

function rsGeneratorPoly(degree: number): Uint8Array {
  let poly = new Uint8Array([1]);
  for (let i = 0; i < degree; i++) {
    const next = new Uint8Array(poly.length + 1);
    const factor = GF_EXP[i];
    for (let j = 0; j < poly.length; j++) {
      next[j] ^= poly[j];
      next[j + 1] ^= gfMul(poly[j], factor);
    }
    poly = next;
  }
  return poly;
}

function rsRemainder(data: Uint8Array, ecLen: number): Uint8Array {
  const gen = rsGeneratorPoly(ecLen);
  const res = new Uint8Array(ecLen);
  for (let i = 0; i < data.length; i++) {
    const factor = data[i] ^ res[0];
    res.copyWithin(0, 1);
    res[ecLen - 1] = 0;
    if (factor !== 0) {
      for (let j = 0; j < ecLen; j++) {
        res[j] ^= gfMul(gen[j + 1], factor);
      }
    }
  }
  return res;
}

function pushBits(buf: number[], val: number, len: number) {
  for (let i = len - 1; i >= 0; i--) buf.push((val >>> i) & 1);
}

function encodeVersionInfo(version: number): number {
  let rem = version << 12;
  for (let i = 5; i >= 0; i--) {
    if (rem & (1 << (i + 12))) rem ^= 0x1f25 << i;
  }
  return (version << 12) | rem;
}

function encodeFormatInfo(mask: number): number {
  // ECC level M = 00
  const data = (0b00 << 3) | mask;
  let rem = data << 10;
  for (let i = 4; i >= 0; i--) {
    if (rem & (1 << (i + 10))) rem ^= 0x537 << i;
  }
  return ((data << 10) | rem) ^ 0x5412;
}

function maskBit(mask: number, r: number, c: number): boolean {
  switch (mask) {
    case 0: return (r + c) % 2 === 0;
    case 1: return r % 2 === 0;
    case 2: return c % 3 === 0;
    case 3: return (r + c) % 3 === 0;
    case 4: return (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0;
    case 5: return ((r * c) % 2) + ((r * c) % 3) === 0;
    case 6: return (((r * c) % 2) + ((r * c) % 3)) % 2 === 0;
    default: return (((r + c) % 2) + ((r * c) % 3)) % 2 === 0;
  }
}

export interface QRMatrix {
  version: number;
  size: number;
  modules: Uint8Array; // 1 = dark, 0 = light, row-major (r * size + c)
}

export function generateQR(text: string): QRMatrix {
  const bytes = new TextEncoder().encode(text);
  let version = 0;
  for (let v = 1; v < VERSION_M.length; v++) {
    const [, , g1, d1, g2, d2] = VERSION_M[v];
    const dataCap = g1 * d1 + g2 * d2;
    const countBits = v <= 9 ? 8 : 16;
    const neededBits = 4 + countBits + bytes.length * 8;
    if (neededBits <= dataCap * 8) {
      version = v;
      break;
    }
  }
  if (version === 0) {
    throw new Error('QR payload too long (max 213 bytes)');
  }

  const [, ecLen, g1, d1, g2, d2] = VERSION_M[version];
  const dataCap = g1 * d1 + g2 * d2;
  const countBits = version <= 9 ? 8 : 16;

  // Build bit stream: Byte mode (0100) + length + payload + terminator + pad bytes
  const bits: number[] = [];
  pushBits(bits, 0b0100, 4);
  pushBits(bits, bytes.length, countBits);
  for (const b of bytes) pushBits(bits, b, 8);
  const term = Math.min(4, dataCap * 8 - bits.length);
  pushBits(bits, 0, term);
  while (bits.length % 8 !== 0) bits.push(0);

  const dataWords = new Uint8Array(dataCap);
  for (let i = 0; i < bits.length / 8; i++) {
    let v = 0;
    for (let j = 0; j < 8; j++) v = (v << 1) | bits[i * 8 + j];
    dataWords[i] = v;
  }
  const pads = [0xec, 0x11];
  for (let i = bits.length / 8, p = 0; i < dataCap; i++, p ^= 1) {
    dataWords[i] = pads[p];
  }

  // Split into blocks, compute Reed-Solomon EC, interleave
  const blocks: Uint8Array[] = [];
  const eccs: Uint8Array[] = [];
  let offset = 0;
  for (let i = 0; i < g1; i++) {
    const blk = dataWords.slice(offset, offset + d1);
    offset += d1;
    blocks.push(blk);
    eccs.push(rsRemainder(blk, ecLen));
  }
  for (let i = 0; i < g2; i++) {
    const blk = dataWords.slice(offset, offset + d2);
    offset += d2;
    blocks.push(blk);
    eccs.push(rsRemainder(blk, ecLen));
  }

  const codewords: number[] = [];
  const maxData = Math.max(d1, d2);
  for (let i = 0; i < maxData; i++) {
    for (const blk of blocks) if (i < blk.length) codewords.push(blk[i]);
  }
  for (let i = 0; i < ecLen; i++) {
    for (const ec of eccs) codewords.push(ec[i]);
  }

  // Initialize matrix & function pattern mask
  const size = version * 4 + 17;
  const modules = new Uint8Array(size * size);
  const isFunc = new Uint8Array(size * size);

  const setFunc = (r: number, c: number, dark: boolean) => {
    if (r < 0 || c < 0 || r >= size || c >= size) return;
    modules[r * size + c] = dark ? 1 : 0;
    isFunc[r * size + c] = 1;
  };

  const drawFinder = (r0: number, c0: number) => {
    for (let dr = -1; dr <= 7; dr++) {
      for (let dc = -1; dc <= 7; dc++) {
        const inside = dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6;
        const ring = dr === 0 || dr === 6 || dc === 0 || dc === 6;
        const core = dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4;
        setFunc(r0 + dr, c0 + dc, inside && (ring || core));
      }
    }
  };
  drawFinder(0, 0);
  drawFinder(0, size - 7);
  drawFinder(size - 7, 0);

  // Timing patterns
  for (let i = 8; i < size - 8; i++) {
    setFunc(6, i, i % 2 === 0);
    setFunc(i, 6, i % 2 === 0);
  }

  // Alignment patterns (skip only the 3 finder corners; do not skip timing-pattern intersections on V7+)
  const pos = ALIGN_POS[version];
  const lastPos = pos[pos.length - 1];
  for (const ar of pos) {
    for (const ac of pos) {
      if ((ar === 6 && ac === 6) || (ar === 6 && ac === lastPos) || (ar === lastPos && ac === 6)) continue;
      for (let dr = -2; dr <= 2; dr++) {
        for (let dc = -2; dc <= 2; dc++) {
          const d = Math.max(Math.abs(dr), Math.abs(dc));
          setFunc(ar + dr, ac + dc, d !== 1);
        }
      }
    }
  }

  // Reserve format info + dark module
  for (let i = 0; i <= 8; i++) {
    if (i !== 6) {
      setFunc(8, i, false);
      setFunc(i, 8, false);
    }
  }
  for (let i = 0; i < 8; i++) setFunc(8, size - 1 - i, false);
  for (let i = 0; i < 7; i++) setFunc(size - 1 - i, 8, false);
  setFunc(size - 8, 8, true);

  // Version info (V7+)
  if (version >= 7) {
    const vBits = encodeVersionInfo(version);
    for (let i = 0; i < 18; i++) {
      const dark = ((vBits >>> i) & 1) === 1;
      const a = size - 11 + (i % 3);
      const b = Math.floor(i / 3);
      setFunc(a, b, dark);
      setFunc(b, a, dark);
    }
  }

  // Place data bits in upward/downward zigzag
  let bitIdx = 0;
  const totalBits = codewords.length * 8;
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    const upward = ((right + 1) & 2) === 0;
    for (let vert = 0; vert < size; vert++) {
      const r = upward ? size - 1 - vert : vert;
      for (let j = 0; j < 2; j++) {
        const c = right - j;
        if (isFunc[r * size + c]) continue;
        let dark = false;
        if (bitIdx < totalBits) {
          dark = ((codewords[bitIdx >>> 3] >>> (7 - (bitIdx & 7))) & 1) === 1;
          bitIdx++;
        }
        modules[r * size + c] = dark ? 1 : 0;
      }
    }
  }

  // Pick mask with lowest penalty (evaluate masks 0..7)
  let bestMask = 0;
  let bestScore = Infinity;
  let bestModules = modules;
  for (let m = 0; m < 8; m++) {
    const cand = modules.slice();
    for (let r = 0; r < size; r++) {
      for (let c = 0; c < size; c++) {
        if (!isFunc[r * size + c] && maskBit(m, r, c)) {
          cand[r * size + c] ^= 1;
        }
      }
    }
    applyFormatBits(cand, size, m);
    const score = penaltyScore(cand, size);
    if (score < bestScore) {
      bestScore = score;
      bestMask = m;
      bestModules = cand;
    }
  }
  void bestMask;
  return { version, size, modules: bestModules };
}

function applyFormatBits(mods: Uint8Array, size: number, mask: number) {
  const fmt = encodeFormatInfo(mask);
  // ISO/IEC 18004 Fig. 25 — Copy 1 around top-left finder: bit 14 at (8,0) .. bit 0 at (0,8)
  for (let i = 0; i <= 5; i++) mods[8 * size + i] = (fmt >>> (14 - i)) & 1;
  mods[8 * size + 7] = (fmt >>> 8) & 1;
  mods[8 * size + 8] = (fmt >>> 7) & 1;
  mods[7 * size + 8] = (fmt >>> 6) & 1;
  for (let i = 0; i <= 5; i++) mods[(5 - i) * size + 8] = (fmt >>> (5 - i)) & 1;

  // Copy 2: bit 14 at (size-1,8) .. bit 8 at (size-7,8); bit 7 at (8,size-8) .. bit 0 at (8,size-1)
  for (let i = 0; i < 7; i++) mods[(size - 1 - i) * size + 8] = (fmt >>> (14 - i)) & 1;
  for (let i = 0; i < 8; i++) mods[8 * size + (size - 8 + i)] = (fmt >>> (7 - i)) & 1;
}

function penaltyScore(mods: Uint8Array, size: number): number {
  let score = 0;
  // Rule 1: adjacent modules in row/col of same color
  for (let r = 0; r < size; r++) {
    let runColor = mods[r * size];
    let runLen = 1;
    for (let c = 1; c < size; c++) {
      const v = mods[r * size + c];
      if (v === runColor) {
        runLen++;
        if (runLen === 5) score += 3;
        else if (runLen > 5) score += 1;
      } else {
        runColor = v;
        runLen = 1;
      }
    }
  }
  for (let c = 0; c < size; c++) {
    let runColor = mods[c];
    let runLen = 1;
    for (let r = 1; r < size; r++) {
      const v = mods[r * size + c];
      if (v === runColor) {
        runLen++;
        if (runLen === 5) score += 3;
        else if (runLen > 5) score += 1;
      } else {
        runColor = v;
        runLen = 1;
      }
    }
  }
  // Rule 2: 2x2 blocks
  for (let r = 0; r < size - 1; r++) {
    for (let c = 0; c < size - 1; c++) {
      const v = mods[r * size + c];
      if (v === mods[r * size + c + 1] && v === mods[(r + 1) * size + c] && v === mods[(r + 1) * size + c + 1]) {
        score += 3;
      }
    }
  }
  // Rule 4: balance of dark modules
  let dark = 0;
  for (let i = 0; i < mods.length; i++) dark += mods[i];
  const pct = (dark * 100) / mods.length;
  score += Math.floor(Math.abs(pct - 50) / 5) * 10;
  return score;
}

export function qrToSvgPath(qr: QRMatrix, quiet = 4): { viewBox: string; path: string } {
  const dim = qr.size + quiet * 2;
  const parts: string[] = [];
  for (let r = 0; r < qr.size; r++) {
    for (let c = 0; c < qr.size; c++) {
      if (qr.modules[r * qr.size + c]) {
        parts.push(`M${c + quiet},${r + quiet}h1v1h-1z`);
      }
    }
  }
  return { viewBox: `0 0 ${dim} ${dim}`, path: parts.join('') };
}

export function qrToSvgString(text: string, quiet = 4): string {
  const qr = generateQR(text);
  const { viewBox, path } = qrToSvgPath(qr, quiet);
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${viewBox}" shape-rendering="crispEdges"><rect width="100%" height="100%" fill="#ffffff"/><path d="${path}" fill="#000000"/></svg>`;
}
