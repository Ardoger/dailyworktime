import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';

import { CatalogService } from '../../core/catalog/catalog.service';
import { WeekConflict, WeekDay, WeekDetail, WeeksService } from '../../core/weeks/weeks.service';
import { WeekPage } from './week.page';

const HOSTILE = '<img src="x" onerror="alert(1)">Ana';
// Days with a conflict in Zona 2 (PLAN 2.7): one per day, three on Saturday.
const CONFLICT_DAYS = [1, 2, 3, 4, 5, 6, 7];

function day(n: number): WeekDay {
  return {
    day: n,
    date: `2026-12-${String(6 + n).padStart(2, '0')}`,
    kind: 'work',
    status_code: '',
    entry: '9:00',
    lunch_start: '13:30',
    lunch_end: '14:30',
    lunch_text: '1:30 – 2:30',
    lunch_tentative: n === 1,
    mutator: n === 2 ? 'descarga' : '',
    note: n === 2 ? 'Descarga' : '',
    raw_text: '',
    conflict: CONFLICT_DAYS.includes(n),
  };
}

function conflict(dayNo: number, label: string, detail: string, possible = false): WeekConflict {
  return { day: dayNo, date: '', kind: 'x', label, possible, detail, employee_ids: [] };
}

function week(over: Partial<WeekDetail> = {}): WeekDetail {
  return {
    week_start: '2026-12-07',
    week_end: '2026-12-13',
    version: 2,
    status: 'published',
    versions: [
      { version: 1, status: 'published', created_at: '', published_at: null },
      { version: 2, status: 'published', created_at: '', published_at: null },
    ],
    zones: [
      {
        id: 2,
        name: 'Zona 2',
        employees: [
          { id: 10, name: 'German', days: [1, 2, 3, 4, 5, 6, 7].map(day) },
          { id: 11, name: HOSTILE, days: [1, 2, 3, 4, 5, 6, 7].map(day) },
        ],
        conflict_days: CONFLICT_DAYS,
        conflicts: [
          conflict(1, 'Comidas traslapadas', 'Andrea 2:30-3:30 y Fernando 2:30', true),
          conflict(2, 'Comidas traslapadas', 'Fernando 1-2 y German 12:30-2:00'),
          conflict(3, 'Comidas traslapadas', 'Andrea 2:00-3:30 y German 3:00-3:30'),
          conflict(4, 'Exceso de descansos', 'Emmanuel, German y Ángel Orozco (3 > 2)'),
          conflict(5, 'Exceso de descansos', 'Ángel, Fernando y German (3 > 2)'),
          conflict(6, 'Comidas traslapadas', 'Andrea con Fernando'),
          conflict(6, 'Comidas traslapadas', 'Andrea con Gustavo'),
          conflict(6, 'Comidas traslapadas', 'German y Ángel Orozco 3:30-4:00'),
          conflict(7, 'Comidas traslapadas', 'Ángel 12:00-1:00 y Ángel Orozco 11:00-12:30'),
        ],
      },
    ],
    ...over,
  };
}

