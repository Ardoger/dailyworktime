import { Routes } from '@angular/router';

import { adminGuard } from './core/auth/admin.guard';

// Paths are in Spanish so they never clash with the /api routes that share the origin.
// `bare` routes render without the admin layout (sidebar, topnav).
export const routes: Routes = [
  { path: '', pathMatch: 'full', redirectTo: 'inicio' },
  {
    path: 'entrar',
    title: 'Entrar · Horarios',
    data: { bare: true },
    loadComponent: () => import('./pages/login/login.page').then((m) => m.LoginPage),
  },
  {
    path: 'inicio',
    title: 'Inicio · Horarios',
    data: { breadcrumb: 'Inicio' },
    canActivate: [adminGuard],
    loadComponent: () => import('./pages/home/home.page').then((m) => m.HomePage),
  },
  {
    path: 'admin/reglas',
    title: 'Reglas · Horarios',
    data: { breadcrumb: 'Reglas' },
    canActivate: [adminGuard],
    loadComponent: () => import('./pages/rules/rules.page').then((m) => m.RulesPage),
  },
  {
    path: 'proximamente/:section',
    title: 'Próximamente · Horarios',
    data: { breadcrumb: 'Próximamente' },
    canActivate: [adminGuard],
    loadComponent: () => import('./pages/soon/soon.page').then((m) => m.SoonPage),
  },
  { path: '**', redirectTo: 'inicio' },
];
