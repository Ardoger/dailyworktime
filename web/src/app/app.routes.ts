import { Routes } from '@angular/router';

// Paths are in Spanish so they never clash with the /api routes that share the origin.
export const routes: Routes = [
  { path: '', pathMatch: 'full', redirectTo: 'inicio' },
  {
    path: 'inicio',
    title: 'Inicio · Horarios',
    data: { breadcrumb: 'Inicio' },
    loadComponent: () => import('./pages/home/home.page').then((m) => m.HomePage),
  },
  {
    path: 'proximamente/:section',
    title: 'Próximamente · Horarios',
    data: { breadcrumb: 'Próximamente' },
    loadComponent: () => import('./pages/soon/soon.page').then((m) => m.SoonPage),
  },
  { path: '**', redirectTo: 'inicio' },
];
