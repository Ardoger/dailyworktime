import { TestBed } from '@angular/core/testing';
import { ActivatedRouteSnapshot, Router, RouterStateSnapshot, UrlTree, provideRouter } from '@angular/router';

import { adminGuard } from './admin.guard';
import { SessionService } from './session.service';

describe('adminGuard', () => {
  let load: jasmine.Spy;

  beforeEach(() => {
    load = jasmine.createSpy('load');
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: SessionService, useValue: { load } }],
    });
  });

  function run(url: string): Promise<boolean | UrlTree> {
    return TestBed.runInInjectionContext(
      () => adminGuard({} as ActivatedRouteSnapshot, { url } as RouterStateSnapshot) as Promise<boolean | UrlTree>,
    );
  }

  it('lets an admin through', async () => {
    load.and.resolveTo({ role: 'admin', id: 1, email: 'ana@example.org' });
    expect(await run('/inicio')).toBeTrue();
  });

  it('sends a visitor without session to /entrar with the way back', async () => {
    load.and.resolveTo(null);
    const result = await run('/proximamente/reglas');
    expect(result).toBeInstanceOf(UrlTree);
    expect(TestBed.inject(Router).serializeUrl(result as UrlTree)).toBe('/entrar?volver=%2Fproximamente%2Freglas');
  });

  it('does not let an employee into the admin pages: sends them to /sku', async () => {
    load.and.resolveTo({ role: 'employee', id: 7 });
    const result = await run('/inicio');
    expect(result).toBeInstanceOf(UrlTree);
    expect(TestBed.inject(Router).serializeUrl(result as UrlTree)).toBe('/sku');
  });
});
