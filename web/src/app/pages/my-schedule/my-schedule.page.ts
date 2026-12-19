import { DOCUMENT } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  InjectionToken,
  afterNextRender,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';

import { ApiError, toApiError } from '../../core/api/api-error';
import { MyDay, MySchedule, MyScheduleService, WeekChoice } from '../../core/me/my-schedule.service';

export const ADSTERRA_SCRIPT_SRC = new InjectionToken<string>('ADSTERRA_SCRIPT_SRC', {
  providedIn: 'root',
  factory: () => 'https://bauval.org/22/6f514b9faff1824735631697a621c23a',
});

type AdWindow = Window & { atOptions?: Record<string, unknown> };

const DAY_NAMES = ['Lunes', 'Martes', 'Miércoles', 'Jueves', 'Viernes', 'Sábado', 'Domingo'];
const MSG_NOT_PUBLISHED = 'Todavía no hay un horario publicado para esta semana.';

/** /mi-horario: the employee's week (current or next) as a simple table, with Compartir for the PNG. */
@Component({
  selector: 'app-my-schedule-page',
  templateUrl: './my-schedule.page.html',
  styleUrl: './my-schedule.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MySchedulePage {
  private readonly service = inject(MyScheduleService);
  private readonly doc = inject(DOCUMENT);
  private readonly adScriptSrc = inject(ADSTERRA_SCRIPT_SRC);
  private readonly adSlot = viewChild<ElementRef<HTMLElement>>('adSlot');

  protected readonly week = signal<WeekChoice>('current');
  protected readonly loading = signal(true);
  protected readonly schedule = signal<MySchedule | null>(null);
  /** Why there is nothing to show: no published schedule yet, or a failure. */
  protected readonly emptyMessage = signal('');
  protected readonly shareMessage = signal('');
  protected readonly sharing = signal(false);
  protected readonly hasTentative = computed(
    () => this.schedule()?.days.some((d) => d.kind === 'work' && d.lunch_tentative) ?? false,
  );

  private loadSeq = 0;

  constructor() {
    void this.load();
    afterNextRender(() => this.mountAd());
  }

  private mountAd(): void {
    const slot = this.adSlot()?.nativeElement;
    if (!this.adScriptSrc || !slot) {
      return;
    }
    const adKey = this.adScriptSrc.split('/').pop() ?? '';
    const win = this.doc.defaultView as AdWindow | null;
    if (win && adKey) {
      win.atOptions = {
        key: adKey,
        format: 'iframe',
        height: 50,
        width: 320,
        params: {},
      };
    }
    const script = this.doc.createElement('script');
    script.setAttribute('data-cfasync', 'false');
    script.src = this.adScriptSrc;
    slot.appendChild(script);
  }

  protected choose(week: WeekChoice): void {
    if (week !== this.week()) {
      this.week.set(week);
      void this.load();
    }
  }

  protected dayName(d: MyDay): string {
    return DAY_NAMES[d.day - 1] ?? '';
  }

  /** "dd/mm" of an ISO date (yyyy-mm-dd). */
  protected shortDate(iso: string): string {
    const [, m, d] = iso.split('-');
    return `${d}/${m}`;
  }

  protected lunch(d: MyDay): string {
    // As in the PNG: a tentative lunch shows only its start.
    if (d.lunch_start && d.lunch_tentative) {
      return d.lunch_start;
    }
    return d.lunch_start && d.lunch_end ? `${d.lunch_start} – ${d.lunch_end}` : '—';
  }

  /** "dd/mm/yyyy hh:mm" of the update timestamp as the server wrote it (already in the business time zone). */
  protected updated(s: MySchedule): string {
    const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(s.updated_at ?? '');
    return m ? `${m[3]}/${m[2]}/${m[1]} ${m[4]}:${m[5]}` : '';
  }

  private async load(): Promise<void> {
    const seq = ++this.loadSeq;
    this.loading.set(true);
    this.schedule.set(null);
    this.emptyMessage.set('');
    this.shareMessage.set('');
    try {
      const s = await this.service.get(this.week());
      if (seq === this.loadSeq) {
        this.schedule.set(s);
      }
    } catch (e: unknown) {
      if (seq === this.loadSeq) {
        const err = toApiError(e);
        this.emptyMessage.set(err.status === 404 ? MSG_NOT_PUBLISHED : this.failureText(err));
      }
    } finally {
      if (seq === this.loadSeq) {
        this.loading.set(false);
      }
    }
  }

  private failureText(err: ApiError): string {
    // Offline without a cached copy, the service worker answers 504 (the browser itself, status 0).
    return err.status === 0 || err.status === 504
      ? 'Sin conexión: no hay un horario guardado en este dispositivo para esta semana.'
      : err.message;
  }

  /** Shares the PNG with the system sheet when the browser can share files; otherwise it downloads it. */
  protected async share(): Promise<void> {
    const s = this.schedule();
    if (!s || this.sharing()) {
      return;
    }
    this.sharing.set(true);
    this.shareMessage.set('');
    try {
      const blob = await this.service.png(this.week());
      const filename = `horario-${s.week_start}.png`;
      const file = new File([blob], filename, { type: 'image/png' });
      const nav = this.doc.defaultView?.navigator;
      if (nav && typeof nav.share === 'function' && typeof nav.canShare === 'function' && nav.canShare({ files: [file] })) {
        await nav.share({ files: [file], title: 'Mi horario' });
      } else {
        this.download(blob, filename);
      }
    } catch (e: unknown) {
      // Closing the share sheet rejects with AbortError: not a failure.
      if (!(e instanceof DOMException && e.name === 'AbortError')) {
        this.shareMessage.set(e instanceof DOMException ? 'No se pudo compartir la imagen.' : toApiError(e).message);
      }
    } finally {
      this.sharing.set(false);
    }
  }

  private download(blob: Blob, filename: string): void {
    const url = URL.createObjectURL(blob);
    const a = this.doc.createElement('a');
    a.href = url;
    a.download = filename;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url));
  }
}
