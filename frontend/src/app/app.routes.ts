import { Routes } from '@angular/router';
import { authGuard } from './core/auth.store';

export const routes: Routes = [
  { path: 'login', loadComponent: () => import('./features/auth/login').then((m) => m.Login) },
  {
    path: '',
    canActivate: [authGuard],
    loadComponent: () => import('./features/shell/shell').then((m) => m.Shell),
    children: [
      { path: '', pathMatch: 'full', redirectTo: 'board' },
      {
        path: '',
        loadComponent: () => import('./features/shell/project-gate').then((m) => m.ProjectGate),
        children: [
          { path: 'board', loadComponent: () => import('./features/board/board').then((m) => m.Board) },
          { path: 'backlog', loadComponent: () => import('./features/backlog/backlog').then((m) => m.Backlog) },
          { path: 'roadmap', loadComponent: () => import('./features/roadmap/roadmap').then((m) => m.Roadmap) },
          { path: 'reports', loadComponent: () => import('./features/reports/reports').then((m) => m.Reports) },
          { path: 'retro', loadComponent: () => import('./features/retro/retro').then((m) => m.Retro) },
          { path: 'settings', loadComponent: () => import('./features/settings/settings').then((m) => m.Settings) },
        ],
      },
      { path: 'guide', loadComponent: () => import('./features/guide/guide').then((m) => m.Guide) },
    ],
  },
  { path: '**', redirectTo: '' },
];
