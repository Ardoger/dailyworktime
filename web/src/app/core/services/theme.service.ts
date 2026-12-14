import { DOCUMENT, Injectable, effect, inject, signal } from '@angular/core';

import { readStorage, writeStorage } from '../storage';

export type Theme = 'light' | 'dark';

/** Vien palettes (src/styles/_palettes.scss); each one has a light and a dark mode. */
export const PALETTES = [
  'bluenavy',
  'blueolympic',
  'blueyale',
  'greenlime',
  'greenmoss',
  'greysteel',
  'orangecarrot',
  'purplemonster',
  'redruby',
  'yellowgranola',
] as const;

export type Palette = (typeof PALETTES)[number];

export const DEFAULT_PALETTE: Palette = 'bluenavy';

export const THEME_STORAGE_KEY = 'dwt.theme';
export const PALETTE_STORAGE_KEY = 'dwt.palette';

export function isPalette(value: string | null): value is Palette {
  return value !== null && (PALETTES as readonly string[]).includes(value);
}

/**
 * Light/dark theme and Vien palette: classes on <html> (theme-* and palette-*, see styles/),
 * both persisted in localStorage.
 */
@Injectable({ providedIn: 'root' })
export class ThemeService {
  private readonly doc = inject(DOCUMENT);

  readonly theme = signal<Theme>(this.initialTheme());
  readonly palette = signal<Palette>(this.initialPalette());

  constructor() {
    effect(() => {
      const theme = this.theme();
      const root = this.doc.documentElement;
      root.classList.toggle('theme-dark', theme === 'dark');
      root.classList.toggle('theme-light', theme === 'light');
      writeStorage(THEME_STORAGE_KEY, theme);
    });
    effect(() => {
      const palette = this.palette();
      const root = this.doc.documentElement;
      for (const p of PALETTES) {
        root.classList.toggle(`palette-${p}`, p === palette);
      }
      writeStorage(PALETTE_STORAGE_KEY, palette);
    });
  }

  toggle(): void {
    this.theme.update((t) => (t === 'dark' ? 'light' : 'dark'));
  }

  setPalette(palette: Palette): void {
    this.palette.set(palette);
  }

  private initialTheme(): Theme {
    const stored = readStorage(THEME_STORAGE_KEY);
    if (stored === 'light' || stored === 'dark') {
      return stored;
    }
    const prefersDark = this.doc.defaultView?.matchMedia?.('(prefers-color-scheme: dark)').matches ?? false;
    return prefersDark ? 'dark' : 'light';
  }

  private initialPalette(): Palette {
    const stored = readStorage(PALETTE_STORAGE_KEY);
    return isPalette(stored) ? stored : DEFAULT_PALETTE;
  }
}
