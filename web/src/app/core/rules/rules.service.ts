import { Injectable, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ApiService } from '../api/api.service';

export interface DayRule {
  day: number;
  entry_normal: string;
  entry_short_lunch: string;
}

export interface Settings {
  timezone: string;
  week_cutoff: string;
  short_lunch_minutes: number;
  tentative_lunch_minutes: number;
  rest_limit: number;
  am_from: number;
  am_to: number;
  include_inactive_zones: boolean;
  auto_publish: boolean;
}

export interface Mutator {
  id: number;
  code: string;
  name: string;
  color_hex: string;
  entry_offset_min: number;
  active: boolean;
  sort_order: number;
}

export type MutatorInput = Pick<Mutator, 'code' | 'name' | 'color_hex' | 'entry_offset_min' | 'active'>;

export interface CellStatus {
  id: number;
  code: string;
  name: string;
  counts_as_rest: boolean;
  has_lunch: boolean;
  active: boolean;
}

export type CellStatusInput = Pick<CellStatus, 'code' | 'name' | 'counts_as_rest' | 'has_lunch' | 'active'>;

interface Zone {
  id: number;
  name: string;
  sort_order: number;
  rest_limit: number | null;
  active: boolean;
}

/** Codes the server never lets go (PLAN 2.2). */
export const PROTECTED_STATUS_CODES: readonly string[] = ['D', 'V'];

/**
 * Rules and catalogs of /api/admin. It only moves data: every rule is validated by the server,
 * whose Spanish error messages reach the page through ApiError.
 */
@Injectable({ providedIn: 'root' })
export class RulesService {
  private readonly api = inject(ApiService);

  readonly dayRules = signal<DayRule[]>([]);
  readonly settings = signal<Settings | null>(null);
  readonly mutators = signal<Mutator[]>([]);
  readonly statuses = signal<CellStatus[]>([]);
  readonly zones = signal<Zone[]>([]);

  /** Loads everything; rejects with the ApiError of the first failure. */
  async load(): Promise<void> {
    const [days, settings, mutators, statuses, zones] = await Promise.all([
      firstValueFrom(this.api.get<{ days: DayRule[] }>('/admin/config/day-rules')),
      firstValueFrom(this.api.get<Settings>('/admin/config/settings')),
      firstValueFrom(this.api.get<{ mutators: Mutator[] }>('/admin/config/mutators')),
      firstValueFrom(this.api.get<{ statuses: CellStatus[] }>('/admin/config/statuses')),
      firstValueFrom(this.api.get<{ zones: Zone[] }>('/admin/zones')),
    ]);
    this.dayRules.set(days.days);
    this.settings.set(settings);
    this.mutators.set(mutators.mutators);
    this.statuses.set(statuses.statuses);
    this.zones.set(zones.zones);
  }

  async saveDayRules(days: DayRule[]): Promise<void> {
    const out = await firstValueFrom(this.api.put<{ days: DayRule[] }>('/admin/config/day-rules', { days }));
    this.dayRules.set(out.days);
  }

  /** The server wants every setting in each PUT: the changed ones are laid over the current ones. */
  async saveSettings(changes: Partial<Settings>): Promise<void> {
    const current = this.settings();
    if (!current) {
      throw new Error('settings not loaded');
    }
    const out = await firstValueFrom(this.api.put<Settings>('/admin/config/settings', { ...current, ...changes }));
    this.settings.set(out);
  }

  async createMutator(m: MutatorInput): Promise<void> {
    const out = await firstValueFrom(this.api.post<Mutator>('/admin/config/mutators', m));
    this.mutators.update((list) => [...list, out]);
  }

  async updateMutator(id: number, m: MutatorInput): Promise<void> {
    const out = await firstValueFrom(this.api.put<Mutator>(`/admin/config/mutators/${id}`, m));
    this.mutators.update((list) => list.map((x) => (x.id === id ? out : x)));
  }

  async deleteMutator(id: number): Promise<void> {
    await firstValueFrom(this.api.delete(`/admin/config/mutators/${id}`));
    this.mutators.update((list) => list.filter((x) => x.id !== id));
  }

  async createStatus(s: CellStatusInput): Promise<void> {
    const out = await firstValueFrom(this.api.post<CellStatus>('/admin/config/statuses', s));
    this.statuses.update((list) => [...list, out]);
  }

  async updateStatus(id: number, s: CellStatusInput): Promise<void> {
    const out = await firstValueFrom(this.api.put<CellStatus>(`/admin/config/statuses/${id}`, s));
    this.statuses.update((list) => list.map((x) => (x.id === id ? out : x)));
  }

  async deleteStatus(id: number): Promise<void> {
    await firstValueFrom(this.api.delete(`/admin/config/statuses/${id}`));
    this.statuses.update((list) => list.filter((x) => x.id !== id));
  }

  /** A null limit clears the zone's own limit, so the global one applies. */
  async saveZoneLimit(id: number, restLimit: number | null): Promise<void> {
    const out = await firstValueFrom(this.api.put<Zone>(`/admin/zones/${id}`, { rest_limit: restLimit }));
    this.zones.update((list) => list.map((x) => (x.id === id ? out : x)));
  }
}
