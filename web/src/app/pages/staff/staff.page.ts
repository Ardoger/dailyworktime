import { ChangeDetectionStrategy, Component, OnInit, inject, signal } from '@angular/core';

import { errorMessage } from '../../core/api/api-error';
import { CatalogService, EmployeeInput, Zone } from '../../core/catalog/catalog.service';

/** An employee row of the form: aliases are edited as one comma-separated text. */
interface EmployeeDraft {
  id: number;
  zone_id: number;
  display_name: string;
  aliases: string;
  email: string;
  email_opt_in: boolean;
  active: boolean;
}

const emptyEmployee = (zoneId: number): EmployeeDraft => ({
  id: 0,
  zone_id: zoneId,
  display_name: '',
  aliases: '',
  email: '',
  email_opt_in: false,
  active: true,
});

/** Admin page of zones and employees. Deactivating keeps the history; nothing is deleted. */
@Component({
  selector: 'app-staff-page',
  templateUrl: './staff.page.html',
  styleUrl: './staff.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class StaffPage implements OnInit {
  private readonly catalog = inject(CatalogService);

  protected readonly loading = signal(true);
  protected readonly loadError = signal('');
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly saved = signal(false);

  protected readonly zones = signal<Zone[]>([]);
  protected readonly newZone = signal('');
  protected readonly employees = signal<EmployeeDraft[]>([]);
  protected readonly newEmployee = signal<EmployeeDraft>(emptyEmployee(0));

  ngOnInit(): void {
    void this.load();
  }

  protected async load(): Promise<void> {
    this.loading.set(true);
    this.loadError.set('');
    try {
      await this.catalog.load();
      this.sync();
    } catch (err) {
      this.loadError.set(errorMessage(err));
    } finally {
      this.loading.set(false);
    }
  }

  private sync(): void {
    const zones = this.catalog.zones();
    this.zones.set(zones.map((z) => ({ ...z })));
    this.employees.set(
      this.catalog.employees().map((e) => ({ ...e, aliases: e.aliases.join(', ') })),
    );
    const first = zones.find((z) => z.active)?.id ?? 0;
    this.newEmployee.update((n) => (n.zone_id ? n : { ...n, zone_id: first }));
  }

  protected text(e: Event): string {
    return (e.target as HTMLInputElement | HTMLSelectElement).value;
  }

  protected checked(e: Event): boolean {
    return (e.target as HTMLInputElement).checked;
  }

  // ---- zones ----

  protected setZone(id: number, change: Partial<Zone>): void {
    this.zones.update((list) => list.map((z) => (z.id === id ? { ...z, ...change } : z)));
  }

  protected async saveZone(z: Zone): Promise<void> {
    await this.run(() => this.catalog.updateZone(z.id, { name: z.name, active: z.active }));
  }

  protected async addZone(): Promise<void> {
    if (await this.run(() => this.catalog.createZone({ name: this.newZone(), active: true }))) {
      this.newZone.set('');
    }
  }

  // ---- employees ----

  protected setEmployee(id: number, change: Partial<EmployeeDraft>): void {
    this.employees.update((list) => list.map((e) => (e.id === id ? { ...e, ...change } : e)));
  }

  protected setNewEmployee(change: Partial<EmployeeDraft>): void {
    this.newEmployee.update((e) => ({ ...e, ...change }));
  }

  private input(e: EmployeeDraft): EmployeeInput {
    return {
      zone_id: e.zone_id,
      display_name: e.display_name,
      aliases: e.aliases
        .split(',')
        .map((a) => a.trim())
        .filter((a) => a !== ''),
      email: e.email,
      email_opt_in: e.email_opt_in,
      active: e.active,
    };
  }

  protected async saveEmployee(e: EmployeeDraft): Promise<void> {
    await this.run(() => this.catalog.updateEmployee(e.id, this.input(e)));
  }

  protected async addEmployee(): Promise<void> {
    const draft = this.newEmployee();
    if (await this.run(() => this.catalog.createEmployee(this.input(draft)))) {
      this.newEmployee.set(emptyEmployee(draft.zone_id));
    }
  }

  /** Runs a save with the server's error message; true when it worked. */
  private async run(work: () => Promise<void>): Promise<boolean> {
    this.busy.set(true);
    this.error.set('');
    this.saved.set(false);
    try {
      await work();
      this.saved.set(true);
      this.sync();
      return true;
    } catch (err) {
      this.error.set(errorMessage(err));
      return false;
    } finally {
      this.busy.set(false);
    }
  }
}
