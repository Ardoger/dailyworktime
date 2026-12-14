import { TestBed } from '@angular/core/testing';

import { DEFAULT_PALETTE, PALETTE_STORAGE_KEY, PALETTES, THEME_STORAGE_KEY, ThemeService, isPalette } from './theme.service';

describe('ThemeService', () => {
  const root = document.documentElement;
  let initialClasses: string;

  function setup(storedPalette: string | null, storedTheme: string | null = 'light'): ThemeService {
    for (const [key, value] of [
      [PALETTE_STORAGE_KEY, storedPalette],
      [THEME_STORAGE_KEY, storedTheme],
    ] as const) {
      if (value === null) {
        localStorage.removeItem(key);
      } else {
        localStorage.setItem(key, value);
      }
    }
    const service = TestBed.inject(ThemeService);
    TestBed.tick();
    return service;
  }

  beforeEach(() => {
    initialClasses = root.className;
  });

  afterEach(() => {
    root.className = initialClasses;
    localStorage.removeItem(PALETTE_STORAGE_KEY);
    localStorage.removeItem(THEME_STORAGE_KEY);
  });

  it('lists the 10 Vien palettes', () => {
    expect(PALETTES.length).toBe(10);
    expect(PALETTES).toContain('bluenavy');
    expect(isPalette('redruby')).toBeTrue();
    expect(isPalette('pink')).toBeFalse();
    expect(isPalette(null)).toBeFalse();
  });

  it('starts with bluenavy when no palette is stored', () => {
    const service = setup(null);
    expect(service.palette()).toBe(DEFAULT_PALETTE);
    expect(root.classList).toContain('palette-bluenavy');
  });

  it('ignores an unknown stored palette', () => {
    const service = setup('pink');
    expect(service.palette()).toBe('bluenavy');
  });

  it('restores the stored palette', () => {
    const service = setup('greenmoss');
    expect(service.palette()).toBe('greenmoss');
    expect(root.classList).toContain('palette-greenmoss');
  });

  it('switches the palette class on <html> and persists it', () => {
    const service = setup(null);
    service.setPalette('purplemonster');
    TestBed.tick();

    expect(root.classList).toContain('palette-purplemonster');
    expect(root.classList).not.toContain('palette-bluenavy');
    expect(PALETTES.filter((p) => root.classList.contains(`palette-${p}`))).toEqual(['purplemonster']);
    expect(localStorage.getItem(PALETTE_STORAGE_KEY)).toBe('purplemonster');
  });

  it('keeps the palette when toggling light and dark', () => {
    const service = setup('orangecarrot', 'light');
    service.toggle();
    TestBed.tick();

    expect(service.theme()).toBe('dark');
    expect(root.classList).toContain('theme-dark');
    expect(root.classList).not.toContain('theme-light');
    expect(root.classList).toContain('palette-orangecarrot');
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe('dark');
  });

  it('exposes the palette colors as CSS variables', () => {
    const service = setup('bluenavy', 'light');
    expect(service.palette()).toBe('bluenavy');
    const style = getComputedStyle(root);
    expect(style.getPropertyValue('--vien-theme-color-1').trim()).toBe('#00365a');
    expect(style.getPropertyValue('--color-primary').trim()).not.toBe('');
  });
});
