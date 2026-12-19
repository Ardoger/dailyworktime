import { ComponentFixture, TestBed } from '@angular/core/testing';

import { ApiError } from '../../core/api/api-error';
import { MyDay, MySchedule, MyScheduleService } from '../../core/me/my-schedule.service';
import { ADSTERRA_SCRIPT_SRC, MySchedulePage } from './my-schedule.page';

function day(n: number, over: Partial<MyDay> = {}): MyDay {
  return {
    day: n, date: `2026-12-${String(13 + n).padStart(2, '0')}`, kind: 'work', status: '', entry: '09:00',
    lunch_start: '14:00', lunch_end: '14:30', lunch_tentative: false, mutator: '', note: '', ...over,
  };
}

function schedule(week: string, days: MyDay[]): MySchedule {
  return {
    name: 'Ana', zone: 'Zona 2', timezone: 'America/Mexico_City', week_start: week, week_end: '2026-12-20', version: 2,
    updated_at: '2026-12-13T17:05:00-06:00', days,
  };
}

describe('MySchedulePage', () => {
  let service: jasmine.SpyObj<MyScheduleService>;
  let fixture: ComponentFixture<MySchedulePage>;
  let el: HTMLElement;

  const settle = async () => {
    await new Promise<void>((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  };

  async function create(): Promise<void> {
    TestBed.configureTestingModule({
      imports: [MySchedulePage],
      providers: [
        { provide: MyScheduleService, useValue: service },
        { provide: ADSTERRA_SCRIPT_SRC, useValue: '' },
      ],
    });
    fixture = TestBed.createComponent(MySchedulePage);
    el = fixture.nativeElement;
    fixture.detectChanges();
    await settle();
  }

  beforeEach(() => {
    service = jasmine.createSpyObj<MyScheduleService>('MyScheduleService', ['get', 'png']);
    service.png.and.resolveTo(new Blob(['png'], { type: 'image/png' }));
  });

  it('shows the current week with rests, statuses and the update date', async () => {
    service.get.and.resolveTo(
      schedule('2026-12-14', [
        day(1),
        day(2, { kind: 'rest', status: 'D', entry: null, lunch_start: null, lunch_end: null }),
        day(3, { kind: 'status', status: 'V', entry: null, lunch_start: null, lunch_end: null }),
        day(4, { kind: 'none', entry: null, lunch_start: null, lunch_end: null }),
      ]),
    );
    await create();
    expect(service.get).toHaveBeenCalledWith('current');
    const rows = el.querySelectorAll('tbody tr');
    expect(rows[0].textContent).toContain('Lunes');
    expect(rows[0].textContent).toContain('09:00');
    expect(rows[0].textContent).toContain('14:00 – 14:30');
    expect(rows[1].textContent).toContain('Descanso');
    expect(rows[2].textContent).toContain('V');
    expect(rows[3].textContent).toContain('Sin horario');
    expect(el.textContent).toContain('Actualizado el 13/12/2026 17:05');
    expect(el.querySelector('.tentative')).toBeNull();
  });

  it('asks for the next week when it is chosen', async () => {
    service.get.and.callFake((w) => Promise.resolve(schedule(w === 'next' ? '2026-12-21' : '2026-12-14', [day(1)])));
    await create();
    const buttons = el.querySelectorAll<HTMLButtonElement>('.weeks button');
    buttons[1].click();
    await settle();
    expect(service.get).toHaveBeenCalledWith('next');
    expect(el.textContent).toContain('Del 21/12');
    expect(buttons[1].getAttribute('aria-pressed')).toBe('true');
  });

  it('explains when there is no published schedule', async () => {
    service.get.and.rejectWith(new ApiError(404, 'no hay'));
    await create();
    expect(el.textContent).toContain('Todavía no hay un horario publicado para esta semana.');
    expect(el.querySelector('.share')).toBeNull();
  });

  it('marks a tentative lunch and explains it', async () => {
    service.get.and.resolveTo(schedule('2026-12-14', [day(1, { lunch_tentative: true })]));
    await create();
    // Same text as the PNG: only the start, the "tentativa" pill and the footer.
    expect(el.querySelector('td .tentative')?.textContent?.trim()).toBe('tentativa');
    expect(el.querySelector('tbody td:nth-child(3)')?.textContent).not.toContain('–');
    expect(el.textContent).toContain('Hora de comida tentativa: puede cambiar.');
  });

  it('says there is no connection instead of a 504 when offline without a saved copy', async () => {
    service.get.and.rejectWith(new ApiError(504, 'Error 504 del servidor.'));
    await create();
    expect(el.textContent).toContain('Sin conexión');
    expect(el.textContent).not.toContain('504');
  });

  describe('Compartir', () => {
    const nav = navigator as unknown as Record<string, unknown>;

    beforeEach(async () => {
      service.get.and.resolveTo(schedule('2026-12-14', [day(1)]));
      await create();
    });

    afterEach(() => {
      delete nav['share'];
      delete nav['canShare'];
    });

    const clickShare = async () => {
      el.querySelector<HTMLButtonElement>('.share')!.click();
      await settle();
      await settle();
    };

    it('shares the PNG when the browser can share files', async () => {
      const share = jasmine.createSpy('share').and.resolveTo();
      nav['share'] = share;
      nav['canShare'] = () => true;
      const click = spyOn(HTMLAnchorElement.prototype, 'click');
      await clickShare();
      expect(service.png).toHaveBeenCalledWith('current');
      expect(share).toHaveBeenCalledTimes(1);
      const data = share.calls.mostRecent().args[0] as { files: File[] };
      expect(data.files[0].name).toBe('horario-2026-12-14.png');
      expect(click).not.toHaveBeenCalled();
    });

    it('downloads the file when the browser cannot share files', async () => {
      const share = jasmine.createSpy('share').and.resolveTo();
      nav['share'] = share;
      nav['canShare'] = () => false;
      const click = spyOn(HTMLAnchorElement.prototype, 'click');
      await clickShare();
      expect(share).not.toHaveBeenCalled();
      expect(click).toHaveBeenCalledTimes(1);
    });

    it('downloads the file when there is no Web Share API', async () => {
      nav['share'] = undefined;
      nav['canShare'] = undefined;
      const click = spyOn(HTMLAnchorElement.prototype, 'click');
      await clickShare();
      expect(click).toHaveBeenCalledTimes(1);
    });
  });
});
