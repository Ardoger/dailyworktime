import { HttpClient, provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';

import { SessionService } from './session.service';
import { unauthorizedInterceptor } from './unauthorized.interceptor';

describe('unauthorizedInterceptor', () => {
  let http: HttpClient;
  let backend: HttpTestingController;
  let router: Router;
  let session: SessionService;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        provideHttpClient(withInterceptors([unauthorizedInterceptor])),
        provideHttpClientTesting(),
      ],
    });
    http = TestBed.inject(HttpClient);
    backend = TestBed.inject(HttpTestingController);
    router = TestBed.inject(Router);
    session = TestBed.inject(SessionService);
    spyOn(router, 'navigate').and.resolveTo(true);
    spyOn(session, 'clear').and.callThrough();
  });

  afterEach(() => backend.verify());

  function call(url: string, status: number): unknown {
    let caught: unknown;
    http.get(url).subscribe({ error: (e: unknown) => (caught = e) });
    backend.expectOne(url).flush({ error: 'x' }, { status, statusText: 'x' });
    return caught;
  }

  it('sends the user to /entrar on a 401 and still reports the error', () => {
    const err = call('/api/admin/uploads', 401);
    expect(err).toBeTruthy();
    expect(session.clear).toHaveBeenCalled();
    expect(router.navigate).toHaveBeenCalledWith(['/entrar'], jasmine.objectContaining({ queryParams: { volver: '/' } }));
  });

  it('leaves other errors alone', () => {
    call('/api/admin/uploads', 403);
    call('/api/admin/uploads', 500);
    expect(router.navigate).not.toHaveBeenCalled();
    expect(session.clear).not.toHaveBeenCalled();
  });

  it('leaves the 401 of the auth endpoints to their callers', () => {
    call('/api/auth/login', 401);
    call('/api/auth/me', 401);
    expect(router.navigate).not.toHaveBeenCalled();
  });
});
