import { DatePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnInit, inject, signal } from '@angular/core';
import { RouterLink } from '@angular/router';

import { errorMessage } from '../../core/api/api-error';
import { WeekSummary, WeeksService } from '../../core/weeks/weeks.service';

/** The published weeks, newest first, each linking to its detail. */
@Component({
  selector: 'app-weeks-page',
  imports: [RouterLink, DatePipe],
  templateUrl: './weeks.page.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class WeeksPage implements OnInit {
  private readonly weeks = inject(WeeksService);

  protected readonly loading = signal(true);
  protected readonly loadError = signal('');
  protected readonly list = signal<WeekSummary[]>([]);
  /** Conflict count of the published version by week start; absent until (or unless) it loads. */
  protected readonly conflicts = signal<Record<string, number>>({});

  ngOnInit(): void {
    void this.load();
  }

  protected async load(): Promise<void> {
    this.loading.set(true);
    this.loadError.set('');
    try {
      const list = await this.weeks.list();
      this.list.set(list);
      this.loading.set(false);
      await Promise.all(list.filter((w) => w.published_version !== null).map((w) => this.loadConflicts(w)));
    } catch (err) {
      this.loadError.set(errorMessage(err));
    } finally {
      this.loading.set(false);
    }
  }

  private async loadConflicts(w: WeekSummary): Promise<void> {
    try {
      const d = await this.weeks.get(w.week_start, w.published_version ?? undefined);
      const total = d.zones.reduce((n, z) => n + z.conflicts.length, 0);
      this.conflicts.update((all) => ({ ...all, [w.week_start]: total }));
    } catch {
      // The count is a nicety: the row stays usable without it.
    }
  }
}
