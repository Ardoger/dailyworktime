import { ChangeDetectionStrategy, Component, inject } from '@angular/core';

import { LayoutService } from '../../core/services/layout.service';
import { ThemeService } from '../../core/services/theme.service';

@Component({
  selector: 'app-topnav',
  templateUrl: './topnav.component.html',
  styleUrl: './topnav.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TopnavComponent {
  protected readonly layout = inject(LayoutService);
  protected readonly theme = inject(ThemeService);
}
