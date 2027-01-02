import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { SkusService, coppelUrl, isSku } from './skus.service';

describe('SkusService', () => {
  let service: SkusService;
  let http: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [provideHttpClient(), provideHttpClientTesting()] });
    service = TestBed.inject(SkusService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('looks up a SKU and its history', async () => {
    const found = service.lookup('517262');
    http.expectOne('/api/skus?q=517262').flush({ latest: { id: 3 }, history_count: 2 });
    expect((await found).history_count).toBe(2);

    const items = service.history('517262');
    http.expectOne('/api/skus/517262/history').flush({ items: [{ id: 3 }, { id: 1 }] });
    expect((await items).map((e) => e.id)).toEqual([3, 1]);
  });

  it('lists the products 3 by 3 from a cursor and cancels when nobody waits', () => {
    const pages: (string | null)[] = [];
    service.list().subscribe((p) => pages.push(p.next));
    http.expectOne('/api/skus/list?limit=3').flush({ items: [{ id: 3 }], next: 'a+b' });
    expect(pages).toEqual(['a+b']);

    const waiting = service.list('a+b').subscribe();
    const req = http.expectOne('/api/skus/list?limit=3&before=a%2Bb');
    waiting.unsubscribe();
    expect(req.cancelled).toBeTrue();
  });

  it('sends only the SKU, the price and the photo: the author is the session', async () => {
    const done = service.create('517262', '1299.50', new File(['x'], 'foto.jpg', { type: 'image/jpeg' }));
    const req = http.expectOne('/api/skus');
    expect(req.request.method).toBe('POST');
    const sent: string[] = [];
    (req.request.body as FormData).forEach((value, name) => sent.push(`${name}=${value instanceof File ? value.name : value}`));
    expect(sent).toEqual(['sku=517262', 'price=1299.50', 'photo=foto.jpg']);
    req.flush({ id: 4 }, { status: 201, statusText: 'Created' });
    expect((await done).id).toBe(4);
  });

  it('accepts only 1 to 32 digits as a SKU', () => {
    expect(isSku('0')).toBeTrue();
    expect(isSku('1'.repeat(32))).toBeTrue();
    for (const bad of ['', '1'.repeat(33), '12a', ' 12', '12\n', '-1', '1.5']) {
      expect(isSku(bad)).withContext(JSON.stringify(bad)).toBeFalse();
    }
  });

  it('builds the Coppel link only for a valid SKU', () => {
    expect(coppelUrl('517262')).toBe(
      'https://www.coppel.com/sd/517262?facet_1=Coppel&facetName_1=vendorname&facetGroup_1=Vendido%20por_1&beginIndex=0',
    );
    expect(coppelUrl('1/../x?y')).toBe('');
  });
});
