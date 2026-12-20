// A small QR Code encoder (ISO/IEC 18004), written here so the shell needs no
// runtime dependency and no network to draw a pairing code. It covers what a
// pairing link needs: byte mode, error correction level M, versions 1 to 10
// (up to 213 bytes). Anything longer is refused rather than drawn wrong.

export interface QrCode {
  /** Modules per side, without the quiet zone. */
  size: number;
  version: number;
  /** `modules[y][x]` is true for a dark module. */
  modules: boolean[][];
}

/** Per version: error-correction codewords per block, then (block count, data codewords) pairs. */
const blockLayout: readonly (readonly number[])[] = [
  [],
  [10, 1, 16],
  [16, 1, 28],
  [26, 1, 44],
  [18, 2, 32],
  [24, 2, 43],
  [16, 4, 27],
  [18, 4, 31],
  [22, 2, 38, 2, 39],
  [22, 3, 36, 2, 37],
  [26, 4, 43, 1, 44],
];

/** Per version: the row and column coordinates of alignment pattern centres. */
const alignment: readonly (readonly number[])[] = [
  [],
  [],
  [6, 18],
  [6, 22],
  [6, 26],
  [6, 30],
  [6, 34],
  [6, 22, 38],
  [6, 24, 42],
  [6, 26, 46],
  [6, 28, 50],
];

export const maxQrVersion = blockLayout.length - 1;

/** Data codeword count of each block of a version, shortest blocks first. */
function dataBlocks(version: number): number[] {
  const layout = blockLayout[version];
  const sizes: number[] = [];
  for (let i = 1; i < layout.length; i += 2) for (let n = 0; n < layout[i]; n++) sizes.push(layout[i + 1]);
  return sizes;
}

/** How many bytes of text fit a version: its data codewords minus the mode and length header. */
export function qrCapacity(version: number): number {
  const codewords = dataBlocks(version).reduce((sum, n) => sum + n, 0);
  return Math.floor((codewords * 8 - 4 - (version < 10 ? 8 : 16)) / 8);
}

// --- Reed–Solomon over GF(2^8), reducing polynomial x^8 + x^4 + x^3 + x^2 + 1

function gfMul(x: number, y: number): number {
  let z = 0;
  for (let i = 7; i >= 0; i--) {
    z = (z << 1) ^ ((z >>> 7) * 0x11d);
    z ^= ((y >>> i) & 1) * x;
  }
  return z;
}

/** Coefficients of the generator polynomial, highest power first, without the leading 1. */
function rsGenerator(degree: number): number[] {
  const poly = new Array<number>(degree).fill(0);
  poly[degree - 1] = 1;
  let root = 1;
  for (let i = 0; i < degree; i++) {
    for (let j = 0; j < degree; j++) {
      poly[j] = gfMul(poly[j], root);
      if (j + 1 < degree) poly[j] ^= poly[j + 1];
    }
    root = gfMul(root, 2);
  }
  return poly;
}

function rsRemainder(data: readonly number[], generator: readonly number[]): number[] {
  const rem = new Array<number>(generator.length).fill(0);
  for (const byte of data) {
    const factor = byte ^ rem.shift()!;
    rem.push(0);
    for (let i = 0; i < rem.length; i++) rem[i] ^= gfMul(generator[i], factor);
  }
  return rem;
}

// --- Codewords

/** The data codewords: header, payload, terminator and padding. */
function dataCodewords(bytes: Uint8Array, version: number): number[] {
  const capacityBits = dataBlocks(version).reduce((sum, n) => sum + n, 0) * 8;
  const bits: number[] = [];
  const push = (value: number, length: number) => {
    for (let i = length - 1; i >= 0; i--) bits.push((value >>> i) & 1);
  };
  push(0b0100, 4); // byte mode
  push(bytes.length, version < 10 ? 8 : 16);
  for (const byte of bytes) push(byte, 8);
  push(0, Math.min(4, capacityBits - bits.length));
  push(0, (8 - (bits.length % 8)) % 8);
  for (let pad = 0xec; bits.length < capacityBits; pad ^= 0xec ^ 0x11) push(pad, 8);

  const out: number[] = [];
  for (let i = 0; i < bits.length; i += 8) {
    let byte = 0;
    for (let j = 0; j < 8; j++) byte = (byte << 1) | bits[i + j];
    out.push(byte);
  }
  return out;
}

