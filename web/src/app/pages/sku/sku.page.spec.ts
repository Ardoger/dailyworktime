import { Component, output } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { Router, provideRouter } from '@angular/router';
import { of } from 'rxjs';

import { ApiError } from '../../core/api/api-error';
import { SkuEntry, SkusService } from '../../core/skus/skus.service';
import { BarcodeScannerComponent } from '../../shared/barcode-scanner/barcode-scanner.component';
import { SkuPage } from './sku.page';

/** Stands in for the camera modal, which has its own tests. */
@Component({ selector: 'app-barcode-scanner', template: '' })
class ScannerStub {
  readonly detected = output<string>();
  readonly closed = output<void>();
}

/** An image that loads without the network. */
const PIXEL = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7';

describe('SkuPage', () => {
  let fixture: ComponentFixture<SkuPage>;
  let el: HTMLElement;
  let service: jasmine.SpyObj<SkusService>;
  let navigate: jasmine.Spy;

  const entry = (over: Partial<SkuEntry> = {}): SkuEntry => ({
    id: 9,
    sku: '517262',
    price: '1299.50',
    saved_by: 'Andrea',
    created_at: '2026-12-15T10:05:00-06:00',
    age_status: 'today',
    photo_url: PIXEL,
    ...over,
  });

  beforeEach(() => {
    service = jasmine.createSpyObj<SkusService>('SkusService', ['lookup', 'history', 'list']);
    service.list.and.returnValue(of({ items: [], next: null }));
    TestBed.configureTestingModule({ providers: [provideRouter([]), { provide: SkusService, useValue: service }] });
    TestBed.overrideComponent(SkuPage, { remove: { imports: [BarcodeScannerComponent] }, add: { imports: [ScannerStub] } });
    navigate = spyOn(TestBed.inject(Router), 'navigate').and.resolveTo(true);
    fixture = TestBed.createComponent(SkuPage);
    el = fixture.nativeElement;
  });

  async function settle(): Promise<void> {
    fixture.detectChanges();
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  }

  async function open(q: string | undefined): Promise<void> {
    fixture.componentRef.setInput('q', q);
    await settle();
  }

  const byId = (id: string) => el.querySelector<HTMLElement>(`[data-testid="${id}"]`);
  const text = (node: Element | null) => node?.textContent?.replace(/\s+/g, ' ').trim();

  async function type(value: string): Promise<HTMLInputElement> {
    const field = el.querySelector<HTMLInputElement>('#sku-term')!;
    field.value = value;
    field.dispatchEvent(new Event('input'));
    await settle();
    return field;
  }

  async function submit(): Promise<void> {
    el.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }));
    await settle();
  }

  it('lists the products only while nothing is searched, without loading them again', async () => {
    service.list.and.returnValue(of({ items: [entry({ sku: '111' })], next: null }));
    service.lookup.and.resolveTo({ latest: entry(), history_count: 1 });
    const listed = () => byId('list')!.checkVisibility();
    await open(undefined);
    expect(listed()).toBeTrue();
    expect(text(byId('list')!.querySelector('h3'))).toBe('SKU 111');

    await open('517262');
    expect(listed()).toBeFalse();
    expect(byId('result')).not.toBeNull();

    await open(undefined);
    expect(listed()).toBeTrue();
    expect(byId('result')).toBeNull();
    expect(service.list).toHaveBeenCalledTimes(1);
  });

  it('goes back to the list when the search is emptied', async () => {
    service.lookup.and.resolveTo({ latest: entry(), history_count: 1 });
    await open('517262');
    expect(service.list).not.toHaveBeenCalled();
    await type('');
    await submit();
    expect(navigate).toHaveBeenCalledOnceWith(['/sku']);
  });

  const scanner = (): ScannerStub | undefined => fixture.debugElement.query(By.directive(ScannerStub))?.componentInstance;

  async function scan(): Promise<void> {
    byId('scan')!.click();
    await settle();
  }

  it('searches a scanned SKU at once', async () => {
    await open(undefined);
    expect(scanner()).toBeUndefined();
    await scan();
    scanner()!.detected.emit('7501055300075');
    await settle();
    expect(scanner()).toBeUndefined();
    expect(el.querySelector<HTMLInputElement>('#sku-term')!.value).toBe('7501055300075');
    expect(navigate).toHaveBeenCalledOnceWith(['/sku'], { queryParams: { q: '7501055300075' } });
  });

  it('asks again when the SKU on screen is scanned', async () => {
    service.lookup.and.resolveTo({ latest: entry(), history_count: 1 });
    await open('517262');
    await scan();
    scanner()!.detected.emit('517262');
    await settle();
    expect(service.lookup).toHaveBeenCalledTimes(2);
    expect(navigate).not.toHaveBeenCalled();
  });

  it('keeps the manual search when the scanner is closed', async () => {
    await open(undefined);
    await type('123');
    await scan();
    scanner()!.closed.emit();
    await settle();
    expect(scanner()).toBeUndefined();
    await submit();
    expect(navigate).toHaveBeenCalledOnceWith(['/sku'], { queryParams: { q: '123' } });
  });

  it('takes only digits, with the numeric keyboard, and searches through the URL', async () => {
    await open(undefined);
    expect(service.lookup).not.toHaveBeenCalled();
    const field = await type('51 72a62');
    expect(field.value).toBe('517262');
    expect(field.inputMode).toBe('numeric');
    await submit();
    expect(navigate).toHaveBeenCalledOnceWith(['/sku'], { queryParams: { q: '517262' } });
  });

  it('refuses an empty or malformed SKU without calling the server', async () => {
    await open(undefined);
    await submit();
    expect(text(el.querySelector('[role="alert"]'))).toContain('solo números');
    await open('12abc');
    expect(text(el.querySelector('[role="alert"]'))).toContain('solo números');
    expect(service.lookup).not.toHaveBeenCalled();
    expect(navigate).not.toHaveBeenCalled();
  });

  it('asks again when the same SKU is searched twice', async () => {
    service.lookup.and.resolveTo({ latest: entry(), history_count: 1 });
    await open('517262');
    await submit();
    expect(service.lookup).toHaveBeenCalledTimes(2);
    expect(navigate).not.toHaveBeenCalled();
  });

  it('shows the photo, the SKU, the author, the price and the date as the server wrote it', async () => {
    service.lookup.and.resolveTo({ latest: entry(), history_count: 1 });
    await open('517262');
    const result = byId('result')!;
    expect(result.querySelector('img')?.getAttribute('src')).toBe(PIXEL);
    expect(result.querySelector('img')?.alt).toContain('517262');
    expect(text(result.querySelector('h2'))).toBe('SKU 517262');
    expect(text(result)).toContain('Guardado por Andrea');
    expect(text(byId('price'))).toBe('Precio de hoy: $1,299.50');
    expect(text(byId('date'))).toBe('Hoy, 15/12/2026 10:05');
    expect(byId('history-toggle')).toBeNull();
    expect(byId('new-price')?.getAttribute('href')).toBe('/sku/agregar/517262');
  });

  it('shows author names as text, never as HTML', async () => {
    service.lookup.and.resolveTo({ latest: entry({ saved_by: '<b id="x">Ana</b>' }), history_count: 1 });
    await open('517262');
    expect(el.querySelector('#x')).toBeNull();
    expect(text(byId('result'))).toContain('<b id="x">Ana</b>');
  });

  /** WCAG contrast of the text of a chip on its own background, both rgb(). */
  function contrast(chip: HTMLElement): number {
    const style = getComputedStyle(chip);
    const [fg, bg] = [style.color, style.backgroundColor].map((c) => {
      const [r, g, b] = (c.match(/\d+/g) ?? []).map((n) => {
        const v = Number(n) / 255;
        return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
      });
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    });
    return (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05);
  }

  for (const c of [
    { age: 'today', color: 'rgb(29, 95, 191)', price: 'Precio de hoy', date: 'Hoy', warns: false },
    { age: 'yesterday', color: 'rgb(245, 197, 24)', price: 'Precio de ayer', date: 'Ayer', warns: false },
    { age: 'older', color: 'rgb(179, 38, 30)', price: 'Precio anterior', date: 'Antes de ayer', warns: true },
  ] as const) {
    it(`colors and names the price and date chips of an entry from ${c.age}`, async () => {
      service.lookup.and.resolveTo({ latest: entry({ age_status: c.age }), history_count: 1 });
      await open('517262');
      const root = document.documentElement;
      const classes = root.className;
      for (const theme of ['theme-light', 'theme-dark']) {
        root.className = theme;
        for (const id of ['price', 'date']) {
          const chip = byId(id)!;
          expect(getComputedStyle(chip).backgroundColor).withContext(`${theme} ${id}`).toBe(c.color);
          expect(contrast(chip)).withContext(`${theme} ${id}`).toBeGreaterThanOrEqual(4.5);
        }
      }
      root.className = classes;
      expect(text(byId('price'))).toContain(c.price);
      expect(text(byId('date'))).toContain(c.date);
      expect(text(byId('result'))!.includes('Quizá cambió el precio')).toBe(c.warns);
    });
  }

  it('links to Coppel in another tab without handing it this window', async () => {
    service.lookup.and.resolveTo({ latest: entry(), history_count: 1 });
    await open('517262');
    const link = byId('coppel') as HTMLAnchorElement;
    expect(link.getAttribute('href')).toBe(
      'https://www.coppel.com/sd/517262?facet_1=Coppel&facetName_1=vendorname&facetGroup_1=Vendido%20por_1&beginIndex=0',
    );
    expect(link.target).toBe('_blank');
    expect(link.rel).toBe('noopener noreferrer');
  });

  it('opens the previous captures, newest first, each with its photo, price, date and author', async () => {
    service.lookup.and.resolveTo({ latest: entry(), history_count: 3 });
    service.history.and.resolveTo([
      entry(),
      entry({ id: 5, price: '1100.00', saved_by: 'Beto', age_status: 'yesterday', created_at: '2026-12-14T09:00:00-06:00' }),
      entry({ id: 2, price: '999.00', saved_by: 'Carla', age_status: 'older', created_at: '2026-12-01T09:00:00-06:00' }),
    ]);
    await open('517262');
    const toggle = byId('history-toggle')!;
    expect(text(toggle)).toBe('Ver datos anteriores');
    toggle.click();
    await settle();
    expect(service.history).toHaveBeenCalledOnceWith('517262');
    const rows = Array.from(byId('history')!.querySelectorAll('li'));
    const fields = ['[data-testid="price"]', '[data-testid="date"]', '.saved-by'];
    expect(rows.map((r) => fields.map((f) => text(r.querySelector(f))))).toEqual([
      ['Precio de ayer: $1,100.00', 'Ayer, 14/12/2026 09:00', 'Guardado por Beto'],
      ['Precio anterior: $999.00', 'Antes de ayer, 01/12/2026 09:00', 'Guardado por Carla'],
    ]);
    expect(rows.every((r) => r.querySelector('img'))).toBeTrue();
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(byId('history')!.querySelector('.form-hint')).toBeNull();

    toggle.click();
    await settle();
    expect(byId('history')).toBeNull();
  });

  it('says that the list is not complete when the server holds more', async () => {
    service.lookup.and.resolveTo({ latest: entry(), history_count: 53 });
    service.history.and.resolveTo([entry(), entry({ id: 5 })]);
    await open('517262');
    byId('history-toggle')!.click();
    await settle();
    expect(text(byId('history'))).toContain('Hay 53 registros');
  });

  it('reports a failure of the history and keeps the result', async () => {
    service.lookup.and.resolveTo({ latest: entry(), history_count: 2 });
    service.history.and.rejectWith(new ApiError(0, 'No se puede conectar con el servidor.'));
    await open('517262');
    byId('history-toggle')!.click();
    await settle();
    expect(text(byId('result')!.querySelector('[role="alert"]'))).toContain('No se puede conectar');
    expect(text(byId('history-toggle'))).toBe('Ver datos anteriores');
  });

  it('offers to add a SKU that is not registered', async () => {
    service.lookup.and.rejectWith(new ApiError(404, 'No encontrado.'));
    await open('123');
    expect(text(byId('missing'))).toContain('¿Quieres agregarlo?');
    const add = byId('missing')!.querySelector('a')!;
    expect(text(add)).toBe('Agregar');
    expect(add.getAttribute('href')).toBe('/sku/agregar/123');
  });

  it('does not offer to add after any other failure', async () => {
    service.lookup.and.rejectWith(new ApiError(500, 'Error 500 del servidor.'));
    await open('123');
    expect(byId('missing')).toBeNull();
    expect(text(el.querySelector('[role="alert"]'))).toContain('Error 500');
  });

  it('ignores the answer of an earlier search that arrives late', async () => {
    let late: (v: { latest: SkuEntry; history_count: number }) => void = () => undefined;
    service.lookup.and.returnValues(
      new Promise((resolve) => (late = resolve)),
      Promise.resolve({ latest: entry({ sku: '222' }), history_count: 1 }),
    );
    await open('111');
    expect(text(el.querySelector('[role="status"]'))).toContain('Buscando');
    await open('222');
    late({ latest: entry({ sku: '111' }), history_count: 1 });
    await settle();
    expect(text(el.querySelector('h2'))).toBe('SKU 222');
  });

  it('says so when a photo cannot be shown', async () => {
    service.lookup.and.resolveTo({ latest: entry(), history_count: 1 });
    await open('517262');
    byId('result')!.querySelector('img')!.dispatchEvent(new Event('error'));
    await settle();
    expect(text(byId('result'))).toContain('Foto no disponible');
  });
});
