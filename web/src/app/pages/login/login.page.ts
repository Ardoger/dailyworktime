import { ChangeDetectionStrategy, Component, inject, input, signal } from '@angular/core';
import { NonNullableFormBuilder, ReactiveFormsModule, Validators } from '@angular/forms';
import { Router } from '@angular/router';

import { toApiError } from '../../core/api/api-error';
import { SessionService } from '../../core/auth/session.service';

/** Only local paths are followed after signing in, so ?volver= cannot send the user to another site. */
function safeReturn(url: string, home: string): string {
  if (!url.startsWith('/') || url.startsWith('//') || url.startsWith('/\\') || url.startsWith('/entrar')) {
    return home;
  }
  return url;
}

/** /entrar: admin sign-in; each role lands on its own home. Employees will sign in with Telegram (F5). */
@Component({
  selector: 'app-login-page',
  imports: [ReactiveFormsModule],
  templateUrl: './login.page.html',
  styleUrl: './login.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class LoginPage {
  private readonly session = inject(SessionService);
  private readonly router = inject(Router);

  /** Where to go after signing in (?volver=, bound by the router). */
  readonly volver = input<string>('');

  protected readonly form = inject(NonNullableFormBuilder).group({
    email: ['', [Validators.required, Validators.email]],
    password: ['', Validators.required],
  });
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  protected async submit(): Promise<void> {
    if (this.busy()) {
      return;
    }
    if (this.form.invalid) {
      this.form.markAllAsTouched();
      this.error.set('Escribe tu correo y tu contraseña.');
      return;
    }
    this.busy.set(true);
    this.error.set('');
    const { email, password } = this.form.getRawValue();
    try {
      const me = await this.session.login(email, password);
      await this.router.navigateByUrl(safeReturn(this.volver() ?? '', me.role === 'employee' ? '/mi-horario' : '/inicio'));
    } catch (e: unknown) {
      const err = toApiError(e);
      if (err.status === 401) {
        this.error.set('Credenciales inválidas.');
      } else if (err.status === 429) {
        this.error.set('Demasiados intentos. Espera un minuto y vuelve a intentarlo.');
      } else {
        this.error.set(err.message);
      }
      this.form.controls.password.reset();
    } finally {
      this.busy.set(false);
    }
  }
}
