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

function ean8(digits: string): string {
  const d = digits.split('').map(Number);
  const left = d.slice(0, 4).map((n) => L[n]);
  const right = d.slice(4).map((n) => invert(L[n]));
  return `101${left.join('')}01010${right.join('')}101`;
}

/** The bars of the 8 digits of a UPC-E: the first and the last are only in the parity of the other six. */
function upcE(digits: string): string {
  const parities = ['GGGLLL', 'GGLGLL', 'GGLLGL', 'GGLLLG', 'GLGGLL', 'GLLGGL', 'GLLLGG', 'GLGLGL', 'GLGLLG', 'GLLGLG'];
  const odd = digits[0] === '0' ? 'L' : 'G';
  const parity = parities[Number(digits[7])];
  const six = digits
    .slice(1, 7)
    .split('')
    .map((c, i) => (parity[i] === odd ? L[Number(c)] : reverse(invert(L[Number(c)]))));
  return `101${six.join('')}010101`;
}

/** The bars given by the widths of their runs, black first. */
function runs(widths: string): string {
  return widths
    .split('')
    .map((w, i) => (i % 2 ? '0' : '1').repeat(Number(w)))
    .join('');
}

/** The bars of an ITF: each pair of digits goes in five bars and the five spaces between them. */
function itf(digits: string): string {
  const table = ['11331', '31113', '13113', '33111', '11313', '31311', '13311', '11133', '31131', '13131'];
  const pairs = (digits.match(/../g) ?? []).map(([a, b]) =>
    table[Number(a)]
      .split('')
      .map((w, i) => w + table[Number(b)][i])
      .join(''),
  );
  return runs(`1111${pairs.join('')}311`);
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

  it('reads EAN-8, Code 128 and ITF with the real library', async () => {
    const read = createZxingReader();
    expect(await read(frame(ean8('96385074')))).toEqual(['96385074']);
    // Start C, 51, 72, 62, check 74, stop.
    expect(await read(frame(runs('211232' + '213113' + '122411' + '431111' + '142211' + '2331112')))).toEqual(['517262']);
    expect(await read(frame(itf('517262')))).toEqual(['517262']);
    expect(await read(frame(itf('15012345678907')))).toEqual(['15012345678907']);
  });

  it('does not take a short ITF, which can be a piece of a longer one', async () => {
    expect(await createZxingReader()(frame(itf('1234')))).toEqual([]);
  });

  // One for each way of shortening a UPC-A (the seventh digit), and the number system 1.
  for (const code of [
    '01234505',
    '01234514',
    '04252614',
    '01234523',
    '01234531',
    '01234543',
    '01234558',
    '01234596',
    '11234502',
    '11234579',
  ]) {
    it(`reads the UPC-E ${code}, also upside down`, async () => {
      const read = createZxingReader();
      expect(await read(frame(upcE(code)))).toEqual([code]);
      expect(await read(frame(reverse(upcE(code))))).toEqual([code]);
    });
  }

  it('refuses a UPC-E with a wrong check digit, an impossible parity or no margin', async () => {
    const read = createZxingReader();
    expect(await read(frame(upcE('01234506')))).toEqual([]);
    expect(await read(frame(upcE('11234503')))).toEqual([]);
    const allOdd = '123450'.split('').map((c) => L[Number(c)]);
    expect(await read(frame(`101${allOdd.join('')}010101`))).toEqual([]);
    // The left half of an EAN-13 ends like a UPC-E, and up to 4 white modules can follow.
    expect(await read(frame(upcE('11234502') + '0000101'))).toEqual([]);
  });

  it('gives nothing for a frame without a code or a video without size', async () => {
    const read = createZxingReader();
    expect(await read(frame(''))).toEqual([]);
    expect(await read({ videoWidth: 0, videoHeight: 0 } as HTMLVideoElement)).toEqual([]);
  });
});
