import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  InjectionToken,
  effect,
  inject,
  input,
  signal,
  viewChild,
} from '@angular/core';
import { NonNullableFormBuilder, ReactiveFormsModule, Validators } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';

import { toApiError } from '../../core/api/api-error';
import { SessionService, TelegramAuthData } from '../../core/auth/session.service';

/** The official Telegram Login Widget script; the CSP allows exactly this origin (and its oauth.telegram.org iframe). */
export const TELEGRAM_WIDGET_SRC = new InjectionToken<string>('TELEGRAM_WIDGET_SRC', {
  providedIn: 'root',
  factory: () => 'https://telegram.org/js/telegram-widget.js?22',
});

/** The global function the widget's data-onauth calls with the signed user object. */
const AUTH_CALLBACK = 'dwtTelegramAuth';

type TelegramWindow = Window & { [AUTH_CALLBACK]?: (user: TelegramAuthData) => void };

/** Only local paths are followed after signing in, so ?volver= cannot send the user to another site. */
function safeReturn(url: string, home: string): string {
  if (!url.startsWith('/') || url.startsWith('//') || url.startsWith('/\\') || url.startsWith('/entrar')) {
    return home;
  }
  return url;
}

/** /entrar: employees sign in with the Telegram Login Widget, admins with email and password; each lands on its home. */
@Component({
  selector: 'app-login-page',
  imports: [ReactiveFormsModule, RouterLink],
  templateUrl: './login.page.html',
  styleUrl: './login.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class LoginPage {
  private readonly session = inject(SessionService);
  private readonly router = inject(Router);
  private readonly widgetSrc = inject(TELEGRAM_WIDGET_SRC);
  private readonly widgetHost = viewChild<ElementRef<HTMLElement>>('telegramWidget');

  /** Where to go after signing in (?volver=, bound by the router). */
  readonly volver = input<string>('');

  protected readonly form = inject(NonNullableFormBuilder).group({
    email: ['', [Validators.required, Validators.email]],
    password: ['', Validators.required],
  });
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  /** The bot of the widget; '' hides it (no bot on the server). undefined while asking. */
  protected readonly telegramBot = signal<string | undefined>(undefined);
  protected readonly telegramBusy = signal(false);
  protected readonly telegramError = signal('');

  constructor() {
    void this.session.telegramBot().then((bot) => this.telegramBot.set(bot));
    effect(() => {
      const host = this.widgetHost();
      const bot = this.telegramBot();
      if (host && bot) {
        this.mountWidget(host.nativeElement, bot);
      }
    });
    inject(DestroyRef).onDestroy(() => delete (window as TelegramWindow)[AUTH_CALLBACK]);
  }

  /** Adds the official widget script: it draws the button in an iframe and calls data-onauth with the signed user. */
  private mountWidget(host: HTMLElement, bot: string): void {
    if (host.querySelector('script')) {
      return;
    }
    (window as TelegramWindow)[AUTH_CALLBACK] = (user) => void this.signInWithTelegram(user);
    const script = document.createElement('script');
    script.async = true;
    script.src = this.widgetSrc;
    script.setAttribute('data-telegram-login', bot);
    script.setAttribute('data-size', 'large');
    script.setAttribute('data-userpic', 'false');
    script.setAttribute('data-onauth', `${AUTH_CALLBACK}(user)`);
    host.appendChild(script);
  }

  /** Sends the widget's answer as it came; the server checks it and opens the employee session. */
  protected async signInWithTelegram(user: TelegramAuthData): Promise<void> {
    if (this.telegramBusy()) {
      return;
    }
    this.telegramBusy.set(true);
    this.telegramError.set('');
    try {
      await this.session.loginTelegram(user);
      await this.router.navigateByUrl('/mi-horario');
    } catch (e: unknown) {
      const err = toApiError(e);
      if (err.status === 403) {
        this.telegramError.set(
          'Tu cuenta de Telegram no está vinculada. Vincúlala primero desde el bot con /vincular y espera la aprobación.',
        );
      } else if (err.status === 401) {
        this.telegramError.set('No se pudo comprobar tu acceso con Telegram. Vuelve a intentarlo.');
      } else if (err.status === 429) {
        this.telegramError.set('Demasiados intentos. Espera un minuto y vuelve a intentarlo.');
      } else {
        this.telegramError.set(err.message);
      }
    } finally {
      this.telegramBusy.set(false);
    }
  }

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
