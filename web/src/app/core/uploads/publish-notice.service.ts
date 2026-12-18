import { Injectable } from '@angular/core';

/** One-shot message handed from the review page to the upload list after a publish. */
@Injectable({ providedIn: 'root' })
export class PublishNoticeService {
  private message = '';

  set(message: string): void {
    this.message = message;
  }

  /** Returns the pending message and clears it, so it shows only once. */
  take(): string {
    const m = this.message;
    this.message = '';
    return m;
  }
}
