import { ChangeDetectionStrategy, Component, input } from '@angular/core';

import { BreadcrumbComponent } from '../breadcrumb/breadcrumb.component';

/** Optional title, the breadcrumb and a slot (`actions`) for page buttons. */
@Component({
  selector: 'app-page-heading',
  imports: [BreadcrumbComponent],
  template: `
    <div class="heading">
      <div class="heading-text">
        @if (title()) {
          <h1>{{ title() }}</h1>
        }
        <app-breadcrumb />
      </div>
      <div class="actions"><ng-content select="[actions]" /></div>
    </div>
  `,
  styles: `
    .heading {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      justify-content: space-between;
      gap: 0.75rem;
      margin-bottom: 1.25rem;
    }

    h1 {
      margin: 0 0 0.25rem;
      font-size: 1.6rem;
    }

    .actions {
      display: flex;
      gap: 0.5rem;
    }

    .actions:empty {
      display: none;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PageHeadingComponent {
  readonly title = input<string>('');
}
