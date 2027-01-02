import { Injectable, inject } from '@angular/core';
import { Observable, firstValueFrom } from 'rxjs';

import { ApiService } from '../api/api.service';

/** One capture of a product. created_at comes in the business time zone, which is also the one of age_status. */
export interface SkuEntry {
  id: number;
  sku: string;
  /** Decimal text with a point and 2 decimals. */
  price: string;
  saved_by: string;
  created_at: string;
  age_status: 'today' | 'yesterday' | 'older';
  photo_url: string;
}

interface SkuLookup {
  latest: SkuEntry;
  history_count: number;
}

/** A page of products, each with its latest capture; next is null on the last one. */
interface SkuList {
  items: SkuEntry[];
  next: string | null;
}

/** Products per page of the list. */
const PAGE_SIZE = 3;

/** "dd/mm/yyyy hh:mm" of created_at as the server wrote it (already in the business time zone). */
export function savedAt(e: SkuEntry): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(e.created_at);
  return m ? `${m[3]}/${m[2]}/${m[1]} ${m[4]}:${m[5]}` : '';
}

/** True for the SKUs the server accepts: 1 to 32 digits. */
export function isSku(value: string): boolean {
  return /^[0-9]{1,32}$/.test(value);
}

/** Leaves only the digits of what was typed or pasted in a field, and returns them. */
export function keepDigits(e: Event): string {
  const field = e.target as HTMLInputElement;
  const digits = field.value.replace(/[^0-9]/g, '');
  if (field.value !== digits) {
    field.value = digits;
  }
  return digits;
}

/** The product page at Coppel; empty when the SKU is not only digits, so nothing else ever reaches the URL. */
export function coppelUrl(sku: string): string {
  return isSku(sku)
    ? `https://www.coppel.com/sd/${sku}?facet_1=Coppel&facetName_1=vendorname&facetGroup_1=Vendido%20por_1&beginIndex=0`
    : '';
}

/** Calls of /api/skus, open to employees and admins. The author of a capture is the session's, set by the server. */
@Injectable({ providedIn: 'root' })
export class SkusService {
  private readonly api = inject(ApiService);

  /** The latest capture of a SKU; rejects with an ApiError 404 when there is none. */
  lookup(sku: string): Promise<SkuLookup> {
    return firstValueFrom(this.api.get<SkuLookup>(`/skus?q=${encodeURIComponent(sku)}`));
  }

  /** The products after the cursor `before` (the next of the previous page), last captured first. Unsubscribing cancels the request. */
  list(before?: string): Observable<SkuList> {
    return this.api.get<SkuList>(`/skus/list?limit=${PAGE_SIZE}${before ? `&before=${encodeURIComponent(before)}` : ''}`);
  }

  /** The captures of a SKU, newest first (the server sends at most 50). */
  async history(sku: string): Promise<SkuEntry[]> {
    return (await firstValueFrom(this.api.get<{ items: SkuEntry[] }>(`/skus/${encodeURIComponent(sku)}/history`))).items;
  }

  create(sku: string, price: string, photo: File): Promise<SkuEntry> {
    const form = new FormData();
    form.append('sku', sku);
    form.append('price', price);
    form.append('photo', photo);
    return firstValueFrom(this.api.post<SkuEntry>('/skus', form));
  }
}
