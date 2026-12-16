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

  it('asks for a recovery link with only the email', async () => {
    const p = session.recoverPassword('ana@example.org');
    const req = http.expectOne('/api/auth/recover');
    expect(req.request.method).toBe('POST');
    expect(req.request.body).toEqual({ email: 'ana@example.org' });
    req.flush({ message: 'ok' });
    await expectAsync(p).toBeResolved();
  });

  it('resets the password with the link token and forgets the local session', async () => {
    const load = session.load();
    http.expectOne('/api/auth/me').flush(admin);
    await load;
    const p = session.resetPassword('tok', 'una clave nueva y larga');
    const req = http.expectOne('/api/auth/reset');
    expect(req.request.method).toBe('POST');
    expect(req.request.body).toEqual({ token: 'tok', password: 'una clave nueva y larga' });
    req.flush({ message: 'ok' });
    await p;
    expect(session.me()).toBeNull();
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

  it('asks the server for the bot of the Telegram sign-in and hides it on failure', async () => {
    const p = session.telegramBot();
    http.expectOne('/api/auth/telegram').flush({ botUsername: 'dwt_horarios_bot', botId: 4242 });
    expect(await p).toEqual({ username: 'dwt_horarios_bot', id: 4242 });

    const off = session.telegramBot();
    http.expectOne('/api/auth/telegram').flush({ botUsername: '' });
    expect(await off).toBeNull();

    const failed = session.telegramBot();
    http.expectOne('/api/auth/telegram').error(new ProgressEvent('error'));
    expect(await failed).toBeNull();
  });

  it('posts the Telegram widget answer unchanged and keeps the employee', async () => {
    const answer = { id: 555, first_name: 'Lola', auth_date: 1797336000, hash: 'ab12' };
    const p = session.loginTelegram(answer);
    const req = http.expectOne('/api/auth/telegram');
    expect(req.request.method).toBe('POST');
    expect(req.request.body).toEqual(answer);
    req.flush({ role: 'employee', id: 7 });
    expect((await p).role).toBe('employee');
    expect(session.me()?.role).toBe('employee');
    expect(session.isAdmin()).toBeFalse();
  });

  it('rejects a Telegram answer without an approved link with an ApiError 403', async () => {
    const p = session.loginTelegram({ id: 1, hash: '00' });
    http.expectOne('/api/auth/telegram').flush({ error: 'no vinculada' }, { status: 403, statusText: 'Forbidden' });
    await expectAsync(p).toBeRejectedWith(jasmine.objectContaining({ status: 403 }));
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

  it('deletes the cached schedule of the service worker on logout', async () => {
    const name = 'ngsw:/:data:cache:my-schedule:cache';
    await caches.open(name);
    const out = session.logout();
    http.expectOne('/api/auth/logout').flush(null);
    await out;
    expect(await caches.keys()).not.toContain(name);
  });
});
