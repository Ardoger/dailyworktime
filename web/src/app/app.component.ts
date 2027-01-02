import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRouteSnapshot, NavigationEnd, Router, RouterOutlet } from '@angular/router';
import { filter, map } from 'rxjs';

import { SessionService } from './core/auth/session.service';
import { LayoutService } from './core/services/layout.service';
import { ThemeService } from './core/services/theme.service';
import { EmployeeNavComponent } from './layout/employee-nav/employee-nav.component';
import { PageHeadingComponent } from './layout/page-heading/page-heading.component';
import { SidebarComponent } from './layout/sidebar/sidebar.component';
import { TopnavComponent } from './layout/topnav/topnav.component';

type Shell = 'admin' | 'employee' | 'bare';

/** What surrounds the deepest active route, from its data (bare, employee) and the role of who is signed in. */
function shellOf(route: ActivatedRouteSnapshot, isAdmin: boolean): Shell {
  let r = route;
  while (r.firstChild) {
    r = r.firstChild;
  }
  if (r.data['bare'] === true) {
    return 'bare';
  }
  return r.data['employee'] === true && !isAdmin ? 'employee' : 'admin';
}

@Component({
  selector: 'app-root',
  imports: [RouterOutlet, SidebarComponent, TopnavComponent, PageHeadingComponent, EmployeeNavComponent],
  templateUrl: './app.component.html',
  styleUrl: './app.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppComponent {
  protected readonly layout = inject(LayoutService);
  private readonly router = inject(Router);
  private readonly session = inject(SessionService);

  // Read on each navigation, once the guards know the session: signing out does not redraw the page being left.
  protected readonly shell = toSignal(
    this.router.events.pipe(
      filter((e) => e instanceof NavigationEnd),
      map(() => shellOf(this.router.routerState.snapshot.root, this.session.isAdmin())),
    ),
    { initialValue: 'admin' as Shell },
  );

  constructor() {
    // Created here so the theme class is on <html> from the start.
    inject(ThemeService);
  }
}
