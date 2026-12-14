import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { RouterLink, RouterLinkActive } from '@angular/router';

import { LayoutService } from '../../core/services/layout.service';

interface NavItem {
  path: string;
  label: string;
  /** simple-line-icons class. */
  icon: string;
}

@Component({
  selector: 'app-sidebar',
  imports: [RouterLink, RouterLinkActive],
  templateUrl: './sidebar.component.html',
  styleUrl: './sidebar.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SidebarComponent {
  protected readonly layout = inject(LayoutService);

  // The admin sections of the plan are not built yet: they all lead to the "Próximamente" page.
  protected readonly items: readonly NavItem[] = [
    { path: '/inicio', label: 'Inicio', icon: 'simple-icon-home' },
    { path: '/proximamente/subir', label: 'Subir', icon: 'simple-icon-cloud-upload' },
    { path: '/proximamente/semanas', label: 'Semanas', icon: 'simple-icon-calendar' },
    { path: '/proximamente/colaboradores', label: 'Colaboradores', icon: 'simple-icon-people' },
    { path: '/proximamente/reglas', label: 'Reglas', icon: 'simple-icon-settings' },
  ];

  /** Labels are hidden only on the desktop collapsed rail; the drawer always shows them. */
  protected iconOnly(): boolean {
    return this.layout.sidebarCollapsed() && !this.layout.narrow();
  }
}
