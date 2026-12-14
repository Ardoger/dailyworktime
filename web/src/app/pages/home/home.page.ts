import { ChangeDetectionStrategy, Component } from '@angular/core';

/** Empty start page: F1 fills it with the week summary. */
@Component({
  selector: 'app-home-page',
  template: `
    <section class="card">
      <div class="card-body">
        <h2>Horarios</h2>
        <p class="text-muted">Aún no hay nada que mostrar aquí.</p>
      </div>
    </section>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class HomePage {}
