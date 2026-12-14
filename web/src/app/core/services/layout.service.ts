import { Injectable, signal } from '@angular/core';

import { readStorage, writeStorage } from '../storage';

export const SIDEBAR_STORAGE_KEY = 'dwt.sidebarCollapsed';

/** Same breakpoint as the shell styles: below it the sidebar becomes a drawer. */
export const NARROW_QUERY = '(max-width: 767.98px)';

/** Shell state shared by the sidebar and the top bar. */
@Injectable({ providedIn: 'root' })
export class LayoutService {
  readonly sidebarCollapsed = signal(readStorage(SIDEBAR_STORAGE_KEY) === 'true');
  /** True below 768 px, where the sidebar is an off-canvas drawer. */
  readonly narrow = signal(false);
  readonly drawerOpen = signal(false);

  constructor() {
    if (typeof matchMedia === 'function') {
      const query = matchMedia(NARROW_QUERY);
      this.narrow.set(query.matches);
      query.addEventListener?.('change', (e) => {
        this.narrow.set(e.matches);
        if (!e.matches) {
          this.drawerOpen.set(false);
        }
      });
    }
  }

  toggleSidebar(): void {
    this.sidebarCollapsed.update((c) => !c);
    writeStorage(SIDEBAR_STORAGE_KEY, String(this.sidebarCollapsed()));
  }

  /** The menu button: opens the drawer on narrow screens, collapses the sidebar otherwise. */
  toggleMenu(): void {
    if (this.narrow()) {
      this.drawerOpen.update((o) => !o);
    } else {
      this.toggleSidebar();
    }
  }

  closeDrawer(): void {
    this.drawerOpen.set(false);
  }
}