/** Splits the data into blocks, adds error correction to each and interleaves them. */
function interleave(data: readonly number[], version: number): number[] {
  const generator = rsGenerator(blockLayout[version][0]);
  const blocks: number[][] = [];
  const checks: number[][] = [];
  let offset = 0;
  for (const size of dataBlocks(version)) {
    const block = data.slice(offset, offset + size);
    offset += size;
    blocks.push(block);
    checks.push(rsRemainder(block, generator));
  }
  const out: number[] = [];
  const longest = blocks[blocks.length - 1].length;
  for (let i = 0; i < longest; i++) for (const block of blocks) if (i < block.length) out.push(block[i]);
  for (let i = 0; i < generator.length; i++) for (const check of checks) out.push(check[i]);
  return out;
}

// --- Symbol

const maskRules: readonly ((x: number, y: number) => boolean)[] = [
  (x, y) => (x + y) % 2 === 0,
  (_, y) => y % 2 === 0,
  (x) => x % 3 === 0,
  (x, y) => (x + y) % 3 === 0,
  (x, y) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0,
  (x, y) => ((x * y) % 2) + ((x * y) % 3) === 0,
  (x, y) => (((x * y) % 2) + ((x * y) % 3)) % 2 === 0,
  (x, y) => (((x + y) % 2) + ((x * y) % 3)) % 2 === 0,
];

class QrSymbol {
  readonly size: number;
  readonly modules: boolean[][];
  /** Function patterns: never masked, never used for data. */
  private readonly fixed: boolean[][];
  private readonly version: number;

  constructor(version: number) {
    this.version = version;
    this.size = version * 4 + 17;
    this.modules = Array.from({ length: this.size }, () => new Array<boolean>(this.size).fill(false));
    this.fixed = Array.from({ length: this.size }, () => new Array<boolean>(this.size).fill(false));

    for (let i = 0; i < this.size; i++) {
      this.set(6, i, i % 2 === 0);
      this.set(i, 6, i % 2 === 0);
    }
    this.finder(3, 3);
    this.finder(this.size - 4, 3);
    this.finder(3, this.size - 4);
    const centres = alignment[version];
    const last = centres.length - 1;
    centres.forEach((cx, i) =>
      centres.forEach((cy, j) => {
        // The three corners that hold a finder pattern get no alignment pattern.
        if ((i === 0 && j === 0) || (i === 0 && j === last) || (i === last && j === 0)) return;
        for (let dy = -2; dy <= 2; dy++)
          for (let dx = -2; dx <= 2; dx++) this.set(cx + dx, cy + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1);
      }),
    );
    this.format(0); // reserves the format area; the real value follows the mask choice
    this.versionInfo();
  }

  private set(x: number, y: number, dark: boolean) {
    this.modules[y][x] = dark;
    this.fixed[y][x] = true;
  }

  /** A finder pattern with its light separator, centred on (cx, cy). */
  private finder(cx: number, cy: number) {
    for (let dy = -4; dy <= 4; dy++) {
      for (let dx = -4; dx <= 4; dx++) {
        const x = cx + dx;
        const y = cy + dy;
        if (x < 0 || y < 0 || x >= this.size || y >= this.size) continue;
        const ring = Math.max(Math.abs(dx), Math.abs(dy));
        this.set(x, y, ring !== 2 && ring !== 4);
      }
    }
  }

  /** Writes both copies of the 15-bit format word: level M (00) and the mask. */
  format(mask: number) {
    const data = mask; // level M contributes 00 in the two high bits
    let rem = data;
    for (let i = 0; i < 10; i++) rem = (rem << 1) ^ ((rem >>> 9) * 0x537);
    const word = ((data << 10) | rem) ^ 0x5412;
    const bit = (i: number) => ((word >>> i) & 1) === 1;

    for (let i = 0; i <= 5; i++) this.set(8, i, bit(i));
    this.set(8, 7, bit(6));
    this.set(8, 8, bit(7));
    this.set(7, 8, bit(8));
    for (let i = 9; i < 15; i++) this.set(14 - i, 8, bit(i));

    for (let i = 0; i < 8; i++) this.set(this.size - 1 - i, 8, bit(i));
    for (let i = 8; i < 15; i++) this.set(8, this.size - 15 + i, bit(i));
    this.set(8, this.size - 8, true); // the module that is always dark
  }

  /** Versions 7 and up carry their number twice, with 12 check bits. */
  private versionInfo() {
    if (this.version < 7) return;
    let rem = this.version;
    for (let i = 0; i < 12; i++) rem = (rem << 1) ^ ((rem >>> 11) * 0x1f25);
    const word = (this.version << 12) | rem;
    for (let i = 0; i < 18; i++) {
      const dark = ((word >>> i) & 1) === 1;
      const a = this.size - 11 + (i % 3);
      const b = Math.floor(i / 3);
      this.set(a, b, dark);
      this.set(b, a, dark);
    }
  }

