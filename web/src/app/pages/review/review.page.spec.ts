import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { CatalogService } from '../../core/catalog/catalog.service';
import { UploadDetail, UploadsService } from '../../core/uploads/uploads.service';
import { ReviewPage } from './review.page';

const HOSTILE = '<img src="x" onerror="alert(1)">Ana';

function detail(over: Partial<UploadDetail> = {}): UploadDetail {
  const cell = (day: number, text: string, confidence: number | null) => ({
    day,
    raw_text: text,
    mutator: '',
    confidence,
    corrected_by_admin: false,
    kind: 'work',
    lunch_text: '',
    note: '',
    parse_error: '',
    warnings: [] as string[],
  });
  return {
    id: 7,
    uploaded_at: '2026-12-13T17:00:00Z',
    content_type: 'image/png',
    size_bytes: 10,
    week_start: '2026-12-07',
    week_end: '2026-12-13',
    status: 'review',
    error: '',
    warnings: ['Las filas no cuadran'],
    problems: [],
    conflicts: [
      { zone_name: 'Zona 1', day: 2, kind: 'rest_limit', label: 'Exceso de descansos', possible: true, detail: 'Dos descansos', employees: ['Ana'] },
    ],
    rows: [
      { row: 0, kind: 'zone', raw_name: 'Zona 1', zone_name: 'Zona 1', zone_id: 1, employee_id: null, proposal: '', warnings: [], cells: [] },
      {
        row: 1,
        kind: 'employee',
        raw_name: HOSTILE,
        zone_name: 'Zona 1',
        zone_id: 1,
        employee_id: null,
        proposal: 'new_employee',
        warnings: [],
        cells: [cell(1, '9:00 / 2:00', 0.3), cell(2, 'D', 0.9)],
      },
    ],
    ...over,
  };
}

