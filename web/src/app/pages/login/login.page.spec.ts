import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';

import { ApiError } from '../../core/api/api-error';
import { SessionService } from '../../core/auth/session.service';
import { LoginPage, TELEGRAM_WIDGET_SRC } from './login.page';

type AuthUser = Record<string, string | number> | false;
type AuthCallback = (user: AuthUser) => void;
/** What telegram-widget.js defines; the tests put a fake in its place. */
type TelegramWindow = Window & {
  Telegram?: { Login?: { auth: (options: { bot_id: number; request_access?: string }, cb: AuthCallback) => void } };
};

describe('LoginPage', () => {
  let fixture: ComponentFixture<LoginPage>;
  let el: HTMLElement;
  let login: jasmine.Spy;
  let loginTelegram: jasmine.Spy;
  let telegramBot: jasmine.Spy;
  let navigate: jasmine.Spy;
  let auth: jasmine.Spy;

  /** A script that loads nothing from the network in place of telegram.org's. */
  const fakeWidgetSrc = 'data:text/javascript,';
  const bot = { username: 'dwt_horarios_bot', id: 4242 };

  async function create(withBot: typeof bot | null): Promise<void> {
    telegramBot.and.resolveTo(withBot);
    fixture = TestBed.createComponent(LoginPage);
    el = fixture.nativeElement;
    fixture.detectChanges();
    // Let the bot arrive, then render the button and run the effect that loads the script.
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
  }

  function telegramScripts(): HTMLScriptElement[] {
    return Array.from(document.querySelectorAll<HTMLScriptElement>('script[data-dwt-telegram]'));
  }

  beforeEach(async () => {
    login = jasmine.createSpy('login');
    loginTelegram = jasmine.createSpy('loginTelegram');
    telegramBot = jasmine.createSpy('telegramBot');
    auth = jasmine.createSpy('auth');
    (window as TelegramWindow).Telegram = { Login: { auth } };
    TestBed.configureTestingModule({
      imports: [LoginPage],
      providers: [
        provideRouter([]),
        { provide: SessionService, useValue: { login, loginTelegram, telegramBot } },
        { provide: TELEGRAM_WIDGET_SRC, useValue: fakeWidgetSrc },
      ],
    });
    navigate = spyOn(TestBed.inject(Router), 'navigateByUrl').and.resolveTo(true);
    await create(bot);
  });

  afterEach(() => {
    fixture.destroy();
    delete (window as TelegramWindow).Telegram;
    telegramScripts().forEach((s) => s.remove());
  });

  function telegramButton(): HTMLButtonElement {
    return el.querySelector<HTMLButtonElement>('[data-testid="telegram-login"]')!;
  }

  /** Clicks our button and answers Telegram's popup with user. */
  async function signInWithTelegram(user: AuthUser): Promise<void> {
    auth.and.callFake((_options: unknown, cb: AuthCallback) => cb(user));
    telegramButton().click();
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  }

  const telegramUser = { id: 555, first_name: 'Lola', username: 'lola_p', auth_date: 1797336000, hash: 'ab12' };

  it('draws its own Telegram button and calls Telegram.Login.auth with the bot id', () => {
    expect(el.textContent).toContain('Colaboradores');
    const button = telegramButton();
    expect(button.textContent).toContain('Entrar con Telegram');
    expect(button.disabled).toBeFalse();
    button.click();
    expect(auth).toHaveBeenCalledOnceWith({ bot_id: 4242, request_access: 'write' }, jasmine.any(Function));
  });

  it('never hands the script a data-onauth to evaluate', async () => {
    delete (window as TelegramWindow).Telegram;
    telegramScripts().forEach((s) => s.remove());
    fixture.destroy();
    await create(bot);
    const scripts = telegramScripts();
    expect(scripts.length).toBe(1);
    expect(scripts[0].src).toBe(fakeWidgetSrc);
    for (const name of scripts[0].getAttributeNames()) {
      expect(['src', 'async', 'data-dwt-telegram']).toContain(name);
    }
    expect(document.querySelector('script[data-onauth], script[data-telegram-login]')).toBeNull();
    expect(el.querySelector('iframe')).toBeNull();
    // Until the script defines Telegram.Login the button waits.
    expect(telegramButton().disabled).toBeTrue();
  });

  it('adds the script once even if the page opens again', async () => {
    delete (window as TelegramWindow).Telegram;
    fixture.destroy();
    await create(bot);
    fixture.destroy();
    await create(bot);
    expect(telegramScripts().length).toBe(1);
  });

  it('uses the telegram.org widget script by default', () => {
    TestBed.resetTestingModule();
    expect(TestBed.inject(TELEGRAM_WIDGET_SRC)).toBe('https://telegram.org/js/telegram-widget.js?22');
  });

  it('says so when the Telegram popup is closed without signing in', async () => {
    await signInWithTelegram(false);
    expect(loginTelegram).not.toHaveBeenCalled();
    expect(el.querySelector('.telegram [role="alert"]')?.textContent).toContain('No se completó');
  });

  it('sends the widget answer to the server as it came and goes to /sku', async () => {
    loginTelegram.and.resolveTo({ role: 'employee', id: 7, name: 'Lola' });
    await signInWithTelegram(telegramUser);
    expect(loginTelegram).toHaveBeenCalledWith(telegramUser);
    expect(navigate).toHaveBeenCalledWith('/sku');
  });

  it('takes an employee back to the page they came from, never to another site', async () => {
    loginTelegram.and.resolveTo({ role: 'employee', id: 7 });
    fixture.componentRef.setInput('volver', '/mi-horario');
    await signInWithTelegram(telegramUser);
    expect(navigate).toHaveBeenCalledWith('/mi-horario');

    navigate.calls.reset();
    fixture.componentRef.setInput('volver', '//evil.example/x');
    await signInWithTelegram(telegramUser);
    expect(navigate).toHaveBeenCalledOnceWith('/sku');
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

  it('hides the Telegram button when the server has no bot', async () => {
    fixture.destroy();
    telegramScripts().forEach((s) => s.remove());
    await create(null);
    expect(el.querySelector('[data-testid="telegram-login"]')).toBeNull();
    expect(telegramScripts().length).toBe(0);
    expect(el.textContent).toContain('no está disponible');
  });

  it('ignores an answer that arrives after the page went away', () => {
    let late: AuthCallback | undefined;
    auth.and.callFake((_options: unknown, cb: AuthCallback) => (late = cb));
    telegramButton().click();
    fixture.destroy();
    late!(telegramUser);
    expect(loginTelegram).not.toHaveBeenCalled();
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

  it('sends an admin to /sku', async () => {
    login.and.resolveTo({ role: 'admin', id: 1 });
    fill('ana@example.org', 'una clave muy larga');
    await submit();
    expect(navigate).toHaveBeenCalledWith('/sku');
  });

  it('never follows a way back to another site', async () => {
    login.and.resolveTo({ role: 'admin', id: 1 });
    fixture.componentRef.setInput('volver', '//evil.example/x');
    fill('ana@example.org', 'una clave muy larga');
    await submit();
    expect(navigate).toHaveBeenCalledWith('/sku');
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