  /** Lays the codewords out in the two-column zigzag, from the bottom right. */
  place(codewords: readonly number[]) {
    let i = 0;
    for (let right = this.size - 1; right >= 1; right -= 2) {
      if (right === 6) right = 5; // the vertical timing pattern takes a whole column
      for (let step = 0; step < this.size; step++) {
        for (let j = 0; j < 2; j++) {
          const x = right - j;
          const upward = ((right + 1) & 2) === 0;
          const y = upward ? this.size - 1 - step : step;
          if (this.fixed[y][x] || i >= codewords.length * 8) continue;
          this.modules[y][x] = ((codewords[i >>> 3] >>> (7 - (i & 7))) & 1) === 1;
          i++;
        }
      }
    }
  }

  /** Applying the same mask twice restores the symbol. */
  mask(index: number) {
    const rule = maskRules[index];
    for (let y = 0; y < this.size; y++)
      for (let x = 0; x < this.size; x++) if (!this.fixed[y][x] && rule(x, y)) this.modules[y][x] = !this.modules[y][x];
  }

  /** How hard the symbol is to read; the standard's four penalty rules. */
  penalty(): number {
    const { size, modules } = this;
    let score = 0;
    const line = (at: (i: number) => boolean) => {
      let run = 1;
      let text = at(0) ? '1' : '0';
      for (let i = 1; i < size; i++) {
        text += at(i) ? '1' : '0';
        if (at(i) === at(i - 1)) {
          run++;
          if (run === 5) score += 3;
          else if (run > 5) score++;
        } else run = 1;
      }
      // A finder-like 1:1:3:1:1 run with four light modules on either side.
      for (const pattern of ['10111010000', '00001011101'])
        for (let from = text.indexOf(pattern); from >= 0; from = text.indexOf(pattern, from + 1)) score += 40;
    };
    for (let i = 0; i < size; i++) {
      line((x) => modules[i][x]);
      line((y) => modules[y][i]);
    }
    let dark = 0;
    for (let y = 0; y < size; y++) {
      for (let x = 0; x < size; x++) {
        if (modules[y][x]) dark++;
        if (x + 1 < size && y + 1 < size) {
          const colour = modules[y][x];
          if (colour === modules[y][x + 1] && colour === modules[y + 1][x] && colour === modules[y + 1][x + 1]) score += 3;
        }
      }
    }
    const total = size * size;
    return score + (Math.ceil(Math.abs(dark * 20 - total * 10) / total) - 1) * 10;
  }
}

/**
 * Encodes text as a QR Code, or returns `undefined` when it does not fit
 * version 10. Text is stored as UTF-8 bytes.
 */
export function encodeQr(text: string): QrCode | undefined {
  const bytes = new TextEncoder().encode(text);
  let version = 1;
  while (version <= maxQrVersion && qrCapacity(version) < bytes.length) version++;
  if (version > maxQrVersion) return;

  const symbol = new QrSymbol(version);
  symbol.place(interleave(dataCodewords(bytes, version), version));

  let best = 0;
  let lowest = Infinity;
  for (let index = 0; index < maskRules.length; index++) {
    symbol.mask(index);
    symbol.format(index);
    const penalty = symbol.penalty();
    if (penalty < lowest) {
      lowest = penalty;
      best = index;
    }
    symbol.mask(index); // undo
  }
  symbol.mask(best);
  symbol.format(best);
  return { size: symbol.size, version, modules: symbol.modules };
}

/** The quiet zone a reader needs around the symbol, in modules. */
export const qrQuietZone = 4;

/**
 * An SVG path for the dark modules, one sub-path per horizontal run, inside a
 * viewBox of `size + 2 * quietZone` units. Whole-unit rectangles stay crisp at
 * any scale with `shape-rendering: crispEdges`.
 */
export function qrPath(qr: QrCode, quietZone = qrQuietZone): { d: string; box: number } {
  let d = '';
  qr.modules.forEach((row, y) => {
    for (let x = 0; x < qr.size; x++) {
      if (!row[x]) continue;
      let end = x;
      while (end + 1 < qr.size && row[end + 1]) end++;
      const width = end - x + 1;
      d += `M${x + quietZone} ${y + quietZone}h${width}v1h-${width}z`;
      x = end;
    }
  });
  return { d, box: qr.size + quietZone * 2 };
}
