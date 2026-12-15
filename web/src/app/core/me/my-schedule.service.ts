import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ApiService } from '../api/api.service';

export type WeekChoice = 'current' | 'next';

export interface MyDay {
  day: number;
  date: string;
  /** work | rest | status | none (the published version has no row for the day). */
  kind: string;
  status: string;
  entry: string | null;
  lunch_start: string | null;
  lunch_end: string | null;
  lunch_tentative: boolean;
  mutator: string;
  note: string;
}

export interface MySchedule {
  name: string;
  zone: string;
  timezone: string;
  week_start: string;
  week_end: string;
  version: number;
  updated_at: string | null;
  days: MyDay[];
}

/** Calls of /api/me: the schedule of the person signed in, as data and as PNG. */
@Injectable({ providedIn: 'root' })
export class MyScheduleService {
  private readonly api = inject(ApiService);

  get(week: WeekChoice): Promise<MySchedule> {
    return firstValueFrom(this.api.get<MySchedule>(`/me/schedule?week=${week}`));
  }

  png(week: WeekChoice): Promise<Blob> {
    return firstValueFrom(this.api.getBlob(`/me/schedule.png?week=${week}`));
  }
}
