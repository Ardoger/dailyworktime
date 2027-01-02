import { BarcodeReaderService, ReadFrame } from './barcode-reader.service';

const FORMATS = ['ean_13', 'ean_8', 'upc_a', 'upc_e', 'code_128', 'code_39', 'itf'];

describe('BarcodeReaderService', () => {
  const original = Object.getOwnPropertyDescriptor(globalThis, 'BarcodeDetector');
  const video = { readyState: 4 } as HTMLVideoElement;
  let service: BarcodeReaderService;
  let fallback: jasmine.Spy<() => Promise<ReadFrame>>;
  let detect: jasmine.Spy;
  let options: unknown[];

  beforeEach(() => {
    service = new BarcodeReaderService();
    fallback = spyOn(service as unknown as { fallback: () => Promise<ReadFrame> }, 'fallback').and.resolveTo(() =>
      Promise.resolve(['local']),
    );
    detect = jasmine.createSpy('detect').and.resolveTo([]);
    options = [];
  });

  afterEach(() => {
    delete (globalThis as { BarcodeDetector?: unknown }).BarcodeDetector;
    if (original) {
      Object.defineProperty(globalThis, 'BarcodeDetector', original);
    }
  });

  function define(value: unknown): void {
    Object.defineProperty(globalThis, 'BarcodeDetector', { value, configurable: true, writable: true });
  }

  function install(supported: () => Promise<string[]>): void {
    define(
      class {
        static readonly getSupportedFormats = supported;
        readonly detect = detect;
        constructor(o: unknown) {
          options.push(o);
        }
      },
    );
  }

  it('uses the detector of the browser, only with the 1D formats, and does not load the library', async () => {
    install(() => Promise.resolve([...FORMATS, 'qr_code']));
    detect.and.resolveTo([{ rawValue: '12345678', format: 'code_128' }]);
    const read = await service.create();
    expect(await read(video)).toEqual(['12345678']);
    expect(options).toEqual([{ formats: FORMATS }]);
    expect(fallback).not.toHaveBeenCalled();
  });

  it('gives a UPC-A the same text whether the system calls it UPC-A or EAN-13', async () => {
    install(() => Promise.resolve(FORMATS));
    detect.and.resolveTo([
      { rawValue: '0036000291452', format: 'ean_13' },
      { rawValue: '036000291452', format: 'upc_a' },
      { rawValue: '7501055300075', format: 'ean_13' },
      { rawValue: '0036000291452', format: 'code_128' },
    ]);
    const read = await service.create();
    expect(await read(video)).toEqual(['036000291452', '036000291452', '7501055300075', '0036000291452']);
  });

  it('loads the library when the browser has no detector', async () => {
    define(undefined);
    expect(await (await service.create())(video)).toEqual(['local']);
  });

  it('loads the library when the detector lacks a format or cannot say which it has', async () => {
    install(() => Promise.resolve(FORMATS.filter((f) => f !== 'upc_a')));
    expect(await (await service.create())(video)).toEqual(['local']);
    install(() => Promise.reject(new Error('no service')));
    expect(await (await service.create())(video)).toEqual(['local']);
    expect(options).toEqual([]);
  });

  it('moves to the library, loaded once, when the detector fails while reading', async () => {
    install(() => Promise.resolve(FORMATS));
    detect.and.rejectWith(new DOMException('unavailable', 'NotSupportedError'));
    const read = await service.create();
    expect(fallback).not.toHaveBeenCalled();
    expect(await read(video)).toEqual(['local']);
    expect(await read(video)).toEqual(['local']);
    expect(detect).toHaveBeenCalledTimes(1);
    expect(fallback).toHaveBeenCalledTimes(1);
  });

  it('waits until the video has a frame', async () => {
    install(() => Promise.resolve(FORMATS));
    const read = await service.create();
    expect(await read({ readyState: 1 } as HTMLVideoElement)).toEqual([]);
    expect(detect).not.toHaveBeenCalled();
  });
});
