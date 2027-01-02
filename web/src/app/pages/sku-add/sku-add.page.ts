import { ChangeDetectionStrategy, Component, DestroyRef, computed, inject, input, linkedSignal, signal } from '@angular/core';
import { Router, RouterLink } from '@angular/router';

import { errorMessage } from '../../core/api/api-error';
import { SkusService, isSku, keepDigits } from '../../core/skus/skus.service';
import { BarcodeScannerComponent } from '../../shared/barcode-scanner/barcode-scanner.component';

const MAX_BYTES = 10 * 1024 * 1024;
const ACCEPTED = ['image/png', 'image/jpeg', 'image/webp'];
/** A comma is taken as the decimal point: it is what some phone keyboards offer. */
const PRICE = /^([0-9]{1,10})(?:[.,]([0-9]{1,2}))?$/;

/** /sku/agregar and /sku/agregar/:sku: saves a capture (price and photo) of a new SKU or of one that already has others. */
@Component({
  selector: 'app-sku-add-page',
  imports: [RouterLink, BarcodeScannerComponent],
  templateUrl: './sku-add.page.html',
  styleUrl: './sku-add.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SkuAddPage {
  private readonly skus = inject(SkusService);
  private readonly router = inject(Router);
  private destroyed = false;

  /** Bound by the router from the path; undefined when it has no SKU. */
  readonly sku = input<string>();

  /** False when the path brings something that is not a SKU. */
  protected readonly valid = computed(() => isSku(this.sku() || '0'));
  /** The SKU to save: starts as the one of the path and can be typed or scanned. */
  protected readonly code = linkedSignal(() => this.sku() ?? '');
  protected readonly scanning = signal(false);
  protected readonly price = signal('');
  protected readonly photo = signal<File | null>(null);
  /** The blob: URL of the chosen photo. */
  protected readonly preview = signal('');
  protected readonly saving = signal(false);
  protected readonly error = signal('');

  constructor() {
    inject(DestroyRef).onDestroy(() => {
      this.destroyed = true;
      URL.revokeObjectURL(this.preview());
    });
  }

  protected onCode(e: Event): void {
    this.code.set(keepDigits(e));
  }

  protected onScanned(sku: string): void {
    this.scanning.set(false);
    this.error.set('');
    this.code.set(sku);
  }

  protected onPrice(e: Event): void {
    this.price.set((e.target as HTMLInputElement).value);
  }

  /** Checks the photo in the browser (the server does it again) and shows it. */
  protected onPick(e: Event): void {
    const field = e.target as HTMLInputElement;
    const file = field.files?.[0];
    field.value = '';
    if (!file) {
      return;
    }
    // An empty type is not a rejection: some browsers/OS leave it empty and the server checks the content.
    if (file.type !== '' && !ACCEPTED.includes(file.type)) {
      this.error.set('La foto debe ser una imagen PNG, JPG o WebP.');
      return;
    }
    if (file.size > MAX_BYTES) {
      this.error.set('La foto supera el máximo de 10 MB.');
      return;
    }
    this.error.set('');
    URL.revokeObjectURL(this.preview());
    this.photo.set(file);
    this.preview.set(URL.createObjectURL(file));
  }

  protected async save(e: Event): Promise<void> {
    e.preventDefault();
    if (this.saving()) {
      return;
    }
    const sku = this.code();
    if (!isSku(sku)) {
      this.error.set('Escribe un SKU de 1 a 32 dígitos, solo números.');
      return;
    }
    const price = PRICE.exec(this.price().trim());
    if (!price) {
      this.error.set('Escribe un precio válido, sin separador de miles y con máximo 2 decimales. Ejemplo: 1299.50');
      return;
    }
    const photo = this.photo();
    if (!photo) {
      this.error.set('Toma o elige una foto del producto.');
      return;
    }
    this.saving.set(true);
    this.error.set('');
    try {
      await this.skus.create(sku, price[2] ? `${price[1]}.${price[2]}` : price[1], photo);
      if (!this.destroyed) {
        // Replaces the form, so going back does not offer to save it again.
        await this.router.navigate(['/sku'], { queryParams: { q: sku }, replaceUrl: true });
      }
    } catch (err: unknown) {
      this.error.set(errorMessage(err));
    } finally {
      this.saving.set(false);
    }
  }
}
