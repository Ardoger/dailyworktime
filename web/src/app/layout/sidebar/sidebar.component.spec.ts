import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { SidebarComponent } from './sidebar.component';

describe('SidebarComponent', () => {
  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [provideRouter([])] });
  });

  it('renders the menu in Spanish with the future sections', () => {
    const fixture = TestBed.createComponent(SidebarComponent);
    fixture.detectChanges();
    const el: HTMLElement = fixture.nativeElement;

    const labels = Array.from(el.querySelectorAll('.nav .label')).map((n) => n.textContent?.trim());
    expect(labels).toEqual(['Inicio', 'Subir', 'Semanas', 'Colaboradores', 'Reglas']);

    const hrefs = Array.from(el.querySelectorAll<HTMLAnchorElement>('.nav a')).map((a) => a.getAttribute('href'));
    expect(hrefs).toEqual([
      '/inicio',
      '/proximamente/subir',
      '/proximamente/semanas',
      '/proximamente/colaboradores',
      '/proximamente/reglas',
    ]);
  });
});