describe('ReviewPage', () => {
  let fixture: ComponentFixture<ReviewPage>;
  let el: HTMLElement;
  let uploads: jasmine.SpyObj<UploadsService>;

  async function settle(): Promise<void> {
    // A macrotask runs after every pending microtask, however many awaits the page chains.
    await new Promise<void>((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  }

  function button(text: string, root: ParentNode = el): HTMLButtonElement {
    return Array.from(root.querySelectorAll<HTMLButtonElement>('button')).find((b) => b.textContent?.trim().includes(text))!;
  }

  beforeEach(async () => {
    uploads = jasmine.createSpyObj<UploadsService>('UploadsService', [
      'get',
      'saveCells',
      'saveRows',
      'saveWeek',
      'publish',
      'imageUrl',
    ]);
    uploads.get.and.resolveTo(detail());
    uploads.imageUrl.and.returnValue('/api/admin/uploads/7/image');
    const catalog = {
      zones: signal([{ id: 1, name: 'Zona 1', sort_order: 0, rest_limit: null, active: true }]),
      employees: signal([]),
      mutators: signal([
        { id: 1, code: 'descarga', name: 'Descarga', color_hex: '#FFA500', entry_offset_min: -30, active: true, sort_order: 1 },
        { id: 2, code: 'viejo', name: 'Viejo', color_hex: '#000000', entry_offset_min: 0, active: false, sort_order: 2 },
      ]),
      load: () => Promise.resolve(),
    };
    TestBed.configureTestingModule({
      imports: [ReviewPage],
      providers: [provideRouter([]), { provide: UploadsService, useValue: uploads }, { provide: CatalogService, useValue: catalog }],
    });
    fixture = TestBed.createComponent(ReviewPage);
    fixture.componentRef.setInput('id', '7');
    el = fixture.nativeElement;
    fixture.detectChanges();
    await settle();
  });

  it('shows the original through the admin image route', () => {
    expect(el.querySelector<HTMLImageElement>('img.original')?.getAttribute('src')).toBe('/api/admin/uploads/7/image');
  });

  it('shows a name with HTML as text, never as markup', () => {
    expect(el.querySelector('.raw-name')?.textContent).toBe(HOSTILE);
    expect(el.querySelector('img[onerror]')).toBeNull();
    expect(el.querySelector('img[src="x"]')).toBeNull();
  });

  it('shows warnings, low confidence, conflicts and only the active mutators', () => {
    expect(el.textContent).toContain('Las filas no cuadran');
    expect(el.querySelectorAll('td.low').length).toBe(1);
    expect(el.textContent).toContain('Baja confianza');
    expect(el.textContent).toContain('Exceso de descansos');
    expect(el.textContent).toContain('posible');
    const options = Array.from(el.querySelectorAll('select[aria-label^="Mutador"] option')).map((o) => o.textContent?.trim());
    expect(options).toContain('Descarga');
    expect(options).not.toContain('Viejo');
  });

  it('shows the ignored rows of inactive zones dimmed, with their label, and still lets publish', async () => {
    const d = detail({ conflicts: [] });
    d.rows[0].warnings = ['La zona Zona 1 está inactiva: sus filas no se publican.'];
    d.rows[1].ignored = true;
    uploads.get.and.resolveTo(d);
    await (fixture.componentInstance as unknown as { load(): Promise<void> }).load();
    await settle();

    const row = el.querySelector('tr.ignored');
    expect(row).not.toBeNull();
    expect(row?.textContent).toContain('No se publica (zona inactiva)');
    expect(row?.querySelector('.badge-warning')?.textContent).toContain('Nombre nuevo');
    expect(row?.textContent).not.toContain('Baja confianza');
    expect(row?.querySelectorAll('td.low').length).toBe(0);
    expect(el.textContent).toContain('sus filas no se publican');
    expect(button('Publicar').disabled).toBeFalse();
  });

  it('shows the rows of active zones as usual', () => {
    expect(el.querySelector('tr.ignored')).toBeNull();
    expect(el.textContent).not.toContain('No se publica (zona inactiva)');
  });

  it('edits a cell and saves only that correction', async () => {
    const edited = detail();
    edited.rows[1].cells[0].raw_text = '10:00 / 3:00';
    uploads.saveCells.and.resolveTo(edited);
    const save = button('Guardar correcciones');
    expect(save.disabled).toBeTrue();

    const input = el.querySelector<HTMLInputElement>('input[aria-label^="Texto de"]')!;
    input.value = '10:00 / 3:00';
    input.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    expect(button('Publicar').disabled).toBeTrue();

    button('Guardar correcciones').click();
    await settle();
    expect(uploads.saveCells).toHaveBeenCalledWith(7, [{ row: 1, day: 1, text: '10:00 / 3:00' }]);
    expect(el.querySelector<HTMLInputElement>('input[aria-label^="Texto de"]')?.value).toBe('10:00 / 3:00');
  });

  it('accepts a new name', async () => {
    uploads.saveRows.and.resolveTo(detail());
    button('Aceptar como nuevo').click();
    await settle();
    expect(uploads.saveRows).toHaveBeenCalledWith(7, [{ row: 1, accept_proposal: true }]);
  });

  it('publishes only after the confirmation', async () => {
    uploads.publish.and.resolveTo(detail());
    button('Publicar').click();
    fixture.detectChanges();
    expect(uploads.publish).not.toHaveBeenCalled();
    const dialog = el.querySelector('[role="dialog"]')!;
    expect(dialog.textContent).toContain('2026-12-07');

    button('Publicar', dialog).click();
    await settle();
    expect(uploads.publish).toHaveBeenCalledWith(7);
    expect(el.textContent).toContain('Publicación en curso');
    expect(el.querySelector('[role="dialog"]')).toBeNull();
  });

  async function publishWith(polls: UploadDetail[]): Promise<void> {
    (fixture.componentInstance as unknown as { pollMs: number }).pollMs = 0;
    uploads.publish.and.resolveTo(detail());
    uploads.get.and.returnValues(...polls.map((p) => Promise.resolve(p)));
    button('Publicar').click();
    fixture.detectChanges();
    button('Publicar', el.querySelector('[role="dialog"]')!).click();
    for (let i = 0; i < polls.length + 2; i++) {
      await settle();
    }
  }

  it('polls after publishing until the week is published', async () => {
    await publishWith([detail(), detail({ status: 'published' })]);
    expect(uploads.get).toHaveBeenCalledTimes(3);
    expect(el.textContent).toContain('Semana publicada');
    expect(el.textContent).not.toContain('Publicación en curso');
  });

  it('shows the error when the publication fails', async () => {
    await publishWith([detail({ status: 'failed', error: 'sin cupo' })]);
    expect(el.textContent).toContain('La publicación falló: sin cupo');
  });

  it('does not offer to publish while there are pending problems', async () => {
    uploads.get.and.resolveTo(detail({ problems: ['Falta asignar a una persona'] }));
    fixture = TestBed.createComponent(ReviewPage);
    fixture.componentRef.setInput('id', '7');
    el = fixture.nativeElement;
    fixture.detectChanges();
    await settle();
    expect(button('Publicar').disabled).toBeTrue();
    expect(el.textContent).toContain('Falta asignar a una persona');
  });
});
