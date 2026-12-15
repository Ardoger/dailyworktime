import { inject } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';

import { SessionService } from './session.service';

/** Lets employees in; a visitor goes to /entrar and an admin to their own home. A convenience only: the API checks every request. */
export const employeeGuard: CanActivateFn = async (_route, state) => {
  const router = inject(Router);
  const me = await inject(SessionService).load();
  if (me?.role === 'employee') {
    return true;
  }
  if (me?.role === 'admin') {
    return router.createUrlTree(['/inicio']);
  }
  return router.createUrlTree(['/entrar'], { queryParams: { volver: state.url } });
};
