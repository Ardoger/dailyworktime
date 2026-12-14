import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRouteSnapshot, NavigationEnd, Router, RouterOutlet } from '@angular/router';
import { filter, map } from 'rxjs';

import { LayoutService } from './core/services/layout.service';
import { ThemeService } from './core/services/theme.service';
import { PageHeadingComponent } from './layout/page-heading/page-heading.component';
import { SidebarComponent } from './layout/sidebar/sidebar.component';
import { TopnavComponent } from './layout/topnav/topnav.component';

/** True when the deepest active route asks for no admin layout (data.bare). */
function isBare(route: ActivatedRouteSnapshot): boolean {
  let r = route;
  while (r.firstChild) {
    r = r.firstChild;
  }
  return r.data['bare'] === true;
}

@Component({
  selector: 'app-root',
  imports: [RouterOutlet, SidebarComponent, TopnavComponent, PageHeadingComponent],
  templateUrl: './app.component.html',
  styleUrl: './app.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppComponent {
  protected readonly layout = inject(LayoutService);
  private readonly router = inject(Router);

  protected readonly bare = toSignal(
    this.router.events.pipe(
      filter((e) => e instanceof NavigationEnd),
      map(() => isBare(this.router.routerState.snapshot.root)),
    ),
    { initialValue: false },
  );

  constructor() {
    // Created here so the theme class is on <html> from the start.
    inject(ThemeService);
  }
}
