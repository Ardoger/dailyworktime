import { HttpClient, HttpEvent } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { Observable, catchError, throwError } from 'rxjs';

import { toApiError } from './api-error';

/** The API lives on the origin that serves the UI (ng serve proxies /api in development). */
export const API_BASE = '/api';

export interface HealthStatus {
  status: string;
}

/**
 * Typed calls to the Go API. Every failure is mapped to an ApiError; authentication is a
 * session cookie plus the XSRF header, both handled by HttpClient (see app.config.ts).
 */
@Injectable({ providedIn: 'root' })
export class ApiService {
  private readonly http = inject(HttpClient);

  health(): Observable<HealthStatus> {
    return this.get<HealthStatus>('/health');
  }

  get<T>(path: string): Observable<T> {
    return this.http.get<T>(`${API_BASE}${path}`).pipe(catchError((e: unknown) => throwError(() => toApiError(e))));
  }

  post<T>(path: string, body: unknown): Observable<T> {
    return this.http.post<T>(`${API_BASE}${path}`, body).pipe(catchError((e: unknown) => throwError(() => toApiError(e))));
  }

  /** A binary download (PNG, ZIP) through the session cookie; failures map to ApiError. */
  getBlob(path: string): Observable<Blob> {
    return this.http
      .get(`${API_BASE}${path}`, { responseType: 'blob' })
      .pipe(catchError((e: unknown) => throwError(() => toApiError(e))));
  }

  /** Multipart upload with progress events (HttpEvent stream; the last one is the response). */
  upload<T>(path: string, form: FormData): Observable<HttpEvent<T>> {
    return this.http
      .post<T>(`${API_BASE}${path}`, form, { observe: 'events', reportProgress: true })
      .pipe(catchError((e: unknown) => throwError(() => toApiError(e))));
  }

  put<T>(path: string, body: unknown): Observable<T> {
    return this.http.put<T>(`${API_BASE}${path}`, body).pipe(catchError((e: unknown) => throwError(() => toApiError(e))));
  }

  delete<T = void>(path: string): Observable<T> {
    return this.http.delete<T>(`${API_BASE}${path}`).pipe(catchError((e: unknown) => throwError(() => toApiError(e))));
  }
}
