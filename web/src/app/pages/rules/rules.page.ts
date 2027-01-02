import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnInit, inject, signal } from '@angular/core';

import { errorMessage } from '../../core/api/api-error';
import {
  CellStatus,
  CellStatusInput,
  DayRule,
  Mutator,
  MutatorInput,
  PROTECTED_STATUS_CODES,
  RulesService,
} from '../../core/rules/rules.service';

type SectionId = 'days' | 'lunch' | 'mutators' | 'statuses' | 'limits' | 'publishing' | 'time';

interface SectionState {
  busy: boolean;
  error: string;
  saved: boolean;
}

const DAY_NAMES = ['Lunes', 'Martes', 'Miércoles', 'Jueves', 'Viernes', 'Sábado', 'Domingo'];

const EMPTY_MUTATOR: MutatorInput = { code: '', name: '', color_hex: '#FFA500', entry_offset_min: 0, active: true };
const EMPTY_STATUS: CellStatusInput = { code: '', name: '', counts_as_rest: false, has_lunch: false, active: true };

/** Admin page of the business rules. Each section is saved on its own; the server validates. */
@Component({
  selector: 'app-rules-page',
  imports: [NgTemplateOutlet],
  templateUrl: './rules.page.html',
  styleUrl: './rules.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class RulesPage implements OnInit {
  private readonly rules = inject(RulesService);

  protected readonly loading = signal(true);
  protected readonly loadError = signal('');
  protected readonly states = signal<Record<SectionId, SectionState>>({
    days: { busy: false, error: '', saved: false },
    lunch: { busy: false, error: '', saved: false },
    mutators: { busy: false, error: '', saved: false },
    statuses: { busy: false, error: '', saved: false },
    limits: { busy: false, error: '', saved: false },
    publishing: { busy: false, error: '', saved: false },
    time: { busy: false, error: '', saved: false },
  });

  // Drafts: what the inputs show until the section is saved.
  protected readonly days = signal<DayRule[]>([]);
  protected readonly shortLunch = signal(0);
  protected readonly tentativeLunch = signal(0);
  protected readonly amFrom = signal(0);
  protected readonly amTo = signal(0);
  protected readonly restLimit = signal(0);
  protected readonly zoneLimits = signal<{ id: number; name: string; limit: number | null }[]>([]);
  protected readonly timezone = signal('');
  protected readonly cutoff = signal('');
  protected readonly includeInactiveZones = signal(false);
  protected readonly autoPublish = signal(true);
  protected readonly mutators = signal<Mutator[]>([]);
  protected readonly newMutator = signal<MutatorInput>({ ...EMPTY_MUTATOR });
  protected readonly statuses = signal<CellStatus[]>([]);
  protected readonly newStatus = signal<CellStatusInput>({ ...EMPTY_STATUS });

  ngOnInit(): void {
    void this.load();
  }

  protected dayName(day: number): string {
    return DAY_NAMES[day - 1] ?? `Día ${day}`;
  }

  protected isProtected(code: string): boolean {
    return PROTECTED_STATUS_CODES.includes(code);
  }

  protected text(e: Event): string {
    return (e.target as HTMLInputElement).value;
  }

  protected num(e: Event): number {
    return (e.target as HTMLInputElement).valueAsNumber;
  }

  protected checked(e: Event): boolean {
    return (e.target as HTMLInputElement).checked;
  }

  // ---- loading ----

  protected async load(): Promise<void> {
    this.loading.set(true);
    this.loadError.set('');
    try {
      await this.rules.load();
      this.resetDrafts();
    } catch (err) {
      this.loadError.set(errorMessage(err));
    } finally {
      this.loading.set(false);
    }
  }

  private resetDrafts(): void {
    const s = this.rules.settings();
    this.days.set(this.rules.dayRules().map((d) => ({ ...d })));
    if (s) {
      this.shortLunch.set(s.short_lunch_minutes);
      this.tentativeLunch.set(s.tentative_lunch_minutes);
      this.amFrom.set(s.am_from);
      this.amTo.set(s.am_to);
      this.restLimit.set(s.rest_limit);
      this.timezone.set(s.timezone);
      this.cutoff.set(s.week_cutoff);
      this.includeInactiveZones.set(s.include_inactive_zones ?? false);
      this.autoPublish.set(s.auto_publish ?? true);
    }
    this.zoneLimits.set(this.rules.zones().map((z) => ({ id: z.id, name: z.name, limit: z.rest_limit })));
    this.mutators.set(this.rules.mutators().map((m) => ({ ...m })));
    this.statuses.set(this.rules.statuses().map((x) => ({ ...x })));
  }

  // ---- section plumbing ----

  /** Runs a save with the loading state of the section and its server error, if any. */
  private async run(id: SectionId, work: () => Promise<void>): Promise<boolean> {
    this.patch(id, { busy: true, error: '', saved: false });
    try {
      await work();
      this.patch(id, { busy: false, saved: true });
      return true;
    } catch (err) {
      this.patch(id, { busy: false, error: errorMessage(err) });
      return false;
    }
  }

  private patch(id: SectionId, change: Partial<SectionState>): void {
    this.states.update((all) => ({ ...all, [id]: { ...all[id], ...change } }));
  }

  private fail(id: SectionId, message: string): void {
    this.patch(id, { busy: false, error: message, saved: false });
  }

  private hasNumbers(...values: number[]): boolean {
    return values.every((v) => Number.isFinite(v));
  }

  // ---- days ----

  protected setDay(index: number, field: 'entry_normal' | 'entry_short_lunch', value: string): void {
    this.days.update((list) => list.map((d, i) => (i === index ? { ...d, [field]: value } : d)));
  }

  protected async saveDays(): Promise<void> {
    await this.run('days', () => this.rules.saveDayRules(this.days()));
  }

  // ---- lunch ----

  protected async saveLunch(): Promise<void> {
    const values = [this.shortLunch(), this.tentativeLunch(), this.amFrom(), this.amTo()];
    if (!this.hasNumbers(...values)) {
      this.fail('lunch', 'Escribe un número en cada campo.');
      return;
    }
    await this.run('lunch', () =>
      this.rules.saveSettings({
        short_lunch_minutes: values[0],
        tentative_lunch_minutes: values[1],
        am_from: values[2],
        am_to: values[3],
      }),
    );
  }

  // ---- mutators ----

  protected setMutator(id: number, change: Partial<MutatorInput>): void {
    this.mutators.update((list) => list.map((m) => (m.id === id ? { ...m, ...change } : m)));
  }

  protected setNewMutator(change: Partial<MutatorInput>): void {
    this.newMutator.update((m) => ({ ...m, ...change }));
  }

  private mutatorInput(m: MutatorInput): MutatorInput {
    return { code: m.code, name: m.name, color_hex: m.color_hex, entry_offset_min: m.entry_offset_min, active: m.active };
  }

  protected async saveMutator(m: Mutator): Promise<void> {
    if (!this.hasNumbers(m.entry_offset_min)) {
      this.fail('mutators', 'El ajuste debe ser un número de minutos.');
      return;
    }
    await this.run('mutators', () => this.rules.updateMutator(m.id, this.mutatorInput(m)));
    this.syncMutators();
  }

  protected async createMutator(): Promise<void> {
    const m = this.newMutator();
    if (!this.hasNumbers(m.entry_offset_min)) {
      this.fail('mutators', 'El ajuste debe ser un número de minutos.');
      return;
    }
    if (await this.run('mutators', () => this.rules.createMutator(this.mutatorInput(m)))) {
      this.newMutator.set({ ...EMPTY_MUTATOR });
    }
    this.syncMutators();
  }

  protected async deleteMutator(m: Mutator): Promise<void> {
    await this.run('mutators', () => this.rules.deleteMutator(m.id));
    this.syncMutators();
  }

  /** Brings the saved rows back into the drafts (a failed row keeps what was typed only if untouched). */
  private syncMutators(): void {
    const saved = this.rules.mutators();
    const drafts = new Map(this.mutators().map((m) => [m.id, m]));
    this.mutators.set(saved.map((m) => drafts.get(m.id) ?? m).map((m) => ({ ...m })));
  }

  // ---- statuses ----

  protected setStatus(id: number, change: Partial<CellStatusInput>): void {
    this.statuses.update((list) => list.map((s) => (s.id === id ? { ...s, ...change } : s)));
  }

  protected setNewStatus(change: Partial<CellStatusInput>): void {
    this.newStatus.update((s) => ({ ...s, ...change }));
  }

  private statusInput(s: CellStatusInput): CellStatusInput {
    return { code: s.code, name: s.name, counts_as_rest: s.counts_as_rest, has_lunch: s.has_lunch, active: s.active };
  }

  protected async saveStatus(s: CellStatus): Promise<void> {
    await this.run('statuses', () => this.rules.updateStatus(s.id, this.statusInput(s)));
    this.syncStatuses();
  }

  protected async createStatus(): Promise<void> {
    if (await this.run('statuses', () => this.rules.createStatus(this.statusInput(this.newStatus())))) {
      this.newStatus.set({ ...EMPTY_STATUS });
    }
    this.syncStatuses();
  }

  protected async deleteStatus(s: CellStatus): Promise<void> {
    await this.run('statuses', () => this.rules.deleteStatus(s.id));
    this.syncStatuses();
  }

  private syncStatuses(): void {
    const saved = this.rules.statuses();
    const drafts = new Map(this.statuses().map((s) => [s.id, s]));
    this.statuses.set(saved.map((s) => drafts.get(s.id) ?? s).map((s) => ({ ...s })));
  }

  // ---- limits ----

  protected setZoneLimit(id: number, raw: string): void {
    const limit = raw.trim() === '' ? null : Number(raw);
    this.zoneLimits.update((list) => list.map((z) => (z.id === id ? { ...z, limit } : z)));
  }

  protected async saveLimits(): Promise<void> {
    const zones = this.zoneLimits();
    if (!this.hasNumbers(this.restLimit(), ...zones.flatMap((z) => (z.limit === null ? [] : [z.limit])))) {
      this.fail('limits', 'Los límites deben ser números.');
      return;
    }
    await this.run('limits', async () => {
      await this.rules.saveSettings({ rest_limit: this.restLimit() });
      const current = new Map(this.rules.zones().map((z) => [z.id, z.rest_limit]));
      for (const z of zones) {
        if (current.get(z.id) !== z.limit) {
          await this.rules.saveZoneLimit(z.id, z.limit);
        }
      }
    });
  }

  // ---- publishing ----

  protected async savePublishing(): Promise<void> {
    await this.run('publishing', () =>
      this.rules.saveSettings({ include_inactive_zones: this.includeInactiveZones(), auto_publish: this.autoPublish() }),
    );
  }

  // ---- time zone and weekly cut-off ----

  protected async saveTime(): Promise<void> {
    await this.run('time', () => this.rules.saveSettings({ timezone: this.timezone(), week_cutoff: this.cutoff() }));
  }
}
