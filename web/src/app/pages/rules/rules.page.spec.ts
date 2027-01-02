import { ComponentFixture, TestBed } from '@angular/core/testing';

import { ApiError } from '../../core/api/api-error';
import { RulesService } from '../../core/rules/rules.service';
import { RulesPage } from './rules.page';

describe('RulesPage', () => {
  let fixture: ComponentFixture<RulesPage>;
  let el: HTMLElement;
  let service: jasmine.SpyObj<RulesService>;

  const state = {
    dayRules: [1, 2, 3, 4, 5, 6, 7].map((day) => ({ day, entry_normal: '09:00', entry_short_lunch: '10:30' })),
    settings: {
      timezone: 'America/Mexico_City',
      week_cutoff: '20:00',
      short_lunch_minutes: 30,
      tentative_lunch_minutes: 60,
      rest_limit: 2,
      am_from: 7,
      am_to: 11,
      include_inactive_zones: false,
      auto_publish: true,
    },
    mutators: [{ id: 1, code: 'descarga', name: 'Descarga', color_hex: '#FFA500', entry_offset_min: -30, active: true, sort_order: 1 }],
    statuses: [
      { id: 1, code: 'D', name: 'Descanso', counts_as_rest: true, has_lunch: false, active: true },
      { id: 2, code: 'V', name: 'Vacaciones', counts_as_rest: false, has_lunch: false, active: true },
      { id: 3, code: 'inc', name: 'Incapacidad', counts_as_rest: true, has_lunch: false, active: true },
    ],
    zones: [{ id: 1, name: 'Zona 1', sort_order: 0, rest_limit: null, active: true }],
  };

  async function settle(): Promise<void> {
    await fixture.whenStable();
    fixture.detectChanges();
  }

  function type(sel: string, value: string): void {
    const input = el.querySelector<HTMLInputElement>(sel)!;
    input.value = value;
    input.dispatchEvent(new Event('input'));
  }

  function button(text: string): HTMLButtonElement {
    return Array.from(el.querySelectorAll<HTMLButtonElement>('button')).find((b) => b.textContent?.includes(text))!;
  }

  beforeEach(async () => {
    service = jasmine.createSpyObj<RulesService>('RulesService', [
      'load',
      'saveDayRules',
      'saveSettings',
      'createMutator',
      'updateMutator',
      'deleteMutator',
      'createStatus',
      'updateStatus',
      'deleteStatus',
      'saveZoneLimit',
    ]);
    const s = service as unknown as Record<string, () => unknown>;
    s['dayRules'] = () => state.dayRules;
    s['settings'] = () => state.settings;
    s['mutators'] = () => state.mutators;
    s['statuses'] = () => state.statuses;
    s['zones'] = () => state.zones;
    service.load.and.resolveTo();
    service.saveDayRules.and.resolveTo();
    service.saveSettings.and.resolveTo();
    TestBed.configureTestingModule({ imports: [RulesPage], providers: [{ provide: RulesService, useValue: service }] });
    fixture = TestBed.createComponent(RulesPage);
    el = fixture.nativeElement;
    fixture.detectChanges();
    await settle();
  });

  it('loads and shows every section with the notice about published weeks', () => {
    expect(service.load).toHaveBeenCalled();
    const titles = Array.from(el.querySelectorAll('h2')).map((h) => h.textContent?.trim());
    expect(titles).toEqual([
      'Entradas por día',
      'Comida',
      'Mutadores',
      'Status de celda',
      'Límite de descansos',
      'Publicación',
      'Zona horaria y corte semanal',
    ]);
    expect(el.textContent).toContain('no altera las semanas ya publicadas');
    expect(el.querySelectorAll('[aria-labelledby="sec-days"] tbody tr').length).toBe(7);
    expect(el.querySelector<HTMLInputElement>('input[type="color"]')?.value).toBe('#ffa500');
    expect(el.querySelector<HTMLInputElement>('#short-lunch')?.value).toBe('30');
  });

  it('does not offer to delete D and V', () => {
    expect(el.querySelector('[aria-label="Borrar el status Descanso"]')).toBeNull();
    expect(el.querySelector('[aria-label="Borrar el status Vacaciones"]')).toBeNull();
    expect(el.querySelector('[aria-label="Borrar el status Incapacidad"]')).not.toBeNull();
  });

  it('edits the lunch section and saves only its settings', async () => {
    type('#short-lunch', '45');
    button('Guardar comida').click();
    await settle();
    expect(service.saveSettings).toHaveBeenCalledWith({
      short_lunch_minutes: 45,
      tentative_lunch_minutes: 60,
      am_from: 7,
      am_to: 11,
    });
    expect(el.textContent).toContain('Guardado.');
  });

  it('shows the 400 message of the server in Spanish', async () => {
    service.saveSettings.and.rejectWith(new ApiError(400, 'Error 400: la comida corta (minutos) debe estar entre 1 y 480'));
    type('#short-lunch', '900');
    button('Guardar comida').click();
    await settle();
    expect(el.querySelector('#sec-lunch')?.parentElement?.querySelector('[role="alert"]')?.textContent).toContain('debe estar entre 1 y 480');
    expect(el.textContent).not.toContain('Guardado.');
  });

  it('has the checkbox to publish inactive zones, with its help text, and saves it', async () => {
    const box = el.querySelector<HTMLInputElement>('#include-inactive-zones')!;
    expect(box.checked).toBeFalse();
    expect(el.textContent).toContain('Publicar también las zonas inactivas');
    expect(el.textContent).toContain(
      'Si está marcada, hay que asignar a todas las personas de la imagen, también las de zonas inactivas, y se publican todas.',
    );
    box.checked = true;
    box.dispatchEvent(new Event('change'));
    button('Guardar publicación').click();
    await settle();
    expect(service.saveSettings).toHaveBeenCalledWith({ include_inactive_zones: true, auto_publish: true });
  });

  it('has the auto-publish checkbox, on by default, with its help text, and saves it', async () => {
    const box = el.querySelector<HTMLInputElement>('#auto-publish')!;
    expect(box.checked).toBeTrue();
    expect(el.textContent).toContain('Publicar automáticamente si no hay pendientes');
    expect(el.textContent).toContain('Al terminar de leer la imagen se publica sola solo si se leyó completa, sin pendientes en rojo ni celdas de baja confianza.');
    box.checked = false;
    box.dispatchEvent(new Event('change'));
    button('Guardar publicación').click();
    await settle();
    expect(service.saveSettings).toHaveBeenCalledWith({ include_inactive_zones: false, auto_publish: false });
  });

  it('saves the entries of the week', async () => {
    type('input[aria-label="Entrada normal del Lunes"]', '08:30');
    button('Guardar entradas').click();
    await settle();
    const sent = service.saveDayRules.calls.mostRecent().args[0];
    expect(sent.length).toBe(7);
    expect(sent[0].entry_normal).toBe('08:30');
  });

  it('shows a load error with a retry', async () => {
    service.load.and.rejectWith(new ApiError(0, 'No se puede conectar con el servidor.'));
    await (fixture.componentInstance as unknown as { load(): Promise<void> }).load();
    await settle();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('No se puede conectar');
    expect(button('Reintentar')).toBeTruthy();
  });
});
