import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { WeekDetail, WeekSummary, WeeksService } from '../../core/weeks/weeks.service';
import { WeeksPage } from './weeks.page';

describe('WeeksPage', () => {
  let fixture: ComponentFixture<WeeksPage>;
  let el: HTMLElement;

  beforeEach(async () => {
    const list: WeekSummary[] = [
      { week_start: '2026-12-07', week_end: '2026-12-13', versions: 2, published_version: 2, published_at: '2026-12-13T17:00:00Z', draft_version: null },
      { week_start: '2026-11-30', week_end: '2026-12-06', versions: 1, published_version: null, published_at: null, draft_version: 1 },
    ];
    const detail = {
      zones: [{ conflicts: [{}, {}, {}], employees: [] }, { conflicts: [{}], employees: [] }],
    } as unknown as WeekDetail;
    const weeks = jasmine.createSpyObj<WeeksService>('WeeksService', ['list', 'get']);
    weeks.list.and.resolveTo(list);
    weeks.get.and.resolveTo(detail);
    TestBed.configureTestingModule({
      imports: [WeeksPage],
      providers: [provideRouter([]), { provide: WeeksService, useValue: weeks }],
    });
    fixture = TestBed.createComponent(WeeksPage);
    el = fixture.nativeElement;
    fixture.detectChanges();
    await new Promise<void>((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  });

  it('lists the weeks with version, publication and conflicts, linking to the detail', () => {
    const rows = el.querySelectorAll('tbody tr');
    expect(rows.length).toBe(2);
    expect(rows[0].textContent).toContain('2026-12-07 a 2026-12-13');
    expect(rows[0].textContent).toContain('v2');
    expect(rows[0].querySelectorAll('td')[3].textContent?.trim()).toBe('4');
    expect(rows[0].querySelector('a')?.getAttribute('href')).toBe('/admin/semana/2026-12-07');
    expect(rows[1].textContent).toContain('Sin publicar');
  });
});
