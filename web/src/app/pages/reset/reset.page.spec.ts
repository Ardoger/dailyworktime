import { Location } from '@angular/common';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { ApiError } from '../../core/api/api-error';
import { SessionService } from '../../core/auth/session.service';
import { ResetPage } from './reset.page';

describe('ResetPage', () => {
  let fixture: ComponentFixture<ResetPage>;
  let el: HTMLElement;
  let resetPassword: jasmine.Spy;
  let replaceState: jasmine.Spy;
  let setItem: jasmine.Spy;

  // Shaped like a link token (43 base64url characters), built so no literal sits in the source.
  const linkToken = 'Ab'.repeat(21) + 'c';
  const phrase = ['una', 'clave', 'nueva', 'y', 'larga'].join(' ');

  function create(token: string): void {
    fixture = TestBed.createComponent(ResetPage);
    el = fixture.nativeElement;
    fixture.componentRef.setInput('token', token);
    fixture.detectChanges();
  }

  beforeEach(() => {
    resetPassword = jasmine.createSpy('resetPassword');
    TestBed.configureTestingModule({
      imports: [ResetPage],
      providers: [provideRouter([]), { provide: SessionService, useValue: { resetPassword } }],
    });
    replaceState = spyOn(TestBed.inject(Location), 'replaceState');
    setItem = spyOn(Storage.prototype, 'setItem').and.callThrough();
  });

  afterEach(() => fixture.destroy());

  function fill(password: string, confirm: string): void {
    const set = (sel: string, v: string) => {
      const input = el.querySelector<HTMLInputElement>(sel)!;
      input.value = v;
      input.dispatchEvent(new Event('input'));
    };
    set('#reset-password', password);
    set('#reset-confirm', confirm);
  }

  async function submit(): Promise<void> {
    el.querySelector<HTMLFormElement>('form')!.dispatchEvent(new Event('submit'));
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  }

  it('takes the token out of the address bar and keeps it out of storage', () => {
    create(linkToken);
    expect(replaceState).toHaveBeenCalledWith('/restablecer');
    expect(setItem).not.toHaveBeenCalled();
    expect(JSON.stringify({ ...localStorage, ...sessionStorage })).not.toContain(linkToken);
  });

  it('asks the browser to send no referrer while the page is open', () => {
    create(linkToken);
    expect(document.querySelector('meta[name="referrer"]')?.getAttribute('content')).toBe('no-referrer');
    fixture.destroy();
    expect(document.querySelector('meta[name="referrer"]')).toBeNull();
  });

  it('shows the form in Spanish', () => {
    create(linkToken);
    expect(el.querySelector('h1')?.textContent).toContain('Nueva contraseña');
    expect(el.querySelector('label[for="reset-password"]')?.textContent).toContain('Contraseña nueva');
    expect(el.querySelector<HTMLInputElement>('#reset-password')?.type).toBe('password');
    expect(el.querySelector<HTMLInputElement>('#reset-confirm')?.autocomplete).toBe('new-password');
  });

  it('checks the length and the confirmation before calling the server', async () => {
    create(linkToken);
    fill('corta', 'corta');
    await submit();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('al menos 12 caracteres');
    fill(phrase, phrase + 'x');
    await submit();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('no coinciden');
    expect(resetPassword).not.toHaveBeenCalled();
  });

  it('sends the token and the password and confirms the change', async () => {
    resetPassword.and.resolveTo(undefined);
    create(linkToken);
    fill(phrase, phrase);
    await submit();
    expect(resetPassword).toHaveBeenCalledWith(linkToken, phrase);
    expect(el.querySelector('[role="status"]')?.textContent).toContain('Contraseña actualizada');
    expect(el.querySelector('a[href="/entrar"]')).not.toBeNull();
    expect(setItem).not.toHaveBeenCalled();
  });

  it('offers a new link when the server says the link does not work', async () => {
    resetPassword.and.rejectWith(new ApiError(400, 'x', 'invalid_link', { error: { code: 'invalid_link', message: 'm' } }));
    create(linkToken);
    fill(phrase, phrase);
    await submit();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('no es válido o ya venció');
    expect(el.querySelector('a[href="/recuperar"]')).not.toBeNull();
    expect(el.querySelector('form')).toBeNull();
  });

  it('shows the password policy message of the server', async () => {
    const message = 'Esa contraseña es demasiado común o fácil de adivinar. Elige otra.';
    resetPassword.and.rejectWith(new ApiError(400, 'x', 'weak_password', { error: { code: 'weak_password', message } }));
    create(linkToken);
    fill(phrase, phrase);
    await submit();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain(message);
    expect(el.querySelector('form')).not.toBeNull();
  });

  it('explains the rate limit', async () => {
    resetPassword.and.rejectWith(new ApiError(429, 'x'));
    create(linkToken);
    fill(phrase, phrase);
    await submit();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('Demasiados intentos');
  });

  it('says the link is missing when there is no token', () => {
    create('');
    expect(replaceState).not.toHaveBeenCalled();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('no es válido');
  });
});
