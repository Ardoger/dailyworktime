import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRouteSnapshot, NavigationEnd, Router, RouterLink } from '@angular/router';
import { filter, map } from 'rxjs';

export interface Crumb {
  label: string;
  /** Absent on the last crumb and on the ones that are not pages. */
  url?: string;
}

/** Horarios › <page>, from the breadcrumb data of the routes. */
@Component({
  selector: 'app-breadcrumb',
  imports: [RouterLink],
  templateUrl: './breadcrumb.component.html',
  styleUrl: './breadcrumb.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class BreadcrumbComponent {
  private readonly router = inject(Router);

  protected readonly crumbs = toSignal(
    this.router.events.pipe(
      filter((e) => e instanceof NavigationEnd),
      map(() => collect(this.router.routerState.snapshot.root)),
    ),
    { initialValue: collect(this.router.routerState.snapshot.root) },
  );
}

function collect(root: ActivatedRouteSnapshot): Crumb[] {
  const out: Crumb[] = [{ label: 'Horarios', url: '/inicio' }];
  const segments: string[] = [];
  for (let route: ActivatedRouteSnapshot | null = root; route; route = route.firstChild) {
    segments.push(...route.url.map((s) => s.path));
    // routeConfig.data, not route.data: empty-path children inherit the parent's data.
    const label: unknown = route.routeConfig?.data?.['breadcrumb'];
    if (typeof label === 'string') {
      out.push({ label, url: '/' + segments.join('/') });
    }
  }
  // The last crumb is the current page: it is not a link.
  const last = out.length - 1;
  return out.map((c, i) => (i === last ? { label: c.label } : c));
}