describe('WeekPage', () => {
  let fixture: ComponentFixture<WeekPage>;
  let el: HTMLElement;
  let weeks: jasmine.SpyObj<WeeksService>;

  async function settle(): Promise<void> {
    await new Promise<void>((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  }

  function button(text: string): HTMLButtonElement {
    return Array.from(el.querySelectorAll<HTMLButtonElement>('button')).find((b) => b.textContent?.trim().includes(text))!;
  }

  beforeEach(async () => {
    weeks = jasmine.createSpyObj<WeeksService>('WeeksService', ['get', 'recalculate', 'png', 'zip', 'deliveries']);
    weeks.get.and.resolveTo(week());
    weeks.deliveries.and.resolveTo({
      week_start: '2026-12-07',
      version: 2,
      people: [
        { employee_id: 10, name: 'German', zone: 'Zona 2', changed: true, linked: true, status: 'sent', attempts: 1, sent_at: null, error: '' },
        {
          employee_id: 11,
          name: 'Ana',
          zone: 'Zona 2',
          changed: true,
          linked: true,
          status: 'failed',
          attempts: 2,
          sent_at: null,
          error: 'falló el envío: <b>x</b>',
        },
        { employee_id: 12, name: 'Luis', zone: 'Zona 2', changed: false, linked: false, status: 'unchanged', attempts: 0, sent_at: null, error: '' },
        { employee_id: 13, name: 'Eva', zone: 'Zona 2', changed: true, linked: true, status: 'linked_late', attempts: 0, sent_at: null, error: '' },
      ],
    });
    weeks.png.and.resolveTo(new Blob(['png'], { type: 'image/png' }));
    weeks.zip.and.resolveTo(new Blob(['zip'], { type: 'application/zip' }));
    const catalog = {
      mutators: signal([
        { id: 1, code: 'descarga', name: 'Descarga', color_hex: '#FFA500', entry_offset_min: -30, active: true, sort_order: 1 },
      ]),
      load: () => Promise.resolve(),
    };
    TestBed.configureTestingModule({
      imports: [WeekPage],
      providers: [provideRouter([]), { provide: WeeksService, useValue: weeks }, { provide: CatalogService, useValue: catalog }],
    });
    fixture = TestBed.createComponent(WeekPage);
    fixture.componentRef.setInput('start', '2026-12-07');
    el = fixture.nativeElement;
    fixture.detectChanges();
    await settle();
  });

  it('marks the affected day and lists the 9 conflicts of the zone', () => {
    const rows = el.querySelectorAll('table.conflicts tbody tr');
    expect(rows.length).toBe(9);
    expect(rows[0].textContent).toContain('Lunes');
    expect(rows[0].textContent).toContain('posible');
    expect(rows[3].textContent).toContain('Exceso de descansos');
    // The ⚠ sits in the day of the conflict, per person.
    const firstRow = el.querySelector('table.grid tbody tr')!;
    expect(firstRow.querySelectorAll('td.has-conflict').length).toBe(7);
  });

  it('shows the Telegram delivery state of each person, errors as text', () => {
    const rows = Array.from(el.querySelectorAll('table.deliveries tbody tr')).map((r) => r.textContent ?? '');
    expect(rows.length).toBe(4);
    expect(rows[0]).toContain('Enviado');
    expect(rows[1]).toContain('Falló, se reintenta');
    expect(rows[1]).toContain('<b>x</b>');
    expect(el.querySelector('table.deliveries b')).toBeNull();
    expect(rows[2]).toContain('Sin cambios');
    expect(rows[3]).toContain('Vinculada después de publicar');
  });

  it('shows the ⚠ only on the day that has the conflict', async () => {
    const w = week();
    w.zones[0].employees.forEach((e) => e.days.forEach((d) => (d.conflict = d.day === 4)));
    weeks.get.and.resolveTo(w);
    fixture.componentRef.setInput('start', '2026-12-14');
    await settle();
    const cells = Array.from(el.querySelectorAll('table.grid tbody tr:first-child td'));
    expect(cells.map((c) => !!c.querySelector('.conflict-icon'))).toEqual([false, false, false, true, false, false, false]);
  });

  it('paints the mutator color of the day', () => {
    const cells = el.querySelectorAll<HTMLElement>('table.grid tbody tr:first-child td');
    expect(cells[1].style.backgroundColor).toBe('rgb(255, 165, 0)');
    expect(cells[0].style.backgroundColor).toBe('');
  });

  it('shows a name with HTML as text, never as markup', () => {
    const names = Array.from(el.querySelectorAll('.emp-name')).map((n) => n.textContent);
    expect(names).toContain(HOSTILE);
    expect(el.querySelector('img[onerror]')).toBeNull();
    expect(el.querySelector('img[src="x"]')).toBeNull();
  });

  it('previews the person PNG and downloads PNG and ZIP through the right routes', async () => {
    el.querySelector<HTMLButtonElement>('.emp-name')!.click();
    await settle();
    expect(weeks.png).toHaveBeenCalledWith('2026-12-07', 10);
    expect(el.querySelector<HTMLImageElement>('.preview img')?.src).toContain('blob:');

    weeks.png.calls.reset();
    button('Descargar PNG').click();
    await settle();
    expect(weeks.png).toHaveBeenCalledWith('2026-12-07', 10);

    button('Descargar ZIP').click();
    await settle();
    expect(weeks.zip).toHaveBeenCalledWith('2026-12-07');
  });

  it('recalculates after a confirmation and goes to the new version', async () => {
    weeks.recalculate.and.resolveTo(week({ version: 3, status: 'draft' }));
    const navigate = spyOn(TestBed.inject(Router), 'navigate').and.resolveTo(true);

    button('Recalcular').click();
    fixture.detectChanges();
    expect(weeks.recalculate).not.toHaveBeenCalled();
    button('Sí, recalcular').click();
    await settle();

    expect(weeks.recalculate).toHaveBeenCalledWith('2026-12-07');
    expect(navigate).toHaveBeenCalledWith(['/admin/semana', '2026-12-07'], { queryParams: { version: 3 } });
  });
});
