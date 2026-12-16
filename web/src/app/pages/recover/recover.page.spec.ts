import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { ApiError } from '../../core/api/api-error';
import { SessionService } from '../../core/auth/session.service';
import { RecoverPage } from './recover.page';

describe('RecoverPage', () => {
  let fixture: ComponentFixture<RecoverPage>;
  let el: HTMLElement;
  let recoverPassword: jasmine.Spy;

  beforeEach(() => {
    recoverPassword = jasmine.createSpy('recoverPassword');
    TestBed.configureTestingModule({
      imports: [RecoverPage],
      providers: [provideRouter([]), { provide: SessionService, useValue: { recoverPassword } }],
    });
    fixture = TestBed.createComponent(RecoverPage);
    el = fixture.nativeElement;
    fixture.detectChanges();
  });

  function fill(email: string): void {
    const input = el.querySelector<HTMLInputElement>('#recover-email')!;
    input.value = email;
    input.dispatchEvent(new Event('input'));
  }

  async function submit(): Promise<void> {
    el.querySelector<HTMLFormElement>('form')!.dispatchEvent(new Event('submit'));
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  }

  it('shows the form in Spanish with a way back to /entrar', () => {
    expect(el.querySelector('h1')?.textContent).toContain('Recuperar contraseña');
    expect(el.querySelector('label[for="recover-email"]')?.textContent).toContain('Correo');
    expect(el.querySelector('a[href="/entrar"]')).not.toBeNull();
  });

  it('asks for a valid email before calling the server', async () => {
    fill('no es un correo');
    await submit();
    expect(recoverPassword).not.toHaveBeenCalled();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('correo válido');
  });

  it('shows the same generic message after sending, without saying whether the account exists', async () => {
    recoverPassword.and.resolveTo(undefined);
    fill('ana@example.org');
    await submit();
    expect(recoverPassword).toHaveBeenCalledWith('ana@example.org');
    const status = el.querySelector('[role="status"]')?.textContent ?? '';
    expect(status).toContain('Si la cuenta existe');
    expect(status).toContain('30 minutos');
    expect(el.querySelector('form')).toBeNull();
  });

  it('explains the rate limit', async () => {
    recoverPassword.and.rejectWith(new ApiError(429, 'x'));
    fill('ana@example.org');
    await submit();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('Demasiados intentos');
    expect(el.querySelector('form')).not.toBeNull();
  });

  it('keeps nothing in localStorage', async () => {
    const setItem = spyOn(Storage.prototype, 'setItem').and.callThrough();
    recoverPassword.and.resolveTo(undefined);
    fill('ana@example.org');
    await submit();
    expect(setItem).not.toHaveBeenCalled();
  });
});
