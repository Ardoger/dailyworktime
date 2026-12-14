import { HttpErrorResponse, HttpInterceptorFn } from '@angular/common/http';
import { inject } from '@angular/core';
import { Router } from '@angular/router';
import { catchError, throwError } from 'rxjs';

import { API_BASE } from '../api/api.service';
import { SessionService } from './session.service';

/**
 * A 401 from the API means the session expired or was closed: forget it and go to /entrar, coming back afterwards.
 * The /api/auth calls answer 401 as part of their normal flow (failed login, no session yet), so they are left alone.
 */
export const unauthorizedInterceptor: HttpInterceptorFn = (req, next) => {
  const router = inject(Router);
  const session = inject(SessionService);
  return next(req).pipe(
    catchError((err: unknown) => {
      if (err instanceof HttpErrorResponse && err.status === 401 && !req.url.startsWith(`${API_BASE}/auth/`)) {
        session.clear();
        if (!router.url.startsWith('/entrar')) {
          void router.navigate(['/entrar'], { queryParams: { volver: router.url } });
        }
      }
      return throwError(() => err);
    }),
  );
};
