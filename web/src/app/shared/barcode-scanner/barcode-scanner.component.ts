import {
  AfterViewInit,
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  inject,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { NavigationStart, Router } from '@angular/router';

import { BarcodeReaderService } from '../../core/scanner/barcode-reader.service';
import { isSku } from '../../core/skus/skus.service';

/** Pause between frames, so reading does not keep the phone's processor busy. */
const FRAME_GAP_MS = 120;

const MSG_INSECURE = 'La cámara solo funciona con una conexión segura (HTTPS).';
const MSG_UNSUPPORTED = 'Este navegador no permite usar la cámara.';
const MSG_DENIED = 'No hay permiso para usar la cámara. Actívalo en los ajustes del navegador para este sitio.';
const MSG_NO_CAMERA = 'No se encontró ninguna cámara en este dispositivo.';
const MSG_BUSY = 'No se pudo abrir la cámara. Cierra otras aplicaciones que la estén usando.';
const MSG_READER = 'No se pudo cargar el lector de códigos. Revisa tu conexión.';
const MSG_PAUSED = 'La cámara se detuvo al salir de la página.';
const MSG_NOT_SKU = 'Ese código no es un SKU: solo se aceptan de 1 a 32 dígitos. Prueba con otro.';

/**
 * Modal that reads the barcode of a SKU with the camera. It opens when it is created and ends with exactly one event:
 * `detected` or `closed`. The camera is off by the time either is emitted.
 */
@Component({
  selector: 'app-barcode-scanner',
  templateUrl: './barcode-scanner.component.html',
  styleUrl: './barcode-scanner.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { '(document:visibilitychange)': 'onVisibility()' },
})
export class BarcodeScannerComponent implements AfterViewInit {
  private readonly reader = inject(BarcodeReaderService);

  readonly detected = output<string>();
  readonly closed = output<void>();

  protected readonly live = signal(false);
  protected readonly notice = signal('');
  protected readonly error = signal('');

  private readonly dialog = viewChild<ElementRef<HTMLDialogElement>>('dialog');
  private readonly video = viewChild<ElementRef<HTMLVideoElement>>('video');
  private stream: MediaStream | null = null;
  /** Changes whenever the camera starts or stops: what was awaiting under another number must give up. */
  private session = 0;
  private done = false;

  constructor() {
    inject(Router)
      .events.pipe(takeUntilDestroyed())
      .subscribe((e) => {
        if (e instanceof NavigationStart) {
          this.finish();
        }
      });
    inject(DestroyRef).onDestroy(() => {
      this.done = true;
      this.stop();
    });
  }

  ngAfterViewInit(): void {
    // A native modal keeps the focus inside, closes with Escape and gives the focus back on close().
    this.dialog()?.nativeElement.showModal();
    void this.start();
  }

  protected async start(): Promise<void> {
    this.stop();
    const session = this.session;
    const video = this.video()?.nativeElement;
    this.error.set('');
    this.notice.set('');
    if (!video) {
      return;
    }
    if (!window.isSecureContext) {
      this.error.set(MSG_INSECURE);
      return;
    }
    if (!navigator.mediaDevices?.getUserMedia) {
      this.error.set(MSG_UNSUPPORTED);
      return;
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        audio: false,
        video: { facingMode: { ideal: 'environment' }, width: { ideal: 1280 }, height: { ideal: 720 } },
      });
      if (session !== this.session) {
        stopTracks(stream);
        return;
      }
      this.stream = stream;
      video.muted = true;
      video.srcObject = stream;
      await video.play();
    } catch (e: unknown) {
      this.fail(session, cameraMessage(e));
      return;
    }
    if (session !== this.session) {
      return;
    }
    this.live.set(true);
    try {
      await this.readUntilFound(session, video);
    } catch {
      this.fail(session, MSG_READER);
    }
  }

  private async readUntilFound(session: number, video: HTMLVideoElement): Promise<void> {
    const read = await this.reader.create();
    while (session === this.session) {
      const texts = await read(video);
      if (session !== this.session) {
        return;
      }
      const sku = texts.find(isSku);
      if (sku) {
        this.finish(sku);
        return;
      }
      if (texts.length > 0) {
        this.notice.set(MSG_NOT_SKU);
      }
      await new Promise((resolve) => setTimeout(resolve, FRAME_GAP_MS));
    }
  }

  protected onVisibility(): void {
    if (document.hidden && !this.done && !this.error()) {
      this.fail(this.session, MSG_PAUSED);
    }
  }

  /** Turns the camera off, closes the modal and says how it ended; only the first call counts. */
  protected finish(sku?: string): void {
    if (this.done) {
      return;
    }
    this.done = true;
    this.stop();
    this.dialog()?.nativeElement.close();
    if (sku) {
      this.detected.emit(sku);
    } else {
      this.closed.emit();
    }
  }

  private fail(session: number, message: string): void {
    if (session === this.session) {
      this.stop();
      this.notice.set('');
      this.error.set(message);
    }
  }

  private stop(): void {
    this.session++;
    this.live.set(false);
    if (this.stream) {
      stopTracks(this.stream);
      this.stream = null;
    }
    const video = this.video()?.nativeElement;
    if (video) {
      video.srcObject = null;
    }
  }
}

function stopTracks(stream: MediaStream): void {
  stream.getTracks().forEach((t) => t.stop());
}

function cameraMessage(e: unknown): string {
  switch (e instanceof DOMException ? e.name : '') {
    case 'NotAllowedError':
    case 'SecurityError':
      return MSG_DENIED;
    case 'NotFoundError':
    case 'OverconstrainedError':
      return MSG_NO_CAMERA;
    default:
      return MSG_BUSY;
  }
}
