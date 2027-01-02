import { Component, output } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { Router, provideRouter } from '@angular/router';

import { ApiError } from '../../core/api/api-error';
import { SkuEntry, SkusService } from '../../core/skus/skus.service';
import { BarcodeScannerComponent } from '../../shared/barcode-scanner/barcode-scanner.component';
import { SkuAddPage } from './sku-add.page';

/** Stands in for the camera modal, which has its own tests. */
@Component({ selector: 'app-barcode-scanner', template: '' })
class ScannerStub {
  readonly detected = output<string>();
  readonly closed = output<void>();
}

describe('SkuAddPage', () => {
  let fixture: ComponentFixture<SkuAddPage>;
  let el: HTMLElement;
  let create: jasmine.Spy;
  let navigate: jasmine.Spy;
  const photo = new File(['x'], 'foto.jpg', { type: 'image/jpeg' });

  beforeEach(async () => {
    create = jasmine.createSpy('create').and.resolveTo({ id: 1 } as SkuEntry);
    TestBed.configureTestingModule({ providers: [provideRouter([]), { provide: SkusService, useValue: { create } }] });
    TestBed.overrideComponent(SkuAddPage, { remove: { imports: [BarcodeScannerComponent] }, add: { imports: [ScannerStub] } });
    navigate = spyOn(TestBed.inject(Router), 'navigate').and.resolveTo(true);
    fixture = TestBed.createComponent(SkuAddPage);
    el = fixture.nativeElement;
    fixture.componentRef.setInput('sku', '517262');
    await settle();
  });

  async function settle(): Promise<void> {
    fixture.detectChanges();
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  }

  async function pick(file: File, field = '#add-gallery'): Promise<void> {
    const dt = new DataTransfer();
    dt.items.add(file);
    const input = el.querySelector<HTMLInputElement>(field)!;
    input.files = dt.files;
    input.dispatchEvent(new Event('change'));
    await settle();
  }

  async function save(price: string): Promise<void> {
    const input = el.querySelector<HTMLInputElement>('#add-price')!;
    input.value = price;
    input.dispatchEvent(new Event('input'));
    el.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }));
    await settle();
  }

  const alertText = () => el.querySelector('[role="alert"]')?.textContent ?? '';
  const preview = () => el.querySelector<HTMLImageElement>('img.preview');

  it('comes with the SKU and offers the camera and the gallery', () => {
    const sku = el.querySelector<HTMLInputElement>('#add-sku')!;
    expect(sku.value).toBe('517262');
    expect(sku.inputMode).toBe('numeric');
    expect(el.querySelector('#add-camera')?.getAttribute('capture')).toBe('environment');
    expect(el.querySelector('#add-gallery')?.hasAttribute('capture')).toBeFalse();
    expect(el.querySelector<HTMLInputElement>('#add-price')?.inputMode).toBe('decimal');
  });

  const scanner = (): ScannerStub | undefined => fixture.debugElement.query(By.directive(ScannerStub))?.componentInstance;

  async function scan(): Promise<void> {
    el.querySelector<HTMLButtonElement>('[data-testid="scan"]')!.click();
    await settle();
  }

  it('fills the SKU with what the camera read and saves that one', async () => {
    await scan();
    scanner()!.detected.emit('7501055300075');
    await settle();
    expect(scanner()).toBeUndefined();
    expect(el.querySelector<HTMLInputElement>('#add-sku')!.value).toBe('7501055300075');
    expect(create).not.toHaveBeenCalled();
    await pick(photo);
    await save('10');
    expect(create).toHaveBeenCalledOnceWith('7501055300075', '10', photo);
    expect(navigate).toHaveBeenCalledOnceWith(['/sku'], { queryParams: { q: '7501055300075' }, replaceUrl: true });
  });

  it('keeps the SKU when the scanner is closed, and takes only digits by hand', async () => {
    await scan();
    scanner()!.closed.emit();
    await settle();
    expect(scanner()).toBeUndefined();
    const field = el.querySelector<HTMLInputElement>('#add-sku')!;
    expect(field.value).toBe('517262');
    field.value = '12a 3';
    field.dispatchEvent(new Event('input'));
    await settle();
    expect(field.value).toBe('123');
    field.value = '';
    field.dispatchEvent(new Event('input'));
    await pick(photo);
    await save('10');
    expect(alertText()).toContain('1 a 32 dígitos');
    expect(create).not.toHaveBeenCalled();
  });

  it('previews the photo from a blob: URL and frees it when it is replaced or left', async () => {
    const revoke = spyOn(URL, 'revokeObjectURL').and.callThrough();
    await pick(photo, '#add-camera');
    const first = preview()!.src;
    expect(first).toMatch(/^blob:/);
    await pick(new File(['y'], 'otra.png', { type: 'image/png' }));
    const second = preview()!.src;
    expect(second).not.toBe(first);
    expect(revoke).toHaveBeenCalledWith(first);
    fixture.destroy();
    expect(revoke).toHaveBeenCalledWith(second);
  });

  it('saves the capture and goes back to the SKU', async () => {
    await pick(photo);
    await save(' 1299.5 ');
    expect(create).toHaveBeenCalledOnceWith('517262', '1299.5', photo);
    expect(navigate).toHaveBeenCalledOnceWith(['/sku'], { queryParams: { q: '517262' }, replaceUrl: true });
  });

  it('takes a decimal comma as the point', async () => {
    await pick(photo);
    await save('22,90');
    expect(create).toHaveBeenCalledOnceWith('517262', '22.90', photo);
  });

  it('refuses a price the server would not take, and a missing photo', async () => {
    await pick(photo);
    for (const bad of ['', '-1', 'abc', '1.999', '1,299', '1,299.50', '12345678901', '1e3']) {
      await save(bad);
      expect(alertText()).withContext(bad).toContain('precio válido');
    }
    fixture = TestBed.createComponent(SkuAddPage);
    el = fixture.nativeElement;
    fixture.componentRef.setInput('sku', '517262');
    await settle();
    await save('10');
    expect(alertText()).toContain('foto');
    expect(create).not.toHaveBeenCalled();
  });

  it('refuses a file that is not an image or exceeds 10 MB and keeps the photo it had', async () => {
    await pick(photo);
    const before = preview()!.src;
    await pick(new File(['x'], 'notas.pdf', { type: 'application/pdf' }));
    expect(alertText()).toContain('PNG, JPG o WebP');
    await pick(new File([new Uint8Array(10 * 1024 * 1024 + 1)], 'grande.jpg', { type: 'image/jpeg' }));
    expect(alertText()).toContain('10 MB');
    expect(preview()!.src).toBe(before);
  });

  it('shows that it is saving and does not save twice', async () => {
    let finish: (e: SkuEntry) => void = () => undefined;
    create.and.returnValue(new Promise<SkuEntry>((resolve) => (finish = resolve)));
    await pick(photo);
    await save('10');
    const button = el.querySelector<HTMLButtonElement>('button[type="submit"]')!;
    expect(button.disabled).toBeTrue();
    expect(button.textContent).toContain('Guardando…');
    expect(el.querySelector('[role="status"]')).not.toBeNull();
    el.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }));
    await settle();
    expect(create).toHaveBeenCalledTimes(1);
    finish({ id: 1 } as SkuEntry);
    await settle();
    expect(navigate).toHaveBeenCalled();
  });

  it('shows the error of the server and keeps what was filled in', async () => {
    create.and.rejectWith(new ApiError(413, 'Error 413: la foto supera el máximo de 32 megapíxeles'));
    await pick(photo);
    await save('10');
    expect(alertText()).toContain('32 megapíxeles');
    expect(navigate).not.toHaveBeenCalled();
    expect(preview()).not.toBeNull();
    expect(el.querySelector<HTMLInputElement>('#add-price')!.value).toBe('10');
    expect(el.querySelector<HTMLButtonElement>('button[type="submit"]')!.disabled).toBeFalse();
  });

  it('does not take the user away if they left while it was saving', async () => {
    let finish: (e: SkuEntry) => void = () => undefined;
    create.and.returnValue(new Promise<SkuEntry>((resolve) => (finish = resolve)));
    await pick(photo);
    await save('10');
    fixture.destroy();
    finish({ id: 1 } as SkuEntry);
    await new Promise((resolve) => setTimeout(resolve));
    expect(navigate).not.toHaveBeenCalled();
  });

  it('refuses a SKU that is not only digits', async () => {
    fixture.componentRef.setInput('sku', '12abc');
    await settle();
    expect(alertText()).toContain('solo números');
    expect(el.querySelector('form')).toBeNull();
  });
});
