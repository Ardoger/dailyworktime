import { inject } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';

import { SessionService } from './session.service';

/** Lets any signed-in user in and sends everyone else to /entrar. A convenience only: the API checks every request. */
export const authGuard: CanActivateFn = async (_route, state) => {
  const router = inject(Router);
  if (await inject(SessionService).load()) {
    return true;
  }
  return router.createUrlTree(['/entrar'], { queryParams: { volver: state.url } });
};
