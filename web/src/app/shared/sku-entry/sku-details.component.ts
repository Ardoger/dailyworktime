import { DecimalPipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';

import { SkuEntry, savedAt } from '../../core/skus/skus.service';

/** What each age says: the chips never rely on the color alone. */
const AGE_TEXT: Readonly<Record<SkuEntry['age_status'], { price: string; date: string }>> = {
  today: { price: 'Precio de hoy', date: 'Hoy' },
  yesterday: { price: 'Precio de ayer', date: 'Ayer' },
  older: { price: 'Precio anterior', date: 'Antes de ayer' },
};

/** The price and date chips of a capture, colored by its age, and who saved it. */
@Component({
  selector: 'app-sku-details',
  imports: [DecimalPipe],
  template: `
    <p class="chips">
      <span [class]="'chip age-' + entry().age_status" data-testid="price">
        {{ age().price }}: <strong>\${{ entry().price | number: '1.2-2' }}</strong>
      </span>
      <span [class]="'chip age-' + entry().age_status" data-testid="date">{{ age().date }}, {{ when(entry()) }}</span>
    </p>
    <p class="saved-by">Guardado por <strong>{{ entry().saved_by }}</strong></p>
  `,
  styleUrl: './sku-details.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SkuDetailsComponent {
  readonly entry = input.required<SkuEntry>();

  protected readonly when = savedAt;
  protected readonly age = computed(() => AGE_TEXT[this.entry().age_status] ?? AGE_TEXT.older);
}
