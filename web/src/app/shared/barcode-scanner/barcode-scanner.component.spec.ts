import { ComponentFixture, TestBed } from '@angular/core/testing';
import { NavigationStart, Router } from '@angular/router';
import { Subject } from 'rxjs';

import { BarcodeReaderService } from '../../core/scanner/barcode-reader.service';
import { BarcodeScannerComponent } from './barcode-scanner.component';

describe('BarcodeScannerComponent', () => {
  let fixture: ComponentFixture<BarcodeScannerComponent>;
  let el: HTMLElement;
  let getUserMedia: jasmine.Spy;
  let create: jasmine.Spy;
  let read: jasmine.Spy;
  let stopTrack: jasmine.Spy;
  let events: Subject<unknown>;
  let detected: string[];
  let closed: number;

  beforeEach(() => {
    stopTrack = jasmine.createSpy('stop');
    getUserMedia = spyOn(navigator.mediaDevices, 'getUserMedia').and.callFake(() => Promise.resolve(camera()));
    spyOn(HTMLMediaElement.prototype, 'play').and.resolveTo();
    read = jasmine.createSpy('read').and.resolveTo([]);
    create = jasmine.createSpy('create').and.resolveTo(read);
    events = new Subject();
    detected = [];
    closed = 0;
    TestBed.configureTestingModule({
      providers: [
        { provide: BarcodeReaderService, useValue: { create } },
        { provide: Router, useValue: { events } },
      ],
    });
  });

  function camera(): MediaStream {
    const stream = new MediaStream();
    spyOn(stream, 'getTracks').and.returnValue([{ stop: stopTrack } as unknown as MediaStreamTrack]);
    return stream;
  }

  async function settle(ms = 0): Promise<void> {
    fixture.detectChanges();
    await new Promise((resolve) => setTimeout(resolve, ms));
    fixture.detectChanges();
  }

  async function open(): Promise<void> {
    fixture = TestBed.createComponent(BarcodeScannerComponent);
    el = fixture.nativeElement;
    fixture.componentInstance.detected.subscribe((sku) => detected.push(sku));
    fixture.componentInstance.closed.subscribe(() => closed++);
    await settle();
  }

  const dialog = () => el.querySelector('dialog')!;
  const button = (id: string) => el.querySelector<HTMLButtonElement>(`[data-testid="scanner-${id}"]`);
  const alertText = () => el.querySelector('[role="alert"]')?.textContent ?? '';
  const statusText = () => el.querySelector('[role="status"]')?.textContent ?? '';

  function hide(): void {
    spyOnProperty(document, 'hidden').and.returnValue(true);
    document.dispatchEvent(new Event('visibilitychange'));
  }

  /** Opens the modal with the permission question still unanswered; returns how to answer yes. */
  async function openUnanswered(): Promise<() => Promise<void>> {
    let answer: (s: MediaStream) => void = () => undefined;
    getUserMedia.and.returnValue(new Promise<MediaStream>((resolve) => (answer = resolve)));
    await open();
    return async () => {
      answer(camera());
      await new Promise((resolve) => setTimeout(resolve));
    };
  }

  it('opens a named modal with the focus inside and asks for the rear camera, without sound', async () => {
    await open();
    expect(dialog().matches(':modal')).toBeTrue();
    expect(el.querySelector('#' + dialog().getAttribute('aria-labelledby'))?.textContent).toContain('Escanear');
    expect(document.activeElement).toBe(button('close'));
    const asked = getUserMedia.calls.mostRecent().args[0] as MediaStreamConstraints;
    expect(asked.audio).toBeFalse();
    expect((asked.video as MediaTrackConstraints).facingMode).toEqual({ ideal: 'environment' });
    expect(statusText()).toContain('Apunta al código');
    expect(stopTrack).not.toHaveBeenCalled();
  });

  it('hands over the SKU once, with the camera off', async () => {
    read.and.resolveTo(['7501055300075']);
    await open();
    expect(detected).toEqual(['7501055300075']);
    expect(stopTrack).toHaveBeenCalledTimes(1);
    expect(dialog().open).toBeFalse();
    expect(el.querySelector('video')!.srcObject).toBeNull();
    await settle(200);
    expect(read).toHaveBeenCalledTimes(1);
    expect(detected.length).toBe(1);
    expect(closed).toBe(0);
  });

  it('says so and keeps reading when the code is not a SKU', async () => {
    read.and.returnValues(
      Promise.resolve(['ABC-1']),
      Promise.resolve(['1'.repeat(33)]),
      Promise.resolve(['https://example.org', '517262']),
    );
    await open();
    expect(statusText()).toContain('1 a 32 dígitos');
    expect(detected).toEqual([]);
    expect(stopTrack).not.toHaveBeenCalled();
    await settle(600);
    expect(detected).toEqual(['517262']);
  });

  it('turns the camera off with the Cerrar button and gives the focus back', async () => {
    const opener = document.body.appendChild(document.createElement('button'));
    opener.focus();
    await open();
    button('close')!.click();
    await settle();
    expect(stopTrack).toHaveBeenCalledTimes(1);
    expect(closed).toBe(1);
    expect(document.activeElement).toBe(opener);
    opener.remove();
  });

  it('turns the camera off when Escape closes the modal', async () => {
    await open();
    // What the browser does on Escape: a test cannot press a trusted key.
    dialog().close();
    await settle(50);
    expect(stopTrack).toHaveBeenCalledTimes(1);
    expect(closed).toBe(1);
  });

  it('turns the camera off when the user navigates', async () => {
    await open();
    events.next(new NavigationStart(1, '/mi-horario'));
    expect(stopTrack).toHaveBeenCalledTimes(1);
    expect(closed).toBe(1);
  });

  it('turns the camera off when it is destroyed', async () => {
    await open();
    fixture.destroy();
    expect(stopTrack).toHaveBeenCalledTimes(1);
  });

  it('turns the camera off in the background and can start again', async () => {
    await open();
    hide();
    await settle();
    expect(stopTrack).toHaveBeenCalledTimes(1);
    expect(alertText()).toContain('se detuvo');
    expect(closed).toBe(0);
    button('retry')!.click();
    await settle();
    expect(getUserMedia).toHaveBeenCalledTimes(2);
    expect(alertText()).toBe('');
    expect(document.activeElement).toBe(button('close'));
  });

  for (const c of [
    { how: 'closed', leave: () => button('close')!.click() },
    { how: 'left by navigating', leave: () => events.next(new NavigationStart(1, '/sku')) },
    { how: 'destroyed', leave: () => fixture.destroy() },
    { how: 'sent to the background', leave: () => hide() },
  ]) {
    it(`turns off a camera that arrives after the modal was ${c.how}`, async () => {
      const answer = await openUnanswered();
      c.leave();
      expect(stopTrack).not.toHaveBeenCalled();
      await answer();
      expect(stopTrack).toHaveBeenCalledTimes(1);
      expect(create).not.toHaveBeenCalled();
    });
  }

  it('ignores a code read after it was closed', async () => {
    let late: (texts: string[]) => void = () => undefined;
    read.and.returnValue(new Promise<string[]>((resolve) => (late = resolve)));
    await open();
    button('close')!.click();
    late(['517262']);
    await settle();
    expect(detected).toEqual([]);
    expect(closed).toBe(1);
  });

  for (const c of [
    { name: 'NotAllowedError', says: 'No hay permiso' },
    { name: 'NotFoundError', says: 'No se encontró ninguna cámara' },
    { name: 'NotReadableError', says: 'Cierra otras aplicaciones' },
  ]) {
    it(`explains a ${c.name} and points to the manual entry`, async () => {
      getUserMedia.and.rejectWith(new DOMException('x', c.name));
      await open();
      expect(alertText()).toContain(c.says);
      expect(alertText()).toContain('escribir el SKU a mano');
      expect(button('retry')).not.toBeNull();
      button('close')!.click();
      expect(closed).toBe(1);
    });
  }

  it('explains that it needs HTTPS without asking for the camera', async () => {
    spyOnProperty(window, 'isSecureContext').and.returnValue(false);
    await open();
    expect(alertText()).toContain('HTTPS');
    expect(getUserMedia).not.toHaveBeenCalled();
  });

  it('turns the camera off when the reader cannot be loaded', async () => {
    create.and.rejectWith(new TypeError('Failed to fetch dynamically imported module'));
    await open();
    expect(alertText()).toContain('No se pudo cargar el lector');
    expect(stopTrack).toHaveBeenCalledTimes(1);
  });
});
