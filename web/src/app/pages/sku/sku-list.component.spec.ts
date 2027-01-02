import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { Subject } from 'rxjs';

import { ApiError } from '../../core/api/api-error';
import { SkuEntry, SkusService } from '../../core/skus/skus.service';
import { SkuListComponent } from './sku-list.component';

/** An image that loads without the network. */
const PIXEL = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7';

interface Page {
  items: SkuEntry[];
  next: string | null;
}

/** Whether the end of the list is in view, for every observer. */
let endInView = false;
let observers: FakeObserver[] = [];

/** As the browser's: reports the state when it starts observing and then only the changes. */
class FakeObserver {
  constructor(private readonly callback: (seen: { isIntersecting: boolean }[]) => void) {}

  observe(): void {
    observers.push(this);
    setTimeout(() => this.report());
  }

  disconnect(): void {
    observers = observers.filter((o) => o !== this);
  }

  report(): void {
    if (observers.includes(this)) {
      this.callback([{ isIntersecting: endInView }]);
    }
  }
}

describe('SkuListComponent', () => {
  let fixture: ComponentFixture<SkuListComponent>;
  let el: HTMLElement;
  let service: jasmine.SpyObj<SkusService>;
  let requests: Subject<Page>[];
  const realObserver = window.IntersectionObserver;

  const entry = (sku: number, over: Partial<SkuEntry> = {}): SkuEntry => ({
    id: sku,
    sku: String(sku),
    price: '1299.50',
    saved_by: 'Andrea',
    created_at: '2026-12-15T10:05:00-06:00',
    age_status: 'today',
    photo_url: PIXEL,
    ...over,
  });
  const entries = (...skus: number[]) => skus.map((n) => entry(n));

  beforeEach(() => {
    endInView = false;
    observers = [];
    window.IntersectionObserver = FakeObserver as unknown as typeof IntersectionObserver;
    requests = [];
    service = jasmine.createSpyObj<SkusService>('SkusService', ['list']);
    service.list.and.callFake(() => {
      const request = new Subject<Page>();
      requests.push(request);
      return request;
    });
    TestBed.configureTestingModule({ providers: [provideRouter([]), { provide: SkusService, useValue: service }] });
    fixture = TestBed.createComponent(SkuListComponent);
    el = fixture.nativeElement;
  });

  afterEach(() => {
    window.IntersectionObserver = realObserver;
    window.scrollTo(0, 0);
  });

  async function settle(): Promise<void> {
    fixture.detectChanges();
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  }

  async function activate(active: boolean): Promise<void> {
    fixture.componentRef.setInput('active', active);
    await settle();
  }

  /** Answers the last request. */
  async function answer(items: SkuEntry[], next: string | null): Promise<void> {
    const request = requests[requests.length - 1];
    request.next({ items, next });
    request.complete();
    await settle();
  }

  async function fail(): Promise<void> {
    requests[requests.length - 1].error(new ApiError(0, 'No se puede conectar con el servidor.'));
    await settle();
  }

  async function scrollToEnd(): Promise<void> {
    endInView = true;
    observers.forEach((o) => o.report());
    endInView = false;
    await settle();
  }

  const byId = (id: string) => el.querySelector<HTMLElement>(`[data-testid="${id}"]`);
  const text = (node: Element | null) => node?.textContent?.replace(/\s+/g, ' ').trim();
  const listed = () => Array.from(el.querySelectorAll('h3')).map((h) => text(h));
  const status = () => text(el.querySelector('[role="status"]'));

  it('shows each product with its photo, price, date and author, and links to it', async () => {
    await activate(true);
    expect(status()).toBe('Cargando productos…');
    await answer([entry(1), entry(2, { age_status: 'older', saved_by: 'Beto' })], null);
    expect(status()).toBe('No hay más productos.');
    const cards = el.querySelectorAll('li');
    expect(cards.length).toBe(2);
    expect(cards[0].querySelector('img')?.getAttribute('loading')).toBe('lazy');
    expect(cards[0].querySelector('a')?.getAttribute('href')).toBe('/sku?q=1');
    expect(text(cards[1].querySelector('[data-testid="price"]'))).toBe('Precio anterior: $1,299.50');
    expect(text(cards[1].querySelector('[data-testid="date"]'))).toBe('Antes de ayer, 15/12/2026 10:05');
    expect(text(cards[1].querySelector('.saved-by'))).toBe('Guardado por Beto');
  });

  it('keeps the place of a photo that cannot be shown', async () => {
    await activate(true);
    await answer(entries(1), null);
    const photo = el.querySelector<HTMLElement>('app-sku-photo')!;
    const height = photo.offsetHeight;
    expect(height).toBeGreaterThan(100);
    photo.querySelector('img')!.dispatchEvent(new Event('error'));
    await settle();
    expect(text(photo)).toBe('Foto no disponible');
    expect(photo.offsetHeight).toBe(height);
  });

  it('loads the next page when the end comes into view, one request at a time, and stops at the last one', async () => {
    await activate(true);
    await answer(entries(1, 2, 3), 'c1');
    expect(requests.length).toBe(1);

    await scrollToEnd();
    expect(service.list.calls.allArgs()).toEqual([[undefined], ['c1']]);
    await scrollToEnd();
    byId('more')!.click();
    await settle();
    expect(requests.length).toBe(2);

    // A product that was already there does not repeat.
    await answer(entries(3, 4), null);
    expect(listed()).toEqual(['SKU 1', 'SKU 2', 'SKU 3', 'SKU 4']);
    expect(byId('more')).toBeNull();
    expect(observers.length).toBe(0);
    await scrollToEnd();
    expect(requests.length).toBe(2);
  });

  it('keeps loading until the screen is full', async () => {
    endInView = true;
    await activate(true);
    await answer(entries(1, 2, 3), 'c1');
    expect(requests.length).toBe(2);
    await answer(entries(4, 5, 6), 'c2');
    expect(requests.length).toBe(3);
    endInView = false;
    await answer(entries(7, 8, 9), 'c3');
    expect(requests.length).toBe(3);
  });

  it('loads more with the button, which keeps the focus', async () => {
    await activate(true);
    await answer(entries(1, 2, 3), 'c1');
    const more = byId('more')!;
    expect(text(more)).toBe('Cargar más');
    more.focus();
    more.click();
    await settle();
    expect(service.list.calls.mostRecent().args).toEqual(['c1']);
    expect(more.getAttribute('aria-disabled')).toBe('true');
    await answer(entries(4), 'c2');
    expect(byId('more')).toBe(more);
    expect(more.getAttribute('aria-disabled')).toBe('false');
  });

  it('offers to add the first product', async () => {
    await activate(true);
    expect(byId('empty')).toBeNull();
    await answer([], null);
    expect(text(byId('empty'))).toContain('Aún no hay productos');
    expect(byId('empty')!.querySelector('a')?.getAttribute('href')).toBe('/sku/agregar');
    expect(status()).toBe('');
  });

  it('waits for the person after a failure and retries the same page, keeping what was loaded', async () => {
    endInView = true;
    await activate(true);
    await answer(entries(1, 2, 3), 'c1');
    await fail();
    expect(text(el.querySelector('[role="alert"]'))).toContain('No se puede conectar');
    expect(listed().length).toBe(3);
    expect(requests.length).toBe(2);

    byId('retry')!.click();
    await settle();
    expect(el.querySelector('[role="alert"]')).toBeNull();
    expect(service.list.calls.mostRecent().args).toEqual(['c1']);
    await answer(entries(4), null);
    expect(listed().length).toBe(4);
  });

  it('retries the first page too', async () => {
    await activate(true);
    await fail();
    expect(byId('empty')).toBeNull();
    byId('retry')!.click();
    await settle();
    await answer(entries(1), null);
    expect(listed()).toEqual(['SKU 1']);
  });

  it('loads nothing while hidden and cancels the request under way', async () => {
    await activate(false);
    expect(requests.length).toBe(0);
    await activate(true);
    await answer(entries(1, 2, 3), 'c1');
    await scrollToEnd();
    expect(requests[1].observed).toBeTrue();

    await activate(false);
    expect(el.checkVisibility()).toBeFalse();
    expect(requests[1].observed).toBeFalse();
    await answer(entries(4), 'c2');
    expect(listed().length).toBe(3);
    expect(observers.length).toBe(0);

    await activate(true);
    await scrollToEnd();
    expect(service.list.calls.mostRecent().args).toEqual(['c1']);
  });

  it('cancels the request when the page is left', async () => {
    await activate(true);
    expect(requests[0].observed).toBeTrue();
    fixture.destroy();
    expect(requests[0].observed).toBeFalse();
  });

  it('comes back to the same scroll', async () => {
    await activate(true);
    await answer(entries(...Array.from({ length: 60 }, (_, i) => i + 1)), null);
    window.scrollTo(0, 700);
    expect(window.scrollY).toBe(700);
    await activate(false);
    expect(window.scrollY).toBe(0);
    await activate(true);
    expect(window.scrollY).toBe(700);
  });
});
