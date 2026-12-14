import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { ApiError } from './api-error';
import { ApiService } from './api.service';

describe('ApiService', () => {
  let api: ApiService;
  let http: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [provideHttpClient(), provideHttpClientTesting()] });
    api = TestBed.inject(ApiService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  function failWith(status: number, body: object | null): ApiError {
    let caught: unknown;
    api.get('/x').subscribe({ error: (e: unknown) => (caught = e) });
    http.expectOne('/api/x').flush(body, { status, statusText: 'err' });
    expect(caught).toBeInstanceOf(ApiError);
    return caught as ApiError;
  }

  it('returns the body of a successful call', () => {
    let got: unknown;
    api.health().subscribe((h) => (got = h));
    http.expectOne('/api/health').flush({ status: 'ok' });
    expect(got).toEqual({ status: 'ok' });
  });

  it('maps 401, 403 and 404 to their ApiError', () => {
    expect(failWith(401, null).status).toBe(401);
    expect(failWith(403, null).message).toContain('permiso');
    expect(failWith(404, null).message).toBe('No encontrado.');
  });

  it('uses the message and code of the API error body', () => {
    const err = failWith(422, { error: { code: 'invalid', message: 'semana inválida' } });
    expect(err.status).toBe(422);
    expect(err.code).toBe('invalid');
    expect(err.message).toBe('Error 422: semana inválida');
  });

  it('maps a network failure to status 0', () => {
    let caught: unknown;
    api.get('/x').subscribe({ error: (e: unknown) => (caught = e) });
    http.expectOne('/api/x').error(new ProgressEvent('error'));
    expect((caught as ApiError).status).toBe(0);
  });
});
