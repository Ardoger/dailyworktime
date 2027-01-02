import { inject } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';

import { SessionService } from './session.service';

/** Lets admins in; a visitor goes to /entrar and an employee to /sku. A convenience only: the API checks every request. */
export const adminGuard: CanActivateFn = async (_route, state) => {
  const router = inject(Router);
  const me = await inject(SessionService).load();
  if (me?.role === 'admin') {
    return true;
  }
  if (me?.role === 'employee') {
    return router.createUrlTree(['/sku']);
  }
  return router.createUrlTree(['/entrar'], { queryParams: { volver: state.url } });
};
