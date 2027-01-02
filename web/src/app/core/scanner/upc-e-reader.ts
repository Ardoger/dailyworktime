// Part of the chunk of zxing-reader.ts: do not import it from anywhere else.
import { BarcodeFormat, BitArray, NotFoundException, OneDReader, Result, ResultPoint } from '@zxing/library';

/** Widths, in modules, of the four runs (white first) of the digits 0 to 9 with odd parity; even parity mirrors them. */
const ODD = [
  [3, 2, 1, 1],
  [2, 2, 2, 1],
  [2, 1, 2, 2],
  [1, 4, 1, 1],
  [1, 1, 3, 2],
  [1, 2, 3, 1],
  [1, 1, 1, 4],
  [1, 3, 1, 2],
  [1, 2, 1, 3],
  [3, 1, 1, 2],
];
/** 0 to 9 with odd parity and then 0 to 9 with even parity. */
const DIGITS = [...ODD, ...ODD.map((widths) => [...widths].reverse())].map((widths) => Int32Array.from(widths));
/** For each check digit, which of the six digits are even (1, the first one on the left) in number system 0; system 1 inverts it. */
const PARITIES = [0b111000, 0b110100, 0b110010, 0b110001, 0b101100, 0b100110, 0b100011, 0b101010, 0b101001, 0b100101];
const START = Int32Array.from([1, 1, 1]);
const END = Int32Array.from([1, 1, 1, 1, 1, 1]);

const RUNS = START.length + 6 * 4 + END.length;
const MODULES = 3 + 6 * 7 + 6;
/** White modules asked on both sides. With 4 or fewer, the left half of an EAN-13 could pass for a UPC-E. */
const QUIET_MODULES = 6;

/** How far the widths may be from a pattern, on average and each one: the limits the library uses for its EAN digits. */
const MAX_VARIANCE = 0.48;
const MAX_RUN_VARIANCE = 0.7;
/** How far the size of a digit or guard may be from what the whole code says. */
const MAX_SIZE_ERROR = 0.3;

/** UPC-E, which the library's own reader (0.21.3) can never return: it loses the digits it decodes. */
export class UpcEReader extends OneDReader {
  override decodeRow(rowNumber: number, row: BitArray): Result {
    const runs = runsOf(row);
    for (let first = 1; first + RUNS < runs.length; first += 2) {
      const text = this.read(runs, first);
      if (text) {
        const points = [new ResultPoint(0, rowNumber), new ResultPoint(row.getSize() - 1, rowNumber)];
        return new Result(text, new Uint8Array(0), 0, points, BarcodeFormat.UPC_E);
      }
    }
    throw new NotFoundException();
  }

  /** The 8 digits of the code whose first bar is the run `first`; empty when there is none. */
  private read(runs: number[], first: number): string {
    const code = Int32Array.from(runs.slice(first, first + RUNS));
    const module = sum(code) / MODULES;
    if (Math.min(runs[first - 1], runs[first + RUNS]) < QUIET_MODULES * module) {
      return '';
    }
    if (this.variance(code.slice(0, 3), START, module) >= MAX_VARIANCE || this.variance(code.slice(-6), END, module) >= MAX_VARIANCE) {
      return '';
    }
    let body = '';
    let parity = 0;
    for (let i = 3; i < 27; i += 4) {
      const variances = DIGITS.map((widths) => this.variance(code.slice(i, i + 4), widths, module));
      const least = Math.min(...variances);
      if (least >= MAX_VARIANCE) {
        return '';
      }
      const best = variances.indexOf(least);
      body += best % 10;
      parity = parity * 2 + (best >= 10 ? 1 : 0);
    }
    for (const system of [0, 1]) {
      const check = PARITIES.indexOf(system === 0 ? parity : parity ^ 0b111111);
      if (check >= 0 && check === checkDigit(system + expand(body))) {
        return `${system}${body}${check}`;
      }
    }
    return '';
  }

  private variance(widths: Int32Array, pattern: Int32Array, module: number): number {
    const size = sum(pattern) * module;
    return Math.abs(sum(widths) - size) > MAX_SIZE_ERROR * size
      ? Infinity
      : OneDReader.patternMatchVariance(widths, pattern, MAX_RUN_VARIANCE);
  }
}

/** The widths of the runs of a row, white first (0 when it starts with black). */
function runsOf(row: BitArray): number[] {
  const runs = [0];
  let black = false;
  for (let x = 0; x < row.getSize(); x++) {
    if (row.get(x) !== black) {
      black = !black;
      runs.push(0);
    }
    runs[runs.length - 1]++;
  }
  return runs;
}

function sum(widths: Int32Array): number {
  return widths.reduce((total, w) => total + w, 0);
}

/** The ten digits that the six of a UPC-E stand for in its UPC-A. */
function expand(body: string): string {
  const last = body[5];
  switch (last) {
    case '0':
    case '1':
    case '2':
      return `${body.slice(0, 2)}${last}0000${body.slice(2, 5)}`;
    case '3':
      return `${body.slice(0, 3)}00000${body.slice(3, 5)}`;
    case '4':
      return `${body.slice(0, 4)}00000${body[4]}`;
    default:
      return `${body.slice(0, 5)}0000${last}`;
  }
}

/** The check digit of the first 11 digits of a UPC-A. */
function checkDigit(digits: string): number {
  const total = digits.split('').reduce((t, d, i) => t + Number(d) * (i % 2 === 0 ? 3 : 1), 0);
  return (10 - (total % 10)) % 10;
}
