import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  Injector,
  afterNextRender,
  afterRenderEffect,
  computed,
  effect,
  inject,
  input,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';

import { errorMessage } from '../../core/api/api-error';
import { SkuEntry, SkusService } from '../../core/skus/skus.service';
import { SkuDetailsComponent } from '../../shared/sku-entry/sku-details.component';
import { SkuPhotoComponent } from '../../shared/sku-entry/sku-photo.component';

/** How far below the screen the next page starts to load. */
const AHEAD = '200px';

/**
 * Every product with its latest capture, loaded page by page as the end of the list comes into view. While a product
 * is on screen it stays hidden, not destroyed, so coming back finds what was loaded, photos included, and the scroll.
 */
@Component({
  selector: 'app-sku-list',
  imports: [RouterLink, SkuDetailsComponent, SkuPhotoComponent],
  templateUrl: './sku-list.component.html',
  styleUrl: './sku-list.component.scss',
  host: { '[hidden]': '!active()' },
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SkuListComponent {
  private readonly skus = inject(SkusService);
  private readonly injector = inject(Injector);

  /** False while a product is being searched or shown. */
  readonly active = input.required<boolean>();

  protected readonly items = signal<SkuEntry[]>([]);
  protected readonly loading = signal(false);
  protected readonly error = signal('');
  /** Cursor of the next page: undefined before the first one and null after the last one. */
  private readonly next = signal<string | null | undefined>(undefined);

  protected readonly done = computed(() => this.next() === null);
  protected readonly status = computed(() => {
    if (this.loading()) {
      return 'Cargando productos…';
    }
    return this.done() && this.items().length > 0 ? 'No hay más productos.' : '';
  });

  private readonly end = viewChild.required<ElementRef<HTMLElement>>('end');
  private request?: Subscription;
  private scrollY = 0;

  constructor() {
    effect(() => {
      const active = this.active();
      untracked(() => (active ? this.enter() : this.leave()));
    });

    // A new observer always reports where the end is, so pages keep coming until they fill the screen. There is none
    // during a request, after a failure (that waits for the person) or after the last page.
    afterRenderEffect((onCleanup) => {
      if (!this.active() || !this.next() || this.loading() || this.error()) {
        return;
      }
      const observer = new IntersectionObserver(
        (seen) => {
          if (seen[seen.length - 1].isIntersecting) {
            this.load();
          }
        },
        { rootMargin: `0px 0px ${AHEAD} 0px` },
      );
      observer.observe(this.end().nativeElement);
      onCleanup(() => observer.disconnect());
    });

    inject(DestroyRef).onDestroy(() => this.request?.unsubscribe());
  }

  /** Asks for the next page, unless there is a request under way or nothing left. */
  protected load(): void {
    if (!this.active() || this.loading() || this.done()) {
      return;
    }
    this.loading.set(true);
    this.error.set('');
    this.request = this.skus.list(this.next() ?? undefined).subscribe({
      next: (page) => {
        this.items.update((known) => {
          const seen = new Set(known.map((e) => e.sku));
          return [...known, ...page.items.filter((e) => !seen.has(e.sku))];
        });
        this.next.set(page.next);
        this.loading.set(false);
      },
      error: (e: unknown) => {
        this.error.set(errorMessage(e));
        this.loading.set(false);
      },
    });
  }

  private enter(): void {
    if (this.items().length === 0) {
      this.load();
    } else {
      this.scrollAfterRender(this.scrollY);
    }
  }

  /** Runs before the list is hidden, so the scroll is still the one of the list. */
  private leave(): void {
    this.request?.unsubscribe();
    this.loading.set(false);
    if (this.items().length > 0) {
      this.scrollY = window.scrollY;
      this.scrollAfterRender(0);
    }
  }

  private scrollAfterRender(top: number): void {
    afterNextRender(() => window.scrollTo(0, top), { injector: this.injector });
  }
}
