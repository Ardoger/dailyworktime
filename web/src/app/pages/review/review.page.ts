import { ChangeDetectionStrategy, Component, DestroyRef, OnInit, computed, inject, input, signal } from '@angular/core';
import { Router, RouterLink } from '@angular/router';

import { errorMessage } from '../../core/api/api-error';
import { CatalogService } from '../../core/catalog/catalog.service';
import { PublishNoticeService } from '../../core/uploads/publish-notice.service';
import {
  CellEdit,
  LOW_CONFIDENCE,
  ReviewCell,
  ReviewRow,
  RowEdit,
  UploadDetail,
  UploadsService,
  publishProblems,
} from '../../core/uploads/uploads.service';

const DAY_NAMES = ['Lunes', 'Martes', 'Miércoles', 'Jueves', 'Viernes', 'Sábado', 'Domingo'];

interface CellDraft {
  text?: string;
  mutator?: string;
}

const cellKey = (row: number, day: number): string => `${row}:${day}`;

/**
 * Review of one upload: the original image next to the editable grid. Every text that comes from the
 * image is rendered with interpolation (never innerHTML), so a name with markup shows as text.
 */
@Component({
  selector: 'app-review-page',
  imports: [RouterLink],
  templateUrl: './review.page.html',
  styleUrl: './review.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ReviewPage implements OnInit {
  private readonly uploads = inject(UploadsService);
  private readonly router = inject(Router);
  private readonly publishNotice = inject(PublishNoticeService);
  protected readonly catalog = inject(CatalogService);

  /** Route parameter :id (component input binding). */
  readonly id = input.required<string>();

  protected readonly loading = signal(true);
  protected readonly loadError = signal('');
  protected readonly detail = signal<UploadDetail | null>(null);
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly publishProblemList = signal<string[]>([]);
  protected readonly notice = signal('');
  protected readonly confirming = signal(false);
  /** Text of the blocking loading state while a publish is in flight; empty when idle. */
  protected readonly publishing = signal('');
  protected readonly drafts = signal<Record<string, CellDraft>>({});
  protected readonly weekDraft = signal('');

  protected readonly dayNames = DAY_NAMES;
  protected readonly dirty = computed(() => Object.keys(this.drafts()).length > 0);
  protected readonly editable = computed(() => {
    const s = this.detail()?.status;
    return s === 'review' || s === 'published';
  });
  protected readonly frozen = computed(() => !this.editable() || this.publishing() !== '');
  protected readonly activeMutators = computed(() => this.catalog.mutators().filter((m) => m.active));
  protected readonly activeZones = computed(() => this.catalog.zones().filter((z) => z.active));
  protected readonly canPublish = computed(() => {
    const d = this.detail();
    return !!d && this.editable() && d.problems.length === 0 && !this.dirty() && !this.busy();
  });

  protected get uploadId(): number {
    return Number(this.id());
  }

  protected get imageUrl(): string {
    return this.uploads.imageUrl(this.uploadId);
  }

  /** Wait between status checks after a publish, and how many checks before giving up. */
  protected pollMs = 2000;
  protected pollMax = 30;
  private destroyed = false;

  constructor() {
    inject(DestroyRef).onDestroy(() => (this.destroyed = true));
  }

  ngOnInit(): void {
    void this.load();
  }

  protected async load(): Promise<void> {
    this.loading.set(true);
    this.loadError.set('');
    try {
      const [detail] = await Promise.all([this.uploads.get(this.uploadId), this.catalog.load()]);
      this.setDetail(detail);
    } catch (err) {
      this.loadError.set(errorMessage(err));
    } finally {
      this.loading.set(false);
    }
  }

  private setDetail(d: UploadDetail): void {
    this.detail.set(d);
    this.weekDraft.set(d.week_start);
  }

  // ---- display helpers ----

  protected cellText(row: ReviewRow, c: ReviewCell): string {
    return this.drafts()[cellKey(row.row, c.day)]?.text ?? c.raw_text;
  }

  protected cellMutator(row: ReviewRow, c: ReviewCell): string {
    return this.drafts()[cellKey(row.row, c.day)]?.mutator ?? c.mutator;
  }

  protected lowConfidence(c: ReviewCell): boolean {
    return !c.corrected_by_admin && c.confidence !== null && c.confidence < LOW_CONFIDENCE;
  }

  protected dayName(day: number): string {
    return DAY_NAMES[day - 1] ?? `Día ${day}`;
  }

  /** Active employees the row may be assigned to: those of its zone, or all when it has none. */
  protected employeesFor(row: ReviewRow): { id: number; name: string }[] {
    return this.catalog
      .employees()
      .filter((e) => e.active && (row.zone_id === null || e.zone_id === row.zone_id))
      .map((e) => ({ id: e.id, name: e.display_name }));
  }

  protected value(e: Event): string {
    return (e.target as HTMLInputElement | HTMLSelectElement).value;
  }

  // ---- cell edits (kept locally until saved) ----

  protected editCell(row: ReviewRow, c: ReviewCell, change: CellDraft): void {
    const key = cellKey(row.row, c.day);
    const next = { ...this.drafts()[key], ...change };
    const same =
      (next.text === undefined || next.text === c.raw_text) && (next.mutator === undefined || next.mutator === c.mutator);
    this.drafts.update((all) => {
      const copy = { ...all };
      if (same) {
        delete copy[key];
      } else {
        copy[key] = next;
      }
      return copy;
    });
  }

  protected async saveCells(): Promise<void> {
    const edits: CellEdit[] = Object.entries(this.drafts()).map(([key, d]) => {
      const [row, day] = key.split(':').map(Number);
      return { row, day, ...d };
    });
    if (edits.length === 0) {
      return;
    }
    const saved = await this.run(() => this.uploads.saveCells(this.uploadId, edits));
    if (saved) {
      this.drafts.set({});
    }
  }

  // ---- rows, names and zones ----

  protected assignEmployee(row: ReviewRow, value: string): void {
    if (value) {
      void this.saveRow({ row: row.row, employee_id: Number(value) });
    }
  }

  protected assignZone(row: ReviewRow, value: string): void {
    if (value) {
      void this.saveRow({ row: row.row, zone_id: Number(value) });
    }
  }

  protected acceptProposal(row: ReviewRow): void {
    void this.saveRow({ row: row.row, accept_proposal: true });
  }

  private async saveRow(edit: RowEdit): Promise<void> {
    if (await this.run(() => this.uploads.saveRows(this.uploadId, [edit]))) {
      // New zones and employees may have been created.
      await this.catalog.load().catch(() => undefined);
    }
  }

  // ---- week ----

  protected async saveWeek(): Promise<void> {
    const value = this.weekDraft();
    const date = new Date(`${value}T00:00:00`);
    if (!value || Number.isNaN(date.getTime()) || date.getDay() !== 1) {
      this.error.set('La semana debe empezar en lunes.');
      return;
    }
    await this.run(() => this.uploads.saveWeek(this.uploadId, value));
  }

  // ---- publish ----

  protected askPublish(): void {
    this.confirming.set(true);
  }

  protected cancelPublish(): void {
    this.confirming.set(false);
  }

  protected async publish(): Promise<void> {
    const d = this.detail();
    if (!d || this.busy()) {
      return;
    }
    const weekLabel = `${d.week_start} al ${d.week_end}`;
    this.confirming.set(false);
    this.busy.set(true);
    this.error.set('');
    this.notice.set('');
    this.publishProblemList.set([]);
    this.publishing.set(`Publicando la semana del ${weekLabel}…`);
    try {
      const firstTime = d.status === 'review';
      await this.uploads.publish(this.uploadId);
      if (!firstTime) {
        await this.leave('Publicación en curso. Solo recibirán aviso quienes tuvieron cambios.');
        return;
      }
      const outcome = await this.waitPublished();
      if (outcome === 'published') {
        await this.leave(`Semana del ${weekLabel} publicada. Los colaboradores con cambios recibirán su aviso.`);
      } else if (outcome === 'timeout') {
        await this.leave('La publicación sigue en curso; su estado se actualiza en la lista.');
      }
    } catch (err) {
      this.error.set(errorMessage(err));
      this.publishProblemList.set(publishProblems(err));
    } finally {
      this.publishing.set('');
      this.busy.set(false);
    }
  }

  /** Hands the message to the upload list and goes there, unless the page is already gone. */
  private async leave(message: string): Promise<void> {
    if (this.destroyed) {
      return;
    }
    this.publishNotice.set(message);
    await this.router.navigateByUrl('/admin/subir');
  }

  /** Polls the upload until the publish job leaves 'review'; a 'failed' outcome shows its error here. */
  private async waitPublished(): Promise<'published' | 'failed' | 'timeout' | 'destroyed'> {
    for (let i = 0; i < this.pollMax && !this.destroyed; i++) {
      await new Promise<void>((resolve) => setTimeout(resolve, this.pollMs));
      if (this.destroyed) {
        break;
      }
      let d: UploadDetail;
      try {
        d = await this.uploads.get(this.uploadId);
      } catch {
        continue; // a failed check is not a failed publish: try again
      }
      if (d.status === 'review') {
        continue;
      }
      this.setDetail(d);
      if (d.status === 'published') {
        return 'published';
      }
      this.error.set(d.error ? `La publicación falló: ${d.error}` : 'La publicación falló.');
      return 'failed';
    }
    return this.destroyed ? 'destroyed' : 'timeout';
  }

  /** Runs a correction with the busy flag and the server error; true when it was saved. */
  private async run(work: () => Promise<UploadDetail>): Promise<boolean> {
    this.busy.set(true);
    this.error.set('');
    this.notice.set('');
    try {
      this.setDetail(await work());
      return true;
    } catch (err) {
      this.error.set(errorMessage(err));
      return false;
    } finally {
      this.busy.set(false);
    }
  }
}
