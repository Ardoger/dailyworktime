import { DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, DestroyRef, effect, inject, input, signal, untracked } from '@angular/core';
import { Router, RouterLink } from '@angular/router';

import { errorMessage } from '../../core/api/api-error';
import { CatalogService } from '../../core/catalog/catalog.service';
import {
  DeliveryStatus,
  PersonDelivery,
  WeekDay,
  WeekDetail,
  WeekEmployee,
  WeeksService,
} from '../../core/weeks/weeks.service';

const DELIVERY_LABELS: Record<DeliveryStatus, string> = {
  pending: 'Pendiente',
  sent: 'Enviado',
  failed: 'Falló, se reintenta',
  skipped: 'Omitido',
  unchanged: 'Sin cambios',
  no_link: 'Sin vínculo de Telegram',
  linked_late: 'Vinculada después de publicar',
};

const DAY_NAMES = ['Lunes', 'Martes', 'Miércoles', 'Jueves', 'Viernes', 'Sábado', 'Domingo'];
const HEX_COLOR = /^#[0-9a-f]{6}$/i;

/**
 * One week by zone: the grid with a ⚠ on the days with a conflict, the conflict table under each zone,
 * the per-person detail with the PNG preview, the PNG/ZIP downloads and the recalculation. Every text from
 * the image is rendered with interpolation (never innerHTML), so a name with markup shows as text.
 */
@Component({
  selector: 'app-week-page',
  imports: [RouterLink],
  templateUrl: './week.page.html',
  styleUrl: './week.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class WeekPage {
  private readonly weeks = inject(WeeksService);
  private readonly catalog = inject(CatalogService);
  private readonly router = inject(Router);
  private readonly doc = inject(DOCUMENT);

  /** Route parameter :start (the Monday) and the optional ?version= query parameter. */
  readonly start = input.required<string>();
  readonly version = input<string | undefined>();

  protected readonly dayNames = DAY_NAMES;
  protected readonly loading = signal(true);
  protected readonly loadError = signal('');
  protected readonly detail = signal<WeekDetail | null>(null);
  protected readonly error = signal('');
  protected readonly busy = signal(false);
  protected readonly confirming = signal(false);
  protected readonly selected = signal<WeekEmployee | null>(null);
  protected readonly selectedZone = signal('');
  protected readonly previewUrl = signal('');
  protected readonly previewError = signal('');
  protected readonly deliveries = signal<PersonDelivery[]>([]);
  protected readonly deliveriesError = signal('');
  private readonly mutatorColors = signal<Record<string, string>>({});

  constructor() {
    effect(() => {
      const start = this.start();
      const version = Number(this.version()) || undefined;
      untracked(() => void this.load(start, version));
    });
    inject(DestroyRef).onDestroy(() => this.clearPreview());
  }

  private async load(start: string, version?: number): Promise<void> {
    this.loading.set(true);
    this.loadError.set('');
    this.error.set('');
    this.confirming.set(false);
    this.selected.set(null);
    this.clearPreview();
    try {
      const [detail] = await Promise.all([this.weeks.get(start, version), this.loadMutators()]);
      this.detail.set(detail);
      await this.loadDeliveries(start, detail);
    } catch (err) {
      this.loadError.set(errorMessage(err));
    } finally {
      this.loading.set(false);
    }
  }

  /** Deliveries exist for the published version; a failure here must not hide the schedule. */
  private async loadDeliveries(start: string, detail: WeekDetail): Promise<void> {
    this.deliveries.set([]);
    this.deliveriesError.set('');
    if (detail.status !== 'published') {
      return;
    }
    try {
      this.deliveries.set((await this.weeks.deliveries(start)).people);
    } catch (err) {
      this.deliveriesError.set(errorMessage(err));
    }
  }

  protected deliveryLabel(p: PersonDelivery): string {
    return DELIVERY_LABELS[p.status] ?? p.status;
  }

  private async loadMutators(): Promise<void> {
    try {
      await this.catalog.load();
      const colors: Record<string, string> = {};
      for (const m of this.catalog.mutators()) {
        if (HEX_COLOR.test(m.color_hex)) {
          colors[m.code] = m.color_hex;
        }
      }
      this.mutatorColors.set(colors);
    } catch {
      // Colors are decoration: the grid still shows the mutator name.
    }
  }

  protected reload(): void {
    void this.load(this.start(), Number(this.version()) || undefined);
  }

  protected get published(): boolean {
    return this.detail()?.status === 'published';
  }

  protected dayName(day: number): string {
    return DAY_NAMES[day - 1] ?? `Día ${day}`;
  }

  protected color(d: WeekDay): string | null {
    return d.mutator ? (this.mutatorColors()[d.mutator] ?? null) : null;
  }

  /** What a cell shows besides the entry and lunch: the status code or the note. */
  protected extra(d: WeekDay): string {
    return d.note || d.status_code;
  }

  // ---- person detail ----

  protected async select(zone: string, e: WeekEmployee): Promise<void> {
    this.selected.set(e);
    this.selectedZone.set(zone);
    this.clearPreview();
    this.previewError.set('');
    if (!this.published) {
      return;
    }
    try {
      const blob = await this.weeks.png(this.start(), e.id);
      if (this.selected()?.id === e.id) {
        this.previewUrl.set(URL.createObjectURL(blob));
      }
    } catch (err) {
      this.previewError.set(errorMessage(err));
    }
  }

  private clearPreview(): void {
    const url = this.previewUrl();
    if (url) {
      URL.revokeObjectURL(url);
      this.previewUrl.set('');
    }
  }

  // ---- downloads ----

  protected async downloadPng(): Promise<void> {
    const e = this.selected();
    if (!e) {
      return;
    }
    await this.download(() => this.weeks.png(this.start(), e.id), `horario-${this.start()}-${e.id}.png`);
  }

  protected async downloadZip(): Promise<void> {
    await this.download(() => this.weeks.zip(this.start()), `horarios-${this.start()}.zip`);
  }

  private async download(fetch: () => Promise<Blob>, name: string): Promise<void> {
    this.busy.set(true);
    this.error.set('');
    try {
      const url = URL.createObjectURL(await fetch());
      const a = this.doc.createElement('a');
      a.href = url;
      a.download = name;
      a.click();
      URL.revokeObjectURL(url);
    } catch (err) {
      this.error.set(errorMessage(err));
    } finally {
      this.busy.set(false);
    }
  }

  // ---- recalculation ----

  protected async recalculate(): Promise<void> {
    this.busy.set(true);
    this.error.set('');
    try {
      const d = await this.weeks.recalculate(this.start());
      this.confirming.set(false);
      await this.router.navigate(['/admin/semana', this.start()], { queryParams: { version: d.version } });
    } catch (err) {
      this.error.set(errorMessage(err));
      this.confirming.set(false);
    } finally {
      this.busy.set(false);
    }
  }
}
