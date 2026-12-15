import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';

import { ApiError } from '../../core/api/api-error';
import { SessionService } from '../../core/auth/session.service';
import { LoginPage } from './login.page';

describe('LoginPage', () => {
  let fixture: ComponentFixture<LoginPage>;
  let el: HTMLElement;
  let login: jasmine.Spy;
  let navigate: jasmine.Spy;

  beforeEach(() => {
    login = jasmine.createSpy('login');
    TestBed.configureTestingModule({
      imports: [LoginPage],
      providers: [provideRouter([]), { provide: SessionService, useValue: { login } }],
    });
    navigate = spyOn(TestBed.inject(Router), 'navigateByUrl').and.resolveTo(true);
    fixture = TestBed.createComponent(LoginPage);
    el = fixture.nativeElement;
    fixture.detectChanges();
  });

  function fill(email: string, password: string): void {
    const set = (sel: string, v: string) => {
      const input = el.querySelector<HTMLInputElement>(sel)!;
      input.value = v;
      input.dispatchEvent(new Event('input'));
    };
    set('#login-email', email);
    set('#login-password', password);
  }

  async function submit(): Promise<void> {
    el.querySelector<HTMLFormElement>('form')!.dispatchEvent(new Event('submit'));
    // Let the async submit handler settle (the session service is a spy resolving at once).
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  }

  it('shows the admin form in Spanish and the Telegram button as coming soon', () => {
    expect(el.querySelector('h1')?.textContent).toContain('Entrar');
    expect(el.querySelector('label[for="login-email"]')?.textContent).toContain('Correo');
    expect(el.querySelector('label[for="login-password"]')?.textContent).toContain('Contraseña');
    expect(el.querySelector<HTMLInputElement>('#login-password')?.type).toBe('password');
    const telegram = Array.from(el.querySelectorAll<HTMLButtonElement>('button')).find((b) => b.textContent?.includes('Telegram'));
    expect(telegram?.disabled).toBeTrue();
    expect(el.textContent).toContain('Próximamente');
  });

  it('asks for both fields before calling the server', async () => {
    await submit();
    expect(login).not.toHaveBeenCalled();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('correo');
  });

  it('signs in and goes to the page it came from', async () => {
    login.and.resolveTo({ role: 'admin', id: 1, email: 'ana@example.org' });
    fixture.componentRef.setInput('volver', '/proximamente/reglas');
    fill('ana@example.org', 'una clave muy larga');
    await submit();
    expect(login).toHaveBeenCalledWith('ana@example.org', 'una clave muy larga');
    expect(navigate).toHaveBeenCalledWith('/proximamente/reglas');
  });

  it('sends an admin to the admin home and an employee to /mi-horario', async () => {
    login.and.resolveTo({ role: 'admin', id: 1 });
    fill('ana@example.org', 'una clave muy larga');
    await submit();
    expect(navigate).toHaveBeenCalledWith('/inicio');

    navigate.calls.reset();
    login.and.resolveTo({ role: 'employee', id: 7 });
    fill('ana@example.org', 'una clave muy larga');
    await submit();
    expect(navigate).toHaveBeenCalledWith('/mi-horario');
  });

  it('never follows a way back to another site', async () => {
    login.and.resolveTo({ role: 'admin', id: 1 });
    fixture.componentRef.setInput('volver', '//evil.example/x');
    fill('ana@example.org', 'una clave muy larga');
    await submit();
    expect(navigate).toHaveBeenCalledWith('/inicio');
  });

  it('shows the generic message on invalid credentials and clears the password', async () => {
    login.and.rejectWith(new ApiError(401, 'x'));
    fill('ana@example.org', 'mala clave');
    await submit();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('Credenciales inválidas.');
    expect(el.querySelector<HTMLInputElement>('#login-password')?.value).toBe('');
    expect(navigate).not.toHaveBeenCalled();
  });

  it('explains the rate limit', async () => {
    login.and.rejectWith(new ApiError(429, 'x'));
    fill('ana@example.org', 'mala clave');
    await submit();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('Demasiados intentos');
  });
});
