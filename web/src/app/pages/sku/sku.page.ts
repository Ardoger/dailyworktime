import { DecimalPipe, NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, effect, inject, input, signal, untracked } from '@angular/core';
import { Router, RouterLink } from '@angular/router';

import { errorMessage, toApiError } from '../../core/api/api-error';
import { SkuEntry, SkusService, coppelUrl, isSku, keepDigits } from '../../core/skus/skus.service';
import { BarcodeScannerComponent } from '../../shared/barcode-scanner/barcode-scanner.component';

const MSG_INVALID = 'Escribe un SKU de 1 a 32 dígitos, solo números.';

/** What each age says: the chips never rely on the color alone. */
const AGE_TEXT: Readonly<Record<SkuEntry['age_status'], { price: string; date: string }>> = {
  today: { price: 'Precio de hoy', date: 'Hoy' },
  yesterday: { price: 'Precio de ayer', date: 'Ayer' },
  older: { price: 'Precio anterior', date: 'Antes de ayer' },
};

/** /sku: looks a product up by its SKU (?q=) and shows its latest capture, the previous ones and the way to add one. */
@Component({
  selector: 'app-sku-page',
  imports: [RouterLink, DecimalPipe, NgTemplateOutlet, BarcodeScannerComponent],
  templateUrl: './sku.page.html',
  styleUrl: './sku.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SkuPage {
  private readonly skus = inject(SkusService);
  private readonly router = inject(Router);

  /** The SKU on screen, bound by the router from ?q=. */
  readonly q = input<string>();

  protected readonly term = signal('');
  protected readonly scanning = signal(false);
  protected readonly loading = signal(false);
  protected readonly error = signal('');
  /** The SKU the server does not know. */
  protected readonly missing = signal('');
  protected readonly latest = signal<SkuEntry | null>(null);
  protected readonly historyCount = signal(0);
  /** The captures before the latest one; null until they are asked for. */
  protected readonly previous = signal<SkuEntry[] | null>(null);
  protected readonly loadingHistory = signal(false);
  protected readonly historyError = signal('');
  private readonly brokenPhotos = signal<ReadonlySet<number>>(new Set());

  protected readonly coppel = computed(() => coppelUrl(this.latest()?.sku ?? ''));
  /** True when the server holds more captures than it sent. */
  protected readonly truncated = computed(() => this.historyCount() > (this.previous()?.length ?? 0) + 1);

  private loadSeq = 0;

  constructor() {
    effect(() => {
      const sku = this.q() ?? '';
      untracked(() => {
        this.term.set(sku);
        void this.load(sku);
      });
    });
  }

  /** Keeps only the digits of what is typed or pasted. */
  protected onTerm(e: Event): void {
    this.term.set(keepDigits(e));
  }

  protected search(e: Event, field: HTMLInputElement): void {
    e.preventDefault();
    const sku = this.term();
    if (!isSku(sku)) {
      this.error.set(MSG_INVALID);
      return;
    }
    // Hides the on-screen keyboard, which would cover the result.
    field.blur();
    this.show(sku);
  }

  /** Searches what the camera read, without asking for anything else. */
  protected onScanned(sku: string): void {
    this.scanning.set(false);
    this.term.set(sku);
    this.show(sku);
  }

  private show(sku: string): void {
    if (sku === this.q()) {
      void this.load(sku);
    } else {
      void this.router.navigate(['/sku'], { queryParams: { q: sku } });
    }
  }

  protected age(e: SkuEntry): { price: string; date: string } {
    return AGE_TEXT[e.age_status] ?? AGE_TEXT.older;
  }

  /** "dd/mm/yyyy hh:mm" of the timestamp as the server wrote it (already in the business time zone). */
  protected when(e: SkuEntry): string {
    const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(e.created_at);
    return m ? `${m[3]}/${m[2]}/${m[1]} ${m[4]}:${m[5]}` : '';
  }

  protected photoBroken(e: SkuEntry): boolean {
    return this.brokenPhotos().has(e.id);
  }

  protected onPhotoError(e: SkuEntry): void {
    this.brokenPhotos.update((ids) => new Set(ids).add(e.id));
  }

  private async load(sku: string): Promise<void> {
    const seq = ++this.loadSeq;
    this.error.set('');
    this.missing.set('');
    this.latest.set(null);
    this.historyCount.set(0);
    this.previous.set(null);
    this.historyError.set('');
    this.loadingHistory.set(false);
    this.brokenPhotos.set(new Set());
    this.loading.set(false);
    if (sku === '') {
      return;
    }
    if (!isSku(sku)) {
      this.error.set(MSG_INVALID);
      return;
    }
    this.loading.set(true);
    try {
      const found = await this.skus.lookup(sku);
      if (seq === this.loadSeq) {
        this.latest.set(found.latest);
        this.historyCount.set(found.history_count);
      }
    } catch (e: unknown) {
      if (seq === this.loadSeq) {
        const err = toApiError(e);
        if (err.status === 404) {
          this.missing.set(sku);
        } else {
          this.error.set(err.message);
        }
      }
    } finally {
      if (seq === this.loadSeq) {
        this.loading.set(false);
      }
    }
  }

  /** Opens or closes the previous captures. */
  protected async toggleHistory(): Promise<void> {
    if (this.previous()) {
      this.previous.set(null);
      return;
    }
    const sku = this.latest()?.sku;
    if (!sku || this.loadingHistory()) {
      return;
    }
    const seq = this.loadSeq;
    this.loadingHistory.set(true);
    this.historyError.set('');
    try {
      const items = await this.skus.history(sku);
      if (seq === this.loadSeq) {
        // Someone may have saved a newer one since the lookup: the first is always the latest.
        this.latest.update((known) => items[0] ?? known);
        this.historyCount.update((n) => Math.max(n, items.length));
        this.previous.set(items.slice(1));
      }
    } catch (e: unknown) {
      if (seq === this.loadSeq) {
        this.historyError.set(errorMessage(e));
      }
    } finally {
      if (seq === this.loadSeq) {
        this.loadingHistory.set(false);
      }
    }
  }
}
