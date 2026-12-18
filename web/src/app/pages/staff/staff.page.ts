import { DatePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnInit, inject, signal } from '@angular/core';

import { errorMessage } from '../../core/api/api-error';
import { CatalogService, EmployeeInput, Zone } from '../../core/catalog/catalog.service';
import { LinksService, TelegramLink } from '../../core/links/links.service';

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

/** Admin page of zones and employees. Rows with history are deactivated; rows without it can be deleted. */
@Component({
  selector: 'app-staff-page',
  imports: [DatePipe],
  templateUrl: './staff.page.html',
  styleUrl: './staff.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class StaffPage implements OnInit {
  private readonly catalog = inject(CatalogService);
  private readonly links = inject(LinksService);

  protected readonly loading = signal(true);
  protected readonly loadError = signal('');
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly saved = signal(false);

  protected readonly zones = signal<Zone[]>([]);
  protected readonly newZone = signal('');
  protected readonly employees = signal<EmployeeDraft[]>([]);
  protected readonly newEmployee = signal<EmployeeDraft>(emptyEmployee(0));
  protected readonly pending = signal<TelegramLink[]>([]);
  protected readonly linked = signal<TelegramLink[]>([]);
  protected readonly linkError = signal('');
  protected readonly deleting = signal<{ kind: 'zone' | 'employee'; id: number; name: string } | null>(null);
  protected readonly rowErrors = signal<Record<string, string>>({});

  protected askDelete(kind: 'zone' | 'employee', id: number, name: string): void { this.deleting.set({ kind, id, name }); }
  protected async confirmDelete(): Promise<void> {
    const item = this.deleting(); if (!item) return;
    const key = `${item.kind}-${item.id}`;
    this.busy.set(true);
    this.rowErrors.update(({ [key]: _, ...rest }) => rest);
    try {
      if (item.kind === 'zone') { await this.catalog.deleteZone(item.id); this.zones.update((xs) => xs.filter((x) => x.id !== item.id)); }
      else { await this.catalog.deleteEmployee(item.id); this.employees.update((xs) => xs.filter((x) => x.id !== item.id)); }
    } catch (err) { this.rowErrors.update((xs) => ({ ...xs, [key]: errorMessage(err) })); }
    finally { this.deleting.set(null); this.busy.set(false); }
  }

  ngOnInit(): void {
    void this.load();
  }

  protected isLinked(employeeId: number): boolean {
    return this.linked().some((l) => l.employee_id === employeeId);
  }

  private async loadLinks(): Promise<void> {
    try {
      const [pending, linked] = await Promise.all([this.links.list('pending'), this.links.list('approved')]);
      this.pending.set(pending);
      this.linked.set(linked);
    } catch (err) {
      this.linkError.set(errorMessage(err));
    }
  }

  /** Approves or rejects a request; the employee is told on Telegram by the server. */
  protected async decide(l: TelegramLink, approve: boolean): Promise<void> {
    await this.changeLink(() => (approve ? this.links.approve(l.id) : this.links.reject(l.id)));
  }

  protected async unlink(l: TelegramLink): Promise<void> {
    await this.changeLink(() => this.links.revoke(l.id));
  }

  private async changeLink(work: () => Promise<TelegramLink>): Promise<void> {
    this.busy.set(true);
    this.linkError.set('');
    try {
      await work();
    } catch (err) {
      this.linkError.set(errorMessage(err));
    } finally {
      this.busy.set(false);
    }
    await this.loadLinks();
  }

  protected async load(): Promise<void> {
    this.loading.set(true);
    this.loadError.set('');
    try {
      await this.catalog.load();
      this.sync();
      await this.loadLinks();
    } catch (err) {
      this.loadError.set(errorMessage(err));
    } finally {
      this.loading.set(false);
    }
  }

  /** Rows edited and not saved yet: a save of another row keeps their drafts. */
  private readonly dirtyZones = new Set<number>();
  private readonly dirtyEmployees = new Set<number>();

  private sync(): void {
    const zones = this.catalog.zones();
    const draftZones = new Map(this.zones().map((z) => [z.id, z]));
    const draftEmployees = new Map(this.employees().map((e) => [e.id, e]));
    this.zones.set(zones.map((z) => (this.dirtyZones.has(z.id) && draftZones.get(z.id)) || { ...z }));
    this.employees.set(
      this.catalog
        .employees()
        .map((e) => (this.dirtyEmployees.has(e.id) && draftEmployees.get(e.id)) || { ...e, aliases: e.aliases.join(', ') }),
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
    this.dirtyZones.add(id);
    this.zones.update((list) => list.map((z) => (z.id === id ? { ...z, ...change } : z)));
  }

  protected async saveZone(z: Zone): Promise<void> {
    await this.run(() => this.catalog.updateZone(z.id, { name: z.name, active: z.active }), () => this.dirtyZones.delete(z.id));
  }

  protected async addZone(): Promise<void> {
    if (await this.run(() => this.catalog.createZone({ name: this.newZone(), active: true }))) {
      this.newZone.set('');
    }
  }

  // ---- employees ----

  protected setEmployee(id: number, change: Partial<EmployeeDraft>): void {
    this.dirtyEmployees.add(id);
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
    await this.run(() => this.catalog.updateEmployee(e.id, this.input(e)), () => this.dirtyEmployees.delete(e.id));
  }

  protected async addEmployee(): Promise<void> {
    const draft = this.newEmployee();
    if (await this.run(() => this.catalog.createEmployee(this.input(draft)))) {
      this.newEmployee.set(emptyEmployee(draft.zone_id));
    }
  }

  /** Runs a save with the server's error message; true when it worked. */
  private async run(work: () => Promise<void>, onSaved?: () => void): Promise<boolean> {
    this.busy.set(true);
    this.error.set('');
    this.saved.set(false);
    try {
      await work();
      this.saved.set(true);
      onSaved?.();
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
