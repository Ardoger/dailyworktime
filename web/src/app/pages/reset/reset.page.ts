import { Location } from '@angular/common';
import { ChangeDetectionStrategy, Component, DestroyRef, OnInit, inject, input, signal } from '@angular/core';
import { NonNullableFormBuilder, ReactiveFormsModule, Validators } from '@angular/forms';
import { Meta } from '@angular/platform-browser';
import { RouterLink } from '@angular/router';

import { toApiError } from '../../core/api/api-error';
import { SessionService } from '../../core/auth/session.service';

/** The shortest password the server accepts (auth.MinPasswordLen). */
const MIN_LENGTH = 12;

/** The body of a 400 from /api/auth/reset. */
interface ResetErrorBody {
  error?: { code?: string; message?: string };
}

/**
 * /restablecer?token=…: sets a new admin password with the e-mailed link. The token lives only in memory: it is never
 * stored, and it is taken out of the address bar at once. The server sends Referrer-Policy: no-referrer for this page
 * and the page adds the matching meta tag, so the token never leaves in a Referer header.
 */
@Component({
  selector: 'app-reset-page',
  imports: [ReactiveFormsModule, RouterLink],
  templateUrl: './reset.page.html',
  styleUrl: '../login/login.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ResetPage implements OnInit {
  private readonly session = inject(SessionService);
  private readonly location = inject(Location);
  private readonly meta = inject(Meta);

  /** ?token= of the link, bound by the router. */
  readonly token = input<string>('');

  private linkToken = '';

  protected readonly form = inject(NonNullableFormBuilder).group({
    password: ['', [Validators.required, Validators.minLength(MIN_LENGTH)]],
    confirm: ['', Validators.required],
  });
  protected readonly minLength = MIN_LENGTH;
  protected readonly busy = signal(false);
  protected readonly done = signal(false);
  protected readonly error = signal('');
  /** The link is missing, expired, used or replaced: only a new one helps. */
  protected readonly linkInvalid = signal(false);

  constructor() {
    this.meta.updateTag({ name: 'referrer', content: 'no-referrer' });
    inject(DestroyRef).onDestroy(() => this.meta.removeTag('name="referrer"'));
  }

  ngOnInit(): void {
    this.linkToken = this.token() ?? '';
    if (this.linkToken) {
      this.location.replaceState('/restablecer');
    } else {
      this.linkInvalid.set(true);
    }
  }

  protected async submit(): Promise<void> {
    if (this.busy()) {
      return;
    }
    const { password, confirm } = this.form.getRawValue();
    if ([...password].length < MIN_LENGTH) {
      this.error.set(`La contraseña debe tener al menos ${MIN_LENGTH} caracteres.`);
      return;
    }
    if (password !== confirm) {
      this.error.set('Las contraseñas no coinciden.');
      return;
    }
    this.busy.set(true);
    this.error.set('');
    try {
      await this.session.resetPassword(this.linkToken, password);
      this.linkToken = '';
      this.done.set(true);
    } catch (e: unknown) {
      const err = toApiError(e);
      const body = (err.body ?? {}) as ResetErrorBody;
      if (err.status === 400 && body.error?.code === 'invalid_link') {
        this.linkToken = '';
        this.linkInvalid.set(true);
      } else if (err.status === 400 && body.error?.code === 'weak_password' && body.error.message) {
        this.error.set(body.error.message);
      } else if (err.status === 429) {
        this.error.set('Demasiados intentos. Espera un minuto y vuelve a intentarlo.');
      } else {
        this.error.set(err.message);
      }
    } finally {
      this.form.reset();
      this.busy.set(false);
    }
  }
}
