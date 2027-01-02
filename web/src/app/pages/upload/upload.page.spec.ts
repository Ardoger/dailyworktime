import { ComponentFixture, TestBed, fakeAsync, flushMicrotasks, tick } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { ApiError } from '../../core/api/api-error';
import { PublishNoticeService } from '../../core/uploads/publish-notice.service';
import { UploadDetail, UploadSummary, UploadsService } from '../../core/uploads/uploads.service';
import { UploadPage } from './upload.page';

describe('UploadPage', () => {
  let fixture: ComponentFixture<UploadPage>;
  let el: HTMLElement;
  let service: jasmine.SpyObj<UploadsService>;

  const summary = (status: UploadSummary['status']): UploadSummary => ({
    id: 5,
    uploaded_at: '2026-12-13T17:00:00Z',
    content_type: 'image/png',
    size_bytes: 10,
    week_start: '2026-12-07',
    week_end: '2026-12-13',
    status,
    error: '',
  });

  function pick(file: File): void {
    const dt = new DataTransfer();
    dt.items.add(file);
    const input = el.querySelector<HTMLInputElement>('#file-input')!;
    input.files = dt.files;
    input.dispatchEvent(new Event('change'));
  }

  beforeEach(() => {
    service = jasmine.createSpyObj<UploadsService>('UploadsService', ['list', 'get', 'upload']);
    service.list.and.resolveTo([]);
    TestBed.configureTestingModule({
      imports: [UploadPage],
      providers: [provideRouter([]), { provide: UploadsService, useValue: service }],
    });
    fixture = TestBed.createComponent(UploadPage);
    el = fixture.nativeElement;
  });

  it('uploads, polls the status until review and links to the review', fakeAsync(() => {
    service.upload.and.resolveTo(summary('queued'));
    service.get.and.returnValues(
      Promise.resolve({ ...summary('extracting') } as UploadDetail),
      Promise.resolve({ ...summary('review') } as UploadDetail),
    );
    fixture.detectChanges();
    flushMicrotasks();

    pick(new File(['x'], 'horario.png', { type: 'image/png' }));
    flushMicrotasks();
    fixture.detectChanges();
    expect(el.querySelector('[data-testid="current-status"]')?.textContent).toContain('En cola');

    tick(2000);
    flushMicrotasks();
    fixture.detectChanges();
    expect(el.querySelector('[data-testid="current-status"]')?.textContent).toContain('Extrayendo');

    tick(2000);
    flushMicrotasks();
    fixture.detectChanges();
    const status = el.querySelector('[data-testid="current-status"]')!;
    expect(status.textContent).toContain('Lista para revisar');
    expect(status.querySelector('a')?.getAttribute('href')).toBe('/admin/revision/5');
    expect(service.get).toHaveBeenCalledTimes(2);
  }));

  it('shows the publish notice once and not again on the next visit', fakeAsync(() => {
    TestBed.inject(PublishNoticeService).set('Semana del 2026-12-07 al 2026-12-13 publicada. Los colaboradores con cambios recibirán su aviso.');
    fixture.detectChanges();
    flushMicrotasks();
    const alert = el.querySelector('.alert-success')!;
    expect(alert.getAttribute('role')).toBe('status');
    expect(alert.textContent).toContain('Semana del 2026-12-07 al 2026-12-13 publicada');

    const again = TestBed.createComponent(UploadPage);
    again.detectChanges();
    flushMicrotasks();
    expect(again.nativeElement.querySelector('.alert-success')).toBeNull();
  }));

  it('tells apart an upload published automatically in the recent list', fakeAsync(() => {
    service.list.and.resolveTo([
      { ...summary('published'), id: 1, auto_published: true },
      { ...summary('published'), id: 2 },
    ]);
    fixture.detectChanges();
    flushMicrotasks();
    fixture.detectChanges();
    const badges = Array.from(el.querySelectorAll('tbody .badge')).map((b) => b.textContent?.trim());
    expect(badges).toEqual(['Publicado (automático)', 'Publicada']);
  }));

  it('shows no success notice when nothing was published', fakeAsync(() => {
    fixture.detectChanges();
    flushMicrotasks();
    expect(el.querySelector('.alert-success')).toBeNull();
  }));

  it('refuses a file that is not an image or exceeds 10 MB without calling the server', fakeAsync(() => {
    fixture.detectChanges();
    flushMicrotasks();
    pick(new File(['x'], 'notas.txt', { type: 'text/plain' }));
    flushMicrotasks();
    fixture.detectChanges();
    expect(el.querySelector('.alert-danger')?.textContent).toContain('PNG, JPG o WebP');

    const big = new File([new Uint8Array(10 * 1024 * 1024 + 1)], 'grande.png', { type: 'image/png' });
    pick(big);
    flushMicrotasks();
    fixture.detectChanges();
    expect(el.querySelector('.alert-danger')?.textContent).toContain('10 MB');
    expect(service.upload).not.toHaveBeenCalled();
  }));

  it('does not refuse a file with an empty MIME type: the server checks the content', fakeAsync(() => {
    service.upload.and.resolveTo(summary('queued'));
    service.get.and.resolveTo(summary('review') as UploadDetail);
    fixture.detectChanges();
    flushMicrotasks();
    pick(new File(['x'], 'horario.png', { type: '' }));
    flushMicrotasks();
    fixture.detectChanges();
    expect(service.upload).toHaveBeenCalledTimes(1);
    expect(el.querySelector('.alert-danger')).toBeNull();
    tick(2000);
    flushMicrotasks();
  }));

  it('warns about a duplicate and links to the existing upload', fakeAsync(() => {
    service.upload.and.rejectWith(new ApiError(409, 'Error 409: esta imagen ya se subió', undefined, { id: 8 }));
    fixture.detectChanges();
    flushMicrotasks();
    pick(new File(['x'], 'horario.png', { type: 'image/png' }));
    flushMicrotasks();
    fixture.detectChanges();
    const warning = el.querySelector('.alert-warning')!;
    expect(warning.textContent).toContain('ya se había subido');
    expect(warning.querySelector('a')?.getAttribute('href')).toBe('/admin/revision/8');
  }));
});
