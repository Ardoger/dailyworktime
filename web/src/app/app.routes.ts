import { Routes } from '@angular/router';

import { adminGuard } from './core/auth/admin.guard';
import { authGuard } from './core/auth/auth.guard';
import { employeeGuard } from './core/auth/employee.guard';

// Paths are in Spanish so they never clash with the /api routes that share the origin.
// `bare` routes render without any navigation. `employee` routes show employees their own (SKU, Mi horario) instead of
// the admin layout (sidebar, topnav).
export const routes: Routes = [
  { path: '', pathMatch: 'full', redirectTo: 'sku' },
  {
    path: 'sku',
    title: 'SKU · Horarios',
    data: { employee: true, breadcrumb: 'SKU' },
    canActivate: [authGuard],
    loadComponent: () => import('./pages/sku/sku.page').then((m) => m.SkuPage),
  },
  {
    path: 'sku/agregar',
    title: 'Agregar SKU · Horarios',
    data: { employee: true, breadcrumb: 'Agregar SKU' },
    canActivate: [authGuard],
    loadComponent: () => import('./pages/sku-add/sku-add.page').then((m) => m.SkuAddPage),
  },
  {
    path: 'sku/agregar/:sku',
    title: 'Agregar SKU · Horarios',
    data: { employee: true, breadcrumb: 'Agregar SKU' },
    canActivate: [authGuard],
    loadComponent: () => import('./pages/sku-add/sku-add.page').then((m) => m.SkuAddPage),
  },
  {
    path: 'entrar',
    title: 'Entrar · Horarios',
    data: { bare: true },
    loadComponent: () => import('./pages/login/login.page').then((m) => m.LoginPage),
  },
  {
    path: 'recuperar',
    title: 'Recuperar contraseña · Horarios',
    data: { bare: true },
    loadComponent: () => import('./pages/recover/recover.page').then((m) => m.RecoverPage),
  },
  {
    path: 'restablecer',
    title: 'Nueva contraseña · Horarios',
    data: { bare: true },
    loadComponent: () => import('./pages/reset/reset.page').then((m) => m.ResetPage),
  },
  {
    path: 'mi-horario',
    title: 'Mi horario · Horarios',
    data: { employee: true },
    canActivate: [employeeGuard],
    loadComponent: () => import('./pages/my-schedule/my-schedule.page').then((m) => m.MySchedulePage),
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
    path: 'admin/subir',
    title: 'Subir / Revisar · Horarios',
    data: { breadcrumb: 'Subir / Revisar' },
    canActivate: [adminGuard],
    loadComponent: () => import('./pages/upload/upload.page').then((m) => m.UploadPage),
  },
  {
    path: 'admin/revision/:id',
    title: 'Revisión · Horarios',
    data: { breadcrumb: 'Revisión' },
    canActivate: [adminGuard],
    loadComponent: () => import('./pages/review/review.page').then((m) => m.ReviewPage),
  },
  {
    path: 'admin/semanas',
    title: 'Semanas · Horarios',
    data: { breadcrumb: 'Semanas' },
    canActivate: [adminGuard],
    loadComponent: () => import('./pages/weeks/weeks.page').then((m) => m.WeeksPage),
  },
  {
    path: 'admin/semana/:start',
    title: 'Semana · Horarios',
    data: { breadcrumb: 'Semana' },
    canActivate: [adminGuard],
    loadComponent: () => import('./pages/week/week.page').then((m) => m.WeekPage),
  },
  {
    path: 'admin/colaboradores',
    title: 'Colaboradores · Horarios',
    data: { breadcrumb: 'Colaboradores' },
    canActivate: [adminGuard],
    loadComponent: () => import('./pages/staff/staff.page').then((m) => m.StaffPage),
  },
  {
    path: 'proximamente/:section',
    title: 'Próximamente · Horarios',
    data: { breadcrumb: 'Próximamente' },
    canActivate: [adminGuard],
    loadComponent: () => import('./pages/soon/soon.page').then((m) => m.SoonPage),
  },
  { path: '**', redirectTo: 'sku' },
];
