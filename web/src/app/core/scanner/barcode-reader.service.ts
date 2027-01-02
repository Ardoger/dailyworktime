import { Injectable } from '@angular/core';

/** The texts of the barcodes in the current frame of a video; empty when there is none. */
export type ReadFrame = (video: HTMLVideoElement) => Promise<string[]>;

/** The only formats read, with the names of the Barcode Detection API. No QR nor any other 2D code. */
const FORMATS = ['ean_13', 'ean_8', 'upc_a', 'upc_e', 'code_128', 'code_39', 'itf'];

/** The Barcode Detection API, which TypeScript does not declare. */
interface NativeDetector {
  detect(source: HTMLVideoElement): Promise<{ rawValue: string; format: string }[]>;
}
interface NativeDetectorClass {
  new (options: { formats: string[] }): NativeDetector;
  getSupportedFormats(): Promise<string[]>;
}

/** Reads 1D barcodes with the browser's own detector or, without it (iPhone, Firefox), with a local library. */
@Injectable({ providedIn: 'root' })
export class BarcodeReaderService {
  async create(): Promise<ReadFrame> {
    const read = (await this.native()) ?? (await this.fallback());
    return async (video) => (video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA ? read(video) : []);
  }

  /** Downloads the library: only when it is needed, so it never weighs on the first load. */
  protected async fallback(): Promise<ReadFrame> {
    return (await import('./zxing-reader')).createZxingReader();
  }

  private async native(): Promise<ReadFrame | null> {
    const Detector = (globalThis as { BarcodeDetector?: NativeDetectorClass }).BarcodeDetector;
    if (!Detector) {
      return null;
    }
    let detector: NativeDetector;
    try {
      const supported = await Detector.getSupportedFormats();
      if (!FORMATS.every((f) => supported.includes(f))) {
        return null;
      }
      detector = new Detector({ formats: FORMATS });
    } catch {
      return null;
    }
    let fallback: ReadFrame | null = null;
    return async (video) => {
      if (!fallback) {
        try {
          return (await detector.detect(video)).map(textOf);
        } catch {
          // The service behind the API can be missing even when the API says otherwise.
          fallback = await this.fallback();
        }
      }
      return fallback(video);
    };
  }
}

/** Some systems report a UPC-A as an EAN-13 with a leading 0: the same product must give the same SKU on all of them. */
function textOf(code: { rawValue: string; format: string }): string {
  return code.format === 'ean_13' && /^0[0-9]{12}$/.test(code.rawValue) ? code.rawValue.slice(1) : code.rawValue;
}
