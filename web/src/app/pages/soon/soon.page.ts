import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';

const SECTIONS: Readonly<Record<string, string>> = {
  subir: 'Subir / Revisar',
  semanas: 'Semanas',
  colaboradores: 'Colaboradores',
  reglas: 'Reglas',
};

/** Placeholder of the future admin sections (bound from the :section route parameter). */
@Component({
  selector: 'app-soon-page',
  template: `
    <section class="card">
      <div class="card-body">
        <h2>{{ name() }}</h2>
        <p class="text-muted">Próximamente.</p>
      </div>
    </section>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SoonPage {
  readonly section = input('');
  protected readonly name = computed(() => SECTIONS[this.section()] ?? 'Sección');
}
