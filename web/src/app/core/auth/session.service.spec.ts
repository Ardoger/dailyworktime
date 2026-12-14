import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { ApiError } from '../api/api-error';
import { SessionService } from './session.service';

describe('SessionService', () => {
  let session: SessionService;
  let http: HttpTestingController;
  const admin = { role: 'admin' as const, id: 1, email: 'ana@example.org' };

  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [provideHttpClient(), provideHttpClientTesting()] });
    session = TestBed.inject(SessionService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('asks /api/auth/me once and caches the answer', async () => {
    expect(session.me()).toBeUndefined();
    const first = session.load();
    const second = session.load();
    http.expectOne('/api/auth/me').flush(admin);
    expect(await first).toEqual(admin);
    expect(await second).toEqual(admin);
    expect(session.isAdmin()).toBeTrue();

    expect(await session.load()).toEqual(admin);
    http.expectNone('/api/auth/me');
  });

  it('treats a 401 from /api/auth/me as no session', async () => {
    const p = session.load();
    http.expectOne('/api/auth/me').flush({ error: 'no autenticado' }, { status: 401, statusText: 'Unauthorized' });
    expect(await p).toBeNull();
    expect(session.me()).toBeNull();
    expect(session.isAdmin()).toBeFalse();
  });

  it('does not cache a network failure', async () => {
    const p = session.load();
    http.expectOne('/api/auth/me').error(new ProgressEvent('error'));
    expect(await p).toBeNull();
    expect(session.me()).toBeUndefined();
  });

  it('logs in with the email and password and keeps the user', async () => {
    const p = session.login('ana@example.org', 'una clave muy larga');
    const req = http.expectOne('/api/auth/login');
    expect(req.request.method).toBe('POST');
    expect(req.request.body).toEqual({ email: 'ana@example.org', password: 'una clave muy larga' });
    req.flush(admin);
    expect(await p).toEqual(admin);
    expect(session.isAdmin()).toBeTrue();
  });

  it('rejects a failed login with an ApiError', async () => {
    const p = session.login('ana@example.org', 'mala');
    http.expectOne('/api/auth/login').flush({ error: 'Credenciales inválidas' }, { status: 401, statusText: 'Unauthorized' });
    await expectAsync(p).toBeRejectedWith(jasmine.any(ApiError));
    expect(session.me()).toBeUndefined();
  });

  it('logs out on the server and forgets the user even if the call fails', async () => {
    const p = session.login('ana@example.org', 'una clave muy larga');
    http.expectOne('/api/auth/login').flush(admin);
    await p;

    const out = session.logout();
    const req = http.expectOne('/api/auth/logout');
    expect(req.request.method).toBe('POST');
    req.flush(null, { status: 500, statusText: 'Error' });
    await expectAsync(out).toBeRejected();
    expect(session.me()).toBeNull();
  });
});
