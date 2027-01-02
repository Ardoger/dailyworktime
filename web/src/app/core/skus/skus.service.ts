import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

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
