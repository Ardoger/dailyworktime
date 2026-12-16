import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ApiService } from '../api/api.service';

export interface TelegramLink {
  id: number;
  employee_id: number;
  employee: string;
  zone: string;
  telegram_user_id: number;
  status: string;
  requested_at: string;
  expires_at: string;
  decided_at: string | null;
}

/** Calls of /api/admin/links: the Telegram link requests, their decision and their end. */
@Injectable({ providedIn: 'root' })
export class LinksService {
  private readonly api = inject(ApiService);

  async list(status: 'pending' | 'approved'): Promise<TelegramLink[]> {
    return (await firstValueFrom(this.api.get<{ links: TelegramLink[] }>(`/admin/links?status=${status}`))).links;
  }

  approve(id: number): Promise<TelegramLink> {
    return firstValueFrom(this.api.post<TelegramLink>(`/admin/links/${id}/approve`, {}));
  }

  reject(id: number): Promise<TelegramLink> {
    return firstValueFrom(this.api.post<TelegramLink>(`/admin/links/${id}/reject`, {}));
  }

  /** Ends an approved link: the person stops receiving schedules on Telegram. */
  revoke(id: number): Promise<TelegramLink> {
    return firstValueFrom(this.api.post<TelegramLink>(`/admin/links/${id}/revoke`, {}));
  }
}
