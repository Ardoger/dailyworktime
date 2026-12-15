import { HttpErrorResponse } from '@angular/common/http';

/** The error body of the Go API: {"error": "message"}, or {"error": {code, message}}. */
interface ApiErrorBody {
  error?: string | { code?: string; message?: string };
}

/** The error type of ApiService: every failed call surfaces as one of these. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly code?: string,
    /** The decoded error body, for the few callers that need more than the message (a 409 with an id). */
    readonly body?: unknown,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

/** Maps an HTTP failure to an ApiError with a Spanish message for the UI. */
export function toApiError(err: unknown): ApiError {
  if (err instanceof ApiError) {
    return err;
  }
  if (!(err instanceof HttpErrorResponse)) {
    return new ApiError(-1, 'Error inesperado.');
  }
  const body = err.error as ApiErrorBody | null;
  const detail = typeof body?.error === 'string' ? { message: body.error, code: undefined } : body?.error;
  const code = detail?.code;
  switch (err.status) {
    case 0:
      return new ApiError(0, 'No se puede conectar con el servidor.', code);
    case 401:
      return new ApiError(401, 'Tu sesión no es válida o expiró. Vuelve a entrar.', code);
    case 403:
      return new ApiError(403, 'No tienes permiso para esta operación.', code);
    case 404:
      return new ApiError(404, 'No encontrado.', code);
    case 429:
      return new ApiError(429, 'Demasiadas solicitudes. Espera un momento y vuelve a intentarlo.', code);
  }
  const message = detail?.message;
  return new ApiError(
    err.status,
    message ? `Error ${err.status}: ${message}` : `Error ${err.status} del servidor.`,
    code,
    err.error,
  );
}

/** A message for the UI. */
export function errorMessage(err: unknown): string {
  return toApiError(err).message;
}
