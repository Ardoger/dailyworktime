// Loaded with import() by BarcodeReaderService: do not import it statically.
import {
  BarcodeFormat,
  BinaryBitmap,
  DecodeHintType,
  GlobalHistogramBinarizer,
  MultiFormatOneDReader,
  RGBLuminanceSource,
} from '@zxing/library';

import type { ReadFrame } from './barcode-reader.service';
import { UpcEReader } from './upc-e-reader';

/** All the formats but UPC-E, whose reader in the library does not work: UpcEReader takes its place. */
const HINTS = new Map<DecodeHintType, unknown>([
  [
    DecodeHintType.POSSIBLE_FORMATS,
    [
      BarcodeFormat.EAN_13,
      BarcodeFormat.EAN_8,
      BarcodeFormat.UPC_A,
      BarcodeFormat.CODE_128,
      BarcodeFormat.CODE_39,
      BarcodeFormat.ITF,
    ],
  ],
]);

/** A reader in plain JavaScript (no WebAssembly nor eval) that only tries the formats of HINTS and UPC-E. */
export function createZxingReader(): ReadFrame {
  const readers = [new MultiFormatOneDReader(HINTS), new UpcEReader()];
  const canvas = document.createElement('canvas');
  const context = canvas.getContext('2d', { willReadFrequently: true });
  if (!context) {
    throw new Error('canvas 2d context unavailable');
  }
  return async (video) => {
    const width = video.videoWidth;
    const height = video.videoHeight;
    if (!width || !height) {
      return [];
    }
    if (canvas.width !== width || canvas.height !== height) {
      canvas.width = width;
      canvas.height = height;
    }
    context.drawImage(video, 0, 0, width, height);
    const source = new RGBLuminanceSource(luminances(context.getImageData(0, 0, width, height).data), width, height);
    const bitmap = new BinaryBitmap(new GlobalHistogramBinarizer(source));
    for (const reader of readers) {
      try {
        return [reader.decode(bitmap, HINTS).getText()];
      } catch {
        // The library throws on every frame without a readable code.
      }
    }
    return [];
  };
}

function luminances(rgba: Uint8ClampedArray): Uint8ClampedArray {
  const gray = new Uint8ClampedArray(rgba.length / 4);
  for (let i = 0, p = 0; i < gray.length; i++, p += 4) {
    gray[i] = (rgba[p] + 2 * rgba[p + 1] + rgba[p + 2]) / 4;
  }
  return gray;
}
