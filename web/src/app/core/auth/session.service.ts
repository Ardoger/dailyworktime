import { Injectable, computed, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { toApiError } from '../api/api-error';
import { ApiService } from '../api/api.service';
import { clearScheduleCache } from '../me/schedule-cache';

/** The caller as GET /api/auth/me describes it. */
interface Me {
  role: 'admin' | 'employee';
  id: number;
  email?: string;
}

/** The user object Telegram.Login.auth hands its callback, signed by Telegram. */
export type TelegramAuthData = Record<string, string | number>;

/** The bot of the Telegram sign-in: its public name and the numeric id Telegram.Login.auth asks for. */
export interface TelegramBot {
  username: string;
  id: number;
}

/**
 * The signed-in user. The session itself is an HttpOnly cookie the app never sees; this service only mirrors what the
 * server says. Access decisions are the server's: the guard built on it is a convenience.
 */
@Injectable({ providedIn: 'root' })
export class SessionService {
  private readonly api = inject(ApiService);
  /** undefined = not asked yet, null = no session. */
  private readonly state = signal<Me | null | undefined>(undefined);
  private pending: Promise<Me | null> | undefined;

  readonly me = this.state.asReadonly();
  readonly isAdmin = computed(() => this.state()?.role === 'admin');

  /** Asks the server for the session once; later calls reuse the answer unless force is set. */
  load(force = false): Promise<Me | null> {
    const known = this.state();
    if (!force && known !== undefined) {
      return Promise.resolve(known);
    }
    this.pending ??= firstValueFrom(this.api.get<Me>('/auth/me'))
      .then(
        (me) => {
          this.state.set(me);
          return me;
        },
        (err: unknown) => {
          // 401 means "no session"; any other failure is not cached so a later call asks again.
          if (toApiError(err).status === 401) {
            this.state.set(null);
          }
          return null;
        },
      )
      .finally(() => (this.pending = undefined));
    return this.pending;
  }

  /** Signs an admin in; rejects with an ApiError (401 invalid credentials, 429 too many attempts). */
  async login(email: string, password: string): Promise<Me> {
    const me = await firstValueFrom(this.api.post<Me>('/auth/login', { email, password }));
    this.state.set(me);
    return me;
  }

  /** The bot employees sign in with; null when the server has no bot (or cannot say). */
  async telegramBot(): Promise<TelegramBot | null> {
    try {
      const cfg = await firstValueFrom(this.api.get<{ botUsername?: string; botId?: number }>('/auth/telegram'));
      return cfg.botUsername && cfg.botId ? { username: cfg.botUsername, id: cfg.botId } : null;
    } catch {
      return null;
    }
  }

  /**
   * Signs an employee in with the answer of the Telegram Login Widget, sent as it came: the server checks its signature
   * and age. Rejects with an ApiError (401 not verified, 403 no approved link, 429 too many attempts).
   */
  async loginTelegram(answer: TelegramAuthData): Promise<Me> {
    const me = await firstValueFrom(this.api.post<Me>('/auth/telegram', answer));
    this.state.set(me);
    return me;
  }

  /**
   * Asks for an admin password recovery link. The server answers the same whether the account exists or not; rejects
   * only with an ApiError such as 429 (too many requests) or a network failure.
   */
  async recoverPassword(email: string): Promise<void> {
    await firstValueFrom(this.api.post<unknown>('/auth/recover', { email }));
  }

  /**
   * Sets a new admin password with the token of a recovery link. The server closes every session of the admin, so the
   * local one is forgotten too. Rejects with an ApiError (400 with code invalid_link or weak_password, 429).
   */
  async resetPassword(token: string, password: string): Promise<void> {
    await firstValueFrom(this.api.post<unknown>('/auth/reset', { token, password }));
    this.state.set(null);
  }

  /** Ends the session on the server; locally it is gone even if the call fails. */
  async logout(): Promise<void> {
    try {
      await firstValueFrom(this.api.post<null>('/auth/logout', {}));
    } finally {
      this.state.set(null);
      await clearScheduleCache();
    }
  }

  /** Forgets the session after the server answered 401. */
  clear(): void {
    this.state.set(null);
  }
}
