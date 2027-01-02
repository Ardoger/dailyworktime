import { createZxingReader } from './zxing-reader';

const L = ['0001101', '0011001', '0010011', '0111101', '0100011', '0110001', '0101111', '0111011', '0110111', '0001011'];
const PARITY = ['LLLLLL', 'LLGLGG', 'LLGGLG', 'LLGGGL', 'LGLLGG', 'LGGLLG', 'LGGGLL', 'LGLGLG', 'LGLGGL', 'LGGLGL'];
const invert = (bits: string) => bits.replace(/./g, (b) => (b === '1' ? '0' : '1'));
const reverse = (bits: string) => bits.split('').reverse().join('');

/** The bars of an EAN-13 (a UPC-A is one that starts with 0), 1 for black. */
function ean13(digits: string): string {
  const d = digits.split('').map(Number);
  const left = d.slice(1, 7).map((n, i) => (PARITY[d[0]][i] === 'L' ? L[n] : reverse(invert(L[n]))));
  const right = d.slice(7).map((n) => invert(L[n]));
  return `101${left.join('')}01010${right.join('')}101`;
}

/** The bars of a Code 39 from its narrow (n) and wide (w) elements, bars and spaces in turn. */
function code39(text: string): string {
  const table: Record<string, string> = { '*': 'nwnnwnwnn', A: 'wnnnnwnnw', '1': 'wnnwnnnnw', '2': 'nnwwnnnnw' };
  const bars = (c: string) => table[c].split('').map((e, i) => (i % 2 ? '0' : '1').repeat(e === 'w' ? 3 : 1));
  return `*${text}*`
    .split('')
    .map((c) => bars(c).join(''))
    .join('0');
}

/** A canvas with the barcode, posing as the video that the reader draws. */
function frame(bits: string): HTMLVideoElement {
  const canvas = document.createElement('canvas');
  const unit = 4;
  canvas.width = (bits.length + 24) * unit;
  canvas.height = 240;
  const context = canvas.getContext('2d')!;
  context.fillStyle = '#fff';
  context.fillRect(0, 0, canvas.width, canvas.height);
  context.fillStyle = '#000';
  bits.split('').forEach((b, i) => {
    if (b === '1') {
      context.fillRect((i + 12) * unit, 20, unit, 200);
    }
  });
  return Object.assign(canvas, { videoWidth: canvas.width, videoHeight: canvas.height }) as unknown as HTMLVideoElement;
}

describe('createZxingReader', () => {
  it('reads EAN-13, UPC-A and Code 39 with the real library', async () => {
    const read = createZxingReader();
    expect(await read(frame(ean13('7501055300075')))).toEqual(['7501055300075']);
    expect(await read(frame(ean13('0036000291452')))).toEqual(['036000291452']);
    expect(await read(frame(code39('12')))).toEqual(['12']);
    expect(await read(frame(code39('A1')))).toEqual(['A1']);
  });

  it('gives nothing for a frame without a code or a video without size', async () => {
    const read = createZxingReader();
    expect(await read(frame(''))).toEqual([]);
    expect(await read({ videoWidth: 0, videoHeight: 0 } as HTMLVideoElement)).toEqual([]);
  });
});
