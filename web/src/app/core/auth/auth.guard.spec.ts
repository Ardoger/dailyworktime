import { TestBed } from '@angular/core/testing';
import { ActivatedRouteSnapshot, Router, RouterStateSnapshot, UrlTree, provideRouter } from '@angular/router';

import { authGuard } from './auth.guard';
import { SessionService } from './session.service';

describe('authGuard', () => {
  let load: jasmine.Spy;

  beforeEach(() => {
    load = jasmine.createSpy('load');
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: SessionService, useValue: { load } }],
    });
  });

  function run(url: string): Promise<boolean | UrlTree> {
    return TestBed.runInInjectionContext(
      () => authGuard({} as ActivatedRouteSnapshot, { url } as RouterStateSnapshot) as Promise<boolean | UrlTree>,
    );
  }

  it('lets employees and admins through', async () => {
    load.and.resolveTo({ role: 'employee', id: 7 });
    expect(await run('/sku')).toBeTrue();
    load.and.resolveTo({ role: 'admin', id: 1 });
    expect(await run('/sku')).toBeTrue();
  });

  it('sends a visitor without session to /entrar with the way back', async () => {
    load.and.resolveTo(null);
    const result = await run('/sku?q=123');
    expect(result).toBeInstanceOf(UrlTree);
    expect((result as UrlTree).queryParams).toEqual({ volver: '/sku?q=123' });
    expect(TestBed.inject(Router).serializeUrl(result as UrlTree)).toMatch(/^\/entrar\?volver=/);
  });
});
