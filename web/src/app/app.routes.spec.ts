import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router, provideRouter, withComponentInputBinding } from '@angular/router';

import { AppComponent } from './app.component';
import { routes } from './app.routes';
import { SessionService } from './core/auth/session.service';

describe('routes', () => {
  let fixture: ComponentFixture<AppComponent>;
  let el: HTMLElement;
  let router: Router;

  function signIn(role: 'admin' | 'employee' | null): void {
    const me = role && { role, id: 1 };
    TestBed.configureTestingModule({
      providers: [
        provideRouter(routes, withComponentInputBinding()),
        provideHttpClient(),
        provideHttpClientTesting(),
        {
          provide: SessionService,
          useValue: { load: () => Promise.resolve(me), me: () => me, isAdmin: () => role === 'admin', telegramBot: () => Promise.resolve(null) },
        },
      ],
    });
    router = TestBed.inject(Router);
    fixture = TestBed.createComponent(AppComponent);
    el = fixture.nativeElement;
  }

  async function go(url: string): Promise<string> {
    await router.navigateByUrl(url);
    fixture.detectChanges();
    // routerLinkActive marks the links after the render.
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
    return router.url;
  }

  function hrefs(selector: string): (string | null)[] {
    return Array.from(el.querySelectorAll(selector)).map((a) => a.getAttribute('href'));
  }

  it('opens /sku as the main page of an employee, with Mi horario one tap away', async () => {
    signIn('employee');
    expect(await go('/')).toBe('/sku');
    expect(el.querySelector('app-sku-page')).not.toBeNull();
    expect(el.querySelector('app-sidebar')).toBeNull();
    expect(hrefs('app-employee-nav a')).toEqual(['/sku', '/mi-horario']);
    expect(el.querySelector('app-employee-nav [aria-current="page"]')?.textContent).toContain('SKU');

    expect(await go('/mi-horario')).toBe('/mi-horario');
    expect(el.querySelector('app-employee-nav [aria-current="page"]')?.textContent).toContain('Mi horario');
    expect(await go('/no-existe')).toBe('/sku');
    expect(await go('/admin/reglas')).toBe('/sku');
  });

  it('opens /sku as the main page of an admin, inside the admin layout', async () => {
    signIn('admin');
    expect(await go('/')).toBe('/sku');
    expect(el.querySelector('app-sku-page')).not.toBeNull();
    expect(el.querySelector('app-employee-nav')).toBeNull();
    expect(hrefs('app-sidebar .nav a').slice(0, 2)).toEqual(['/sku', '/inicio']);
    expect(await go('/inicio')).toBe('/inicio');
  });

  it('binds the SKU of the path in the form that adds it', async () => {
    signIn('employee');
    await go('/sku/agregar/517262');
    expect(el.querySelector<HTMLInputElement>('#add-sku')?.value).toBe('517262');
  });

  it('opens an empty form to add a SKU when the path brings none', async () => {
    signIn('employee');
    expect(await go('/sku/agregar')).toBe('/sku/agregar');
    expect(el.querySelector<HTMLInputElement>('#add-sku')?.value).toBe('');
    expect(el.querySelector('[role="alert"]')).toBeNull();
  });

  it('asks a visitor to sign in and remembers the SKU', async () => {
    signIn(null);
    await go('/sku?q=517262');
    expect(router.parseUrl(router.url).queryParams).toEqual({ volver: '/sku?q=517262' });
    expect(el.querySelector('app-login-page')).not.toBeNull();
    expect(el.querySelector('app-employee-nav')).toBeNull();
  });
});
