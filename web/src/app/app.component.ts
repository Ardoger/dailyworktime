import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { RouterOutlet } from '@angular/router';

import { LayoutService } from './core/services/layout.service';
import { ThemeService } from './core/services/theme.service';
import { PageHeadingComponent } from './layout/page-heading/page-heading.component';
import { SidebarComponent } from './layout/sidebar/sidebar.component';
import { TopnavComponent } from './layout/topnav/topnav.component';

@Component({
  selector: 'app-root',
  imports: [RouterOutlet, SidebarComponent, TopnavComponent, PageHeadingComponent],
  templateUrl: './app.component.html',
  styleUrl: './app.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppComponent {
  protected readonly layout = inject(LayoutService);

  constructor() {
    // Created here so the theme class is on <html> from the start.
    inject(ThemeService);
  }
}
