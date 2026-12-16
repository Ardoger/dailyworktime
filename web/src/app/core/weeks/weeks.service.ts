import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ApiService } from '../api/api.service';

export interface WeekSummary {
  week_start: string;
  week_end: string;
  versions: number;
  published_version: number | null;
  published_at: string | null;
  draft_version: number | null;
}

export interface WeekDay {
  day: number;
  date: string;
  kind: string;
  status_code: string;
  entry: string | null;
  lunch_start: string | null;
  lunch_end: string | null;
  lunch_text: string;
  lunch_tentative: boolean;
  mutator: string;
  note: string;
  raw_text: string;
  /** The person's zone has a conflict this day (the ⚠). */
  conflict: boolean;
}

export interface WeekEmployee {
  id: number;
  name: string;
  days: WeekDay[];
}

export interface WeekConflict {
  day: number;
  date: string;
  kind: string;
  label: string;
  possible: boolean;
  detail: string;
  employee_ids: number[];
}

interface WeekZone {
  id: number;
  name: string;
  employees: WeekEmployee[];
  conflicts: WeekConflict[];
  conflict_days: number[];
}

interface WeekVersion {
  version: number;
  status: string;
  created_at: string;
  published_at: string | null;
}

export interface WeekDetail {
  week_start: string;
  week_end: string;
  version: number;
  status: string;
  versions: WeekVersion[];
  zones: WeekZone[];
}

/** `unchanged`, `no_link` and `linked_late` are not stored: nothing was queued for that person. */
export type DeliveryStatus = 'pending' | 'sent' | 'failed' | 'skipped' | 'unchanged' | 'no_link' | 'linked_late';

export interface PersonDelivery {
  employee_id: number;
  name: string;
  zone: string;
  changed: boolean;
  linked: boolean;
  status: DeliveryStatus;
  attempts: number;
  sent_at: string | null;
  error: string;
}

interface WeekDeliveries {
  week_start: string;
  version: number;
  people: PersonDelivery[];
}

/** Calls of /api/admin/weeks: the schedules, their recalculation and the PNG/ZIP downloads. */
@Injectable({ providedIn: 'root' })
export class WeeksService {
  private readonly api = inject(ApiService);

  async list(): Promise<WeekSummary[]> {
    return (await firstValueFrom(this.api.get<{ weeks: WeekSummary[] }>('/admin/weeks'))).weeks;
  }

  get(start: string, version?: number): Promise<WeekDetail> {
    const query = version ? `?version=${version}` : '';
    return firstValueFrom(this.api.get<WeekDetail>(`/admin/weeks/${encodeURIComponent(start)}${query}`));
  }

  /** Saves a new draft version computed with the current rules. */
  recalculate(start: string): Promise<WeekDetail> {
    return firstValueFrom(this.api.post<WeekDetail>(`/admin/weeks/${encodeURIComponent(start)}/recalculate`, {}));
  }

  /** Telegram delivery of the newest published version, per person. */
  deliveries(start: string): Promise<WeekDeliveries> {
    return firstValueFrom(this.api.get<WeekDeliveries>(`/admin/weeks/${encodeURIComponent(start)}/deliveries`));
  }

  png(start: string, employeeId: number): Promise<Blob> {
    return firstValueFrom(this.api.getBlob(`/admin/weeks/${encodeURIComponent(start)}/employees/${employeeId}.png`));
  }

  zip(start: string): Promise<Blob> {
    return firstValueFrom(this.api.getBlob(`/admin/weeks/${encodeURIComponent(start)}/export.zip`));
  }
}
