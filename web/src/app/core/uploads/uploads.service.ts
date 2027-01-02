import { HttpEventType } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ApiError } from '../api/api-error';
import { API_BASE, ApiService } from '../api/api.service';

export type UploadStatus = 'queued' | 'extracting' | 'review' | 'published' | 'failed';

export interface UploadSummary {
  id: number;
  uploaded_at: string;
  content_type: string;
  size_bytes: number;
  week_start: string;
  week_end: string;
  status: UploadStatus;
  error: string;
  /** True when the extraction published the week by itself (auto_publish setting). */
  auto_published?: boolean;
}

export interface ReviewCell {
  day: number;
  raw_text: string;
  mutator: string;
  confidence: number | null;
  corrected_by_admin: boolean;
  kind: string;
  lunch_text: string;
  note: string;
  parse_error: string;
  warnings: string[];
}

export interface ReviewRow {
  row: number;
  kind: 'zone' | 'employee' | 'empty' | string;
  raw_name: string;
  zone_name: string;
  zone_id: number | null;
  employee_id: number | null;
  proposal: '' | 'new_zone' | 'new_employee' | string;
  warnings: string[];
  cells: ReviewCell[];
  /** A row of an inactive zone that is not published (the include_inactive_zones setting is off). */
  ignored?: boolean;
}

interface ReviewConflict {
  zone_name: string;
  day: number;
  kind: string;
  label: string;
  possible: boolean;
  detail: string;
  employees: string[];
}

export interface UploadDetail extends UploadSummary {
  warnings: string[];
  rows: ReviewRow[];
  conflicts: ReviewConflict[];
  /** What still keeps the upload from being published. */
  problems: string[];
}

export interface CellEdit {
  row: number;
  day: number;
  text?: string;
  mutator?: string;
}

export interface RowEdit {
  row: number;
  employee_id?: number;
  zone_id?: number;
  accept_proposal?: boolean;
}

/** Below this the extraction was unsure about the cell (the server uses 0.5 too). */
export const LOW_CONFIDENCE = 0.5;

/** Calls of /api/admin/uploads. The server validates; its Spanish messages come through ApiError. */
@Injectable({ providedIn: 'root' })
export class UploadsService {
  private readonly api = inject(ApiService);

  /** The authenticated route that serves the original (same origin, session cookie). */
  imageUrl(id: number): string {
    return `${API_BASE}/admin/uploads/${id}/image`;
  }

  async list(): Promise<UploadSummary[]> {
    return (await firstValueFrom(this.api.get<{ uploads: UploadSummary[] }>('/admin/uploads'))).uploads;
  }

  get(id: number): Promise<UploadDetail> {
    return firstValueFrom(this.api.get<UploadDetail>(`/admin/uploads/${id}`));
  }

  /** Uploads the image reporting 0-100 progress; a duplicate rejects with an ApiError 409. */
  async upload(file: File, onProgress: (percent: number) => void): Promise<UploadSummary> {
    const form = new FormData();
    form.append('file', file);
    let result: UploadSummary | null = null;
    await new Promise<void>((resolve, reject) => {
      this.api.upload<UploadSummary>('/admin/uploads', form).subscribe({
        next: (ev) => {
          if (ev.type === HttpEventType.UploadProgress && ev.total) {
            onProgress(Math.round((100 * ev.loaded) / ev.total));
          } else if (ev.type === HttpEventType.Response) {
            result = ev.body;
          }
        },
        error: (e: unknown) => reject(e),
        complete: () => resolve(),
      });
    });
    if (!result) {
      throw new ApiError(-1, 'Error inesperado.');
    }
    return result;
  }

  saveCells(id: number, cells: CellEdit[]): Promise<UploadDetail> {
    return firstValueFrom(this.api.put<UploadDetail>(`/admin/uploads/${id}/cells`, { cells }));
  }

  saveRows(id: number, rows: RowEdit[]): Promise<UploadDetail> {
    return firstValueFrom(this.api.put<UploadDetail>(`/admin/uploads/${id}/rows`, { rows }));
  }

  saveWeek(id: number, weekStart: string): Promise<UploadDetail> {
    return firstValueFrom(this.api.put<UploadDetail>(`/admin/uploads/${id}/week`, { week_start: weekStart }));
  }

  publish(id: number): Promise<UploadSummary> {
    return firstValueFrom(this.api.post<UploadSummary>(`/admin/uploads/${id}/publish`, {}));
  }
}

/** The id of the existing upload in the 409 of a duplicate image, if the error is one. */
export function duplicateId(err: unknown): number | null {
  if (err instanceof ApiError && err.status === 409) {
    const id = (err.body as { id?: unknown } | null)?.id;
    return typeof id === 'number' ? id : null;
  }
  return null;
}

/** The problems list of the 409 of a publish that was refused. */
export function publishProblems(err: unknown): string[] {
  if (err instanceof ApiError && err.status === 409) {
    const list = (err.body as { problems?: unknown } | null)?.problems;
    return Array.isArray(list) ? list.filter((p): p is string => typeof p === 'string') : [];
  }
  return [];
}
