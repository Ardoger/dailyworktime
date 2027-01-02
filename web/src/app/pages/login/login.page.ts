import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  InjectionToken,
  effect,
  inject,
  input,
  signal,
} from '@angular/core';
import { NonNullableFormBuilder, ReactiveFormsModule, Validators } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';

import { toApiError } from '../../core/api/api-error';
import { SessionService, TelegramAuthData, TelegramBot } from '../../core/auth/session.service';

/**
 * The official Telegram login script; the CSP allows exactly this origin (and oauth.telegram.org for its popup's
 * answer). It is loaded without data-telegram-login or data-onauth: the script would turn data-onauth into code with
 * new Function, which the CSP (no unsafe-eval) blocks. The page draws its own button and calls Telegram.Login.auth.
 */
export const TELEGRAM_WIDGET_SRC = new InjectionToken<string>('TELEGRAM_WIDGET_SRC', {
  providedIn: 'root',
  factory: () => 'https://telegram.org/js/telegram-widget.js?22',
});

/** Marks the script tag this page adds, so it is added once per document. */
const SCRIPT_MARK = 'data-dwt-telegram';

/** What telegram-widget.js defines: auth opens the oauth.telegram.org popup and calls back with the signed user. */
interface TelegramLoginApi {
  auth(options: { bot_id: number; request_access?: string }, callback: (user: TelegramAuthData | false) => void): void;
}

type TelegramWindow = Window & { Telegram?: { Login?: TelegramLoginApi } };

function telegramLogin(): TelegramLoginApi | undefined {
  return (window as TelegramWindow).Telegram?.Login;
}

/** Where everyone lands after signing in without a way back. */
const HOME = '/sku';

/** Only local paths are followed after signing in, so ?volver= cannot send the user to another site. */
function safeReturn(url = ''): string {
  if (!url.startsWith('/') || url.startsWith('//') || url.startsWith('/\\') || url.startsWith('/entrar')) {
    return HOME;
  }
  return url;
}

/** /entrar: employees sign in with Telegram, admins with email and password; both land on the SKU section. */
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
  private destroyed = false;

  /** Where to go after signing in (?volver=, bound by the router). */
  readonly volver = input<string>('');

  protected readonly form = inject(NonNullableFormBuilder).group({
    email: ['', [Validators.required, Validators.email]],
    password: ['', Validators.required],
  });
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  /** The bot of the Telegram sign-in; null hides it (no bot on the server). undefined while asking. */
  protected readonly telegramBot = signal<TelegramBot | null | undefined>(undefined);
  /** True once telegram-widget.js has defined Telegram.Login. */
  protected readonly telegramReady = signal(false);
  protected readonly telegramBusy = signal(false);
  protected readonly telegramError = signal('');

  constructor() {
    void this.session.telegramBot().then((bot) => this.telegramBot.set(bot));
    effect(() => {
      if (this.telegramBot()) {
        this.loadTelegramScript();
      }
    });
    inject(DestroyRef).onDestroy(() => (this.destroyed = true));
  }

  /** Adds telegram-widget.js once per document, with no data-* attributes: it only defines Telegram.Login. */
  private loadTelegramScript(): void {
    if (telegramLogin()) {
      this.telegramReady.set(true);
      return;
    }
    const script = document.querySelector<HTMLScriptElement>(`script[${SCRIPT_MARK}]`) ?? this.addTelegramScript();
    script.addEventListener('load', () => this.telegramReady.set(!!telegramLogin()));
    script.addEventListener('error', () => {
      script.remove();
      this.telegramError.set('No se pudo cargar el acceso con Telegram. Recarga la página para intentarlo de nuevo.');
    });
  }

  private addTelegramScript(): HTMLScriptElement {
    const script = document.createElement('script');
    script.async = true;
    script.src = this.widgetSrc;
    script.setAttribute(SCRIPT_MARK, '');
    document.head.appendChild(script);
    return script;
  }

  /** Opens Telegram's popup from the click itself (so it is not blocked) and signs in with its answer. */
  protected startTelegram(): void {
    const bot = this.telegramBot();
    const api = telegramLogin();
    if (!bot || !api || this.telegramBusy()) {
      return;
    }
    this.telegramError.set('');
    api.auth({ bot_id: bot.id, request_access: 'write' }, (user) => {
      if (this.destroyed) {
        return;
      }
      if (!user) {
        this.telegramError.set('No se completó el acceso con Telegram. Vuelve a intentarlo.');
        return;
      }
      void this.signInWithTelegram(user);
    });
  }

  /** Sends Telegram's answer as it came; the server checks it and opens the employee session. */
  protected async signInWithTelegram(user: TelegramAuthData): Promise<void> {
    if (this.telegramBusy()) {
      return;
    }
    this.telegramBusy.set(true);
    this.telegramError.set('');
    try {
      await this.session.loginTelegram(user);
      await this.router.navigateByUrl(safeReturn(this.volver()));
    } catch (e: unknown) {
      const err = toApiError(e);
      if (err.status === 403) {
        this.telegramError.set(
          'Tu cuenta de Telegram no está vinculada. Vincúlala primero desde el bot con /vincular y espera la aprobación.',
        );
      } else if (err.status === 401) {
        this.telegramError.set('No se pudo comprobar tu acceso con Telegram. Vuelve a intentarlo.');
      } else if (err.status === 429) {
        this.telegramError.set('Demasiados intentos. Espera unos minutos y vuelve a intentarlo.');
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
      await this.session.login(email, password);
      await this.router.navigateByUrl(safeReturn(this.volver()));
    } catch (e: unknown) {
      const err = toApiError(e);
      if (err.status === 401) {
        this.error.set('Credenciales inválidas.');
      } else if (err.status === 429) {
        this.error.set('Demasiados intentos. Espera unos minutos y vuelve a intentarlo.');
      } else {
        this.error.set(err.message);
      }
      this.form.controls.password.reset();
    } finally {
      this.busy.set(false);
    }
  }
}
