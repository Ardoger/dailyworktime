import { TestBed } from '@angular/core/testing';
import { ActivatedRouteSnapshot, Router, RouterStateSnapshot, UrlTree, provideRouter } from '@angular/router';

import { employeeGuard } from './employee.guard';
import { SessionService } from './session.service';

describe('employeeGuard', () => {
  let load: jasmine.Spy;

  beforeEach(() => {
    load = jasmine.createSpy('load');
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: SessionService, useValue: { load } }],
    });
  });

  function run(url: string): Promise<boolean | UrlTree> {
    return TestBed.runInInjectionContext(
      () => employeeGuard({} as ActivatedRouteSnapshot, { url } as RouterStateSnapshot) as Promise<boolean | UrlTree>,
    );
  }

  it('lets an employee through', async () => {
    load.and.resolveTo({ role: 'employee', id: 7 });
    expect(await run('/mi-horario')).toBeTrue();
  });

  it('sends a visitor without session to /entrar with the way back', async () => {
    load.and.resolveTo(null);
    const result = await run('/mi-horario');
    expect(TestBed.inject(Router).serializeUrl(result as UrlTree)).toBe('/entrar?volver=%2Fmi-horario');
  });

  it('sends an admin to the admin home', async () => {
    load.and.resolveTo({ role: 'admin', id: 1 });
    const result = await run('/mi-horario');
    expect(TestBed.inject(Router).serializeUrl(result as UrlTree)).toBe('/inicio');
  });
});
