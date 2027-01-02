import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { ApiError } from '../api/api-error';
import { RulesService, Settings } from './rules.service';

const SETTINGS: Settings = {
  timezone: 'America/Mexico_City',
  week_cutoff: '20:00',
  short_lunch_minutes: 30,
  tentative_lunch_minutes: 60,
  rest_limit: 2,
  am_from: 7,
  am_to: 11,
  include_inactive_zones: false,
  auto_publish: true,
};

describe('RulesService', () => {
  let service: RulesService;
  let http: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [provideHttpClient(), provideHttpClientTesting()] });
    service = TestBed.inject(RulesService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  async function loaded(): Promise<void> {
    const done = service.load();
    http.expectOne('/api/admin/config/day-rules').flush({ days: [{ day: 1, entry_normal: '09:00', entry_short_lunch: '10:30' }] });
    http.expectOne('/api/admin/config/settings').flush(SETTINGS);
    http.expectOne('/api/admin/config/mutators').flush({
      mutators: [{ id: 1, code: 'descarga', name: 'Descarga', color_hex: '#FFA500', entry_offset_min: -30, active: true, sort_order: 1 }],
    });
    http.expectOne('/api/admin/config/statuses').flush({
      statuses: [{ id: 1, code: 'D', name: 'Descanso', counts_as_rest: true, has_lunch: false, active: true }],
    });
    http.expectOne('/api/admin/zones').flush({ zones: [{ id: 1, name: 'Zona 1', sort_order: 0, rest_limit: null, active: true }] });
    await done;
  }

  it('loads rules and catalogs into signals', async () => {
    await loaded();
    expect(service.dayRules().length).toBe(1);
    expect(service.settings()?.rest_limit).toBe(2);
    expect(service.mutators()[0].code).toBe('descarga');
    expect(service.statuses()[0].code).toBe('D');
    expect(service.zones()[0].rest_limit).toBeNull();
  });

  it('rejects the load with the ApiError of a failed call', async () => {
    const done = service.load();
    http.expectOne('/api/admin/config/day-rules').flush({ error: 'boom' }, { status: 500, statusText: 'x' });
    http.match(() => true).forEach((r) => r.flush({}, { status: 500, statusText: 'x' }));
    await expectAsync(done).toBeRejectedWithError(ApiError);
  });

  it('sends every setting in the PUT, with the changed ones laid over', async () => {
    await loaded();
    const done = service.saveSettings({ rest_limit: 3 });
    const req = http.expectOne('/api/admin/config/settings');
    expect(req.request.method).toBe('PUT');
    expect(req.request.body).toEqual({ ...SETTINGS, rest_limit: 3 });
    req.flush({ ...SETTINGS, rest_limit: 3 });
    await done;
    expect(service.settings()?.rest_limit).toBe(3);
  });

  it('creates, updates and deletes a mutator keeping the list in sync', async () => {
    await loaded();
    const input = { code: 'pase', name: 'Pase', color_hex: '#800080', entry_offset_min: 0, active: true };

    const created = service.createMutator(input);
    const post = http.expectOne('/api/admin/config/mutators');
    expect(post.request.method).toBe('POST');
    post.flush({ ...input, id: 2, sort_order: 2 });
    await created;
    expect(service.mutators().length).toBe(2);

    const updated = service.updateMutator(2, { ...input, active: false });
    const put = http.expectOne('/api/admin/config/mutators/2');
    expect(put.request.method).toBe('PUT');
    put.flush({ ...input, id: 2, sort_order: 2, active: false });
    await updated;
    expect(service.mutators()[1].active).toBeFalse();

    const deleted = service.deleteMutator(2);
    const del = http.expectOne('/api/admin/config/mutators/2');
    expect(del.request.method).toBe('DELETE');
    del.flush(null, { status: 204, statusText: 'No Content' });
    await deleted;
    expect(service.mutators().length).toBe(1);
  });

  it('sends a null limit to clear the limit of a zone', async () => {
    await loaded();
    const done = service.saveZoneLimit(1, null);
    const req = http.expectOne('/api/admin/zones/1');
    expect(req.request.body).toEqual({ rest_limit: null });
    req.flush({ id: 1, name: 'Zona 1', sort_order: 0, rest_limit: null, active: true });
    await done;
  });

  it('surfaces the Spanish message of a 400', async () => {
    await loaded();
    const done = service.createStatus({ code: 'D', name: 'x', counts_as_rest: false, has_lunch: false, active: true });
    http
      .expectOne('/api/admin/config/statuses')
      .flush({ error: 'ya existe un status con ese código' }, { status: 400, statusText: 'Bad Request' });
    await expectAsync(done).toBeRejectedWith(jasmine.objectContaining({ status: 400, message: jasmine.stringContaining('ya existe') }));
  });
});
