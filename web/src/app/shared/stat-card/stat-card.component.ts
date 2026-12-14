import { ChangeDetectionStrategy, Component, input } from '@angular/core';

export type StatTone = 'primary' | 'success' | 'warning' | 'danger' | 'neutral';

/** Statistics tile in the style of Vien's sortable-statistics-row: icon, big number and label. */
@Component({
  selector: 'app-stat-card',
  template: `
    <div class="stat" [class]="'tone-' + tone()">
      <span class="icon" aria-hidden="true"><i [class]="'simple-icon-' + icon()"></i></span>
      <span class="value">{{ value() }}</span>
      <span class="label">{{ label() }}</span>
    </div>
  `,
  styles: `
    :host {
      display: block;
    }
    .stat {
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 0.25rem;
      height: 100%;
      padding: 1.1rem 0.75rem;
      background: var(--color-surface);
      border-radius: var(--radius-card);
      box-shadow: var(--shadow-card);
      text-align: center;
    }
    .icon {
      font-size: 1.6rem;
      line-height: 1;
      color: var(--color-primary);
    }
    .tone-success .icon {
      color: var(--color-success);
    }
    .tone-warning .icon {
      color: var(--color-warning);
    }
    .tone-danger .icon {
      color: var(--color-danger);
    }
    .tone-neutral .icon {
      color: var(--color-text-muted);
    }
    .value {
      font-size: 1.75rem;
      font-weight: 600;
      line-height: 1.2;
      color: var(--color-text);
    }
    .label {
      font-size: 0.8rem;
      color: var(--color-text-muted);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class StatCardComponent {
  readonly label = input.required<string>();
  readonly value = input.required<number | string>();
  /** Name of a simple-line-icons glyph without the `simple-icon-` prefix. */
  readonly icon = input('layers');
  readonly tone = input<StatTone>('primary');
}
