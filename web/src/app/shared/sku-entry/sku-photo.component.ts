import { ChangeDetectionStrategy, Component, input, linkedSignal } from '@angular/core';

import { SkuEntry, savedAt } from '../../core/skus/skus.service';

/** The photo of a capture, or a notice when it cannot be shown. The parent sets its height (or max-height) and margins. */
@Component({
  selector: 'app-sku-photo',
  template: `
    @if (broken()) {
      <p class="no-photo">Foto no disponible</p>
    } @else {
      <img
        loading="lazy"
        [src]="entry().photo_url"
        [alt]="'Foto del SKU ' + entry().sku + ' del ' + when(entry())"
        (error)="broken.set(true)"
      />
    }
  `,
  styles: `
    :host {
      display: block;
    }
    img,
    .no-photo {
      width: 100%;
      height: 100%;
      max-height: inherit;
      margin: 0;
      border-radius: var(--radius);
      background: var(--color-surface-alt);
    }
    img {
      display: block;
      object-fit: contain;
    }
    .no-photo {
      display: grid;
      place-items: center;
      min-height: 5rem;
      color: var(--color-text-muted);
      text-align: center;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SkuPhotoComponent {
  readonly entry = input.required<SkuEntry>();

  protected readonly when = savedAt;
  /** Starts over with another photo. */
  protected readonly broken = linkedSignal({ source: () => this.entry().photo_url, computation: () => false });
}
