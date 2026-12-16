import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';

import { ApiError } from '../../core/api/api-error';
import { SessionService } from '../../core/auth/session.service';
import { LoginPage, TELEGRAM_WIDGET_SRC } from './login.page';

/** The global the widget's data-onauth calls. */
type AuthWindow = Window & { dwtTelegramAuth?: (user: Record<string, string | number>) => void };

describe('LoginPage', () => {
  let fixture: ComponentFixture<LoginPage>;
  let el: HTMLElement;
  let login: jasmine.Spy;
  let loginTelegram: jasmine.Spy;
  let telegramBot: jasmine.Spy;
  let navigate: jasmine.Spy;

  /** A script that loads nothing from the network in place of telegram.org's. */
  const fakeWidgetSrc = 'data:text/javascript,';

  async function create(bot: string): Promise<void> {
    telegramBot.and.resolveTo(bot);
    fixture = TestBed.createComponent(LoginPage);
    el = fixture.nativeElement;
    fixture.detectChanges();
    // Let the bot name arrive, then render the widget host and run the effect that mounts the script.
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
  }

  beforeEach(async () => {
    login = jasmine.createSpy('login');
    loginTelegram = jasmine.createSpy('loginTelegram');
    telegramBot = jasmine.createSpy('telegramBot');
    TestBed.configureTestingModule({
      imports: [LoginPage],
      providers: [
        provideRouter([]),
        { provide: SessionService, useValue: { login, loginTelegram, telegramBot } },
        { provide: TELEGRAM_WIDGET_SRC, useValue: fakeWidgetSrc },
      ],
    });
    navigate = spyOn(TestBed.inject(Router), 'navigateByUrl').and.resolveTo(true);
    await create('dwt_horarios_bot');
  });

  afterEach(() => fixture.destroy());

  async function signInWithTelegram(user: Record<string, string | number>): Promise<void> {
    (window as AuthWindow).dwtTelegramAuth!(user);
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  }

  const telegramUser = { id: 555, first_name: 'Lola', username: 'lola_p', auth_date: 1797336000, hash: 'ab12' };

  it('mounts the official Telegram widget with the bot name and the data-onauth callback', () => {
    const script = el.querySelector<HTMLScriptElement>('[data-testid="telegram-widget"] script');
    expect(script).not.toBeNull();
    expect(script!.src).toBe(fakeWidgetSrc);
    expect(script!.getAttribute('data-telegram-login')).toBe('dwt_horarios_bot');
    expect(script!.getAttribute('data-onauth')).toBe('dwtTelegramAuth(user)');
    expect(typeof (window as AuthWindow).dwtTelegramAuth).toBe('function');
    expect(el.textContent).toContain('Colaboradores');
  });

  it('uses the telegram.org widget script by default', () => {
    TestBed.resetTestingModule();
    expect(TestBed.inject(TELEGRAM_WIDGET_SRC)).toBe('https://telegram.org/js/telegram-widget.js?22');
  });

  it('sends the widget answer to the server as it came and goes to /mi-horario', async () => {
    loginTelegram.and.resolveTo({ role: 'employee', id: 7, name: 'Lola' });
    await signInWithTelegram(telegramUser);
    expect(loginTelegram).toHaveBeenCalledWith(telegramUser);
    expect(navigate).toHaveBeenCalledWith('/mi-horario');
  });

  it('explains how to link the account when the server answers 403', async () => {
    loginTelegram.and.rejectWith(new ApiError(403, 'x'));
    await signInWithTelegram(telegramUser);
    expect(el.querySelector('.telegram [role="alert"]')?.textContent).toContain('/vincular');
    expect(navigate).not.toHaveBeenCalled();
  });

  it('reports an answer the server could not verify', async () => {
    loginTelegram.and.rejectWith(new ApiError(401, 'x'));
    await signInWithTelegram(telegramUser);
    expect(el.querySelector('.telegram [role="alert"]')?.textContent).toContain('No se pudo comprobar');
  });

  it('hides the widget when the server has no bot', async () => {
    fixture.destroy();
    await create('');
    expect(el.querySelector('[data-testid="telegram-widget"]')).toBeNull();
    expect(el.querySelector('script')).toBeNull();
    expect(el.textContent).toContain('no está disponible');
  });

  it('removes the global callback when the page goes away', () => {
    fixture.destroy();
    expect((window as AuthWindow).dwtTelegramAuth).toBeUndefined();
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

  it('shows the admin form in Spanish', () => {
    expect(el.querySelector('h1')?.textContent).toContain('Entrar');
    expect(el.querySelector('label[for="login-email"]')?.textContent).toContain('Correo');
    expect(el.querySelector('label[for="login-password"]')?.textContent).toContain('Contraseña');
    expect(el.querySelector<HTMLInputElement>('#login-password')?.type).toBe('password');
  });

  it('links to the password recovery', () => {
    const link = el.querySelector<HTMLAnchorElement>('[data-testid="recover-link"]');
    expect(link?.getAttribute('href')).toBe('/recuperar');
    expect(link?.textContent).toContain('¿Olvidaste tu contraseña?');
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
