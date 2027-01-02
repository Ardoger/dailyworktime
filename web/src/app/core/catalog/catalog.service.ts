import { Injectable, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ApiService } from '../api/api.service';
import { Mutator } from '../rules/rules.service';

export interface Zone {
  id: number;
  name: string;
  sort_order: number;
  rest_limit: number | null;
  active: boolean;
}

export interface Employee {
  id: number;
  zone_id: number;
  display_name: string;
  aliases: string[];
  email: string;
  email_opt_in: boolean;
  active: boolean;
}

export type EmployeeInput = Pick<Employee, 'zone_id' | 'display_name' | 'aliases' | 'email' | 'email_opt_in' | 'active'>;
type ZoneInput = Pick<Zone, 'name' | 'active'>;

/** Zones, employees and the mutator list that the review and the staff pages share. */
@Injectable({ providedIn: 'root' })
export class CatalogService {
  private readonly api = inject(ApiService);

  readonly zones = signal<Zone[]>([]);
  readonly employees = signal<Employee[]>([]);
  readonly mutators = signal<Mutator[]>([]);

  async load(): Promise<void> {
    const [zones, employees, mutators] = await Promise.all([
      firstValueFrom(this.api.get<{ zones: Zone[] }>('/admin/zones')),
      firstValueFrom(this.api.get<{ employees: Employee[] }>('/admin/employees')),
      firstValueFrom(this.api.get<{ mutators: Mutator[] }>('/admin/config/mutators')),
    ]);
    this.zones.set(zones.zones);
    this.employees.set(employees.employees);
    this.mutators.set(mutators.mutators);
  }

  async createZone(z: ZoneInput): Promise<void> {
    const out = await firstValueFrom(this.api.post<Zone>('/admin/zones', z));
    this.zones.update((list) => [...list, out]);
  }

  async updateZone(id: number, z: ZoneInput): Promise<void> {
    const out = await firstValueFrom(this.api.put<Zone>(`/admin/zones/${id}`, z));
    this.zones.update((list) => list.map((x) => (x.id === id ? out : x)));
  }

  async deleteZone(id: number): Promise<void> {
    await firstValueFrom(this.api.delete<void>(`/admin/zones/${id}`));
    this.zones.update((list) => list.filter((x) => x.id !== id));
  }

  async createEmployee(e: EmployeeInput): Promise<void> {
    const out = await firstValueFrom(this.api.post<Employee>('/admin/employees', e));
    this.employees.update((list) => [...list, out]);
  }

  async updateEmployee(id: number, e: EmployeeInput): Promise<void> {
    const out = await firstValueFrom(this.api.put<Employee>(`/admin/employees/${id}`, e));
    this.employees.update((list) => list.map((x) => (x.id === id ? out : x)));
  }

  async deleteEmployee(id: number): Promise<void> {
    await firstValueFrom(this.api.delete<void>(`/admin/employees/${id}`));
    this.employees.update((list) => list.filter((x) => x.id !== id));
  }
}
