import { HttpEventType, provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { ApiError } from '../api/api-error';
import { UploadsService, duplicateId, publishProblems } from './uploads.service';

describe('UploadsService', () => {
  let service: UploadsService;
  let http: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [provideHttpClient(), provideHttpClientTesting()] });
    service = TestBed.inject(UploadsService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('sends the file as multipart, reports progress and resolves with the upload', async () => {
    const seen: number[] = [];
    const file = new File(['x'], 'horario.png', { type: 'image/png' });
    const done = service.upload(file, (p) => seen.push(p));
    const req = http.expectOne('/api/admin/uploads');
    expect(req.request.method).toBe('POST');
    expect((req.request.body as FormData).get('file')).toBeTruthy();
    req.event({ type: HttpEventType.UploadProgress, loaded: 50, total: 100 });
    req.flush({ id: 3, status: 'queued' });
    const up = await done;
    expect(seen).toEqual([50]);
    expect(up.id).toBe(3);
  });

  it('rejects a duplicate with the id of the existing upload', async () => {
    const done = service.upload(new File(['x'], 'a.png', { type: 'image/png' }), () => undefined);
    http.expectOne('/api/admin/uploads').flush({ error: 'esta imagen ya se subió', id: 9 }, { status: 409, statusText: 'Conflict' });
    const err = await done.catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(duplicateId(err)).toBe(9);
    expect(duplicateId(new Error('x'))).toBeNull();
  });

  it('reads the problems of a refused publish', async () => {
    const done = service.publish(4);
    http
      .expectOne('/api/admin/uploads/4/publish')
      .flush({ error: 'pendientes', problems: ['Falta la zona'] }, { status: 409, statusText: 'Conflict' });
    const err = await done.catch((e: unknown) => e);
    expect(publishProblems(err)).toEqual(['Falta la zona']);
  });

  it('serves the image through the admin route', () => {
    expect(service.imageUrl(5)).toBe('/api/admin/uploads/5/image');
  });
});
