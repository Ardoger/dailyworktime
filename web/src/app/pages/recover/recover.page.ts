import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { NonNullableFormBuilder, ReactiveFormsModule, Validators } from '@angular/forms';
import { RouterLink } from '@angular/router';

import { toApiError } from '../../core/api/api-error';
import { SessionService } from '../../core/auth/session.service';

/**
 * /recuperar: an admin asks for a password recovery link. The answer is the same whether the address belongs to an
 * admin or not, so the page never tells which addresses exist.
 */
@Component({
  selector: 'app-recover-page',
  imports: [ReactiveFormsModule, RouterLink],
  templateUrl: './recover.page.html',
  styleUrl: '../login/login.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class RecoverPage {
  private readonly session = inject(SessionService);

  protected readonly form = inject(NonNullableFormBuilder).group({
    email: ['', [Validators.required, Validators.email]],
  });
  protected readonly busy = signal(false);
  protected readonly sent = signal(false);
  protected readonly error = signal('');

  protected async submit(): Promise<void> {
    if (this.busy()) {
      return;
    }
    if (this.form.invalid) {
      this.error.set('Escribe un correo válido.');
      return;
    }
    this.busy.set(true);
    this.error.set('');
    try {
      await this.session.recoverPassword(this.form.getRawValue().email);
      this.sent.set(true);
    } catch (e: unknown) {
      const err = toApiError(e);
      this.error.set(
        err.status === 429 ? 'Demasiados intentos. Espera un minuto y vuelve a intentarlo.' : err.message,
      );
    } finally {
      this.busy.set(false);
    }
  }
}
