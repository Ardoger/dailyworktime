import { DatePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnDestroy, OnInit, inject, signal } from '@angular/core';
import { RouterLink } from '@angular/router';

import { errorMessage } from '../../core/api/api-error';
import { PublishNoticeService } from '../../core/uploads/publish-notice.service';
import { UploadStatus, UploadSummary, UploadsService, duplicateId } from '../../core/uploads/uploads.service';

const MAX_BYTES = 10 * 1024 * 1024;
const ACCEPTED = ['image/png', 'image/jpeg', 'image/webp'];
const POLL_MS = 2000;

const STATUS_LABELS: Readonly<Record<UploadStatus, string>> = {
  queued: 'En cola',
  extracting: 'Extrayendo',
  review: 'Lista para revisar',
  published: 'Publicada',
  failed: 'Falló',
};

const AUTO_PUBLISHED_LABEL = 'Publicado (automático)';

/** Upload of the weekly image, the polled state of its processing and the recent uploads. */
@Component({
  selector: 'app-upload-page',
  imports: [RouterLink, DatePipe],
  templateUrl: './upload.page.html',
  styleUrl: './upload.page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadPage implements OnInit, OnDestroy {
  private readonly uploads = inject(UploadsService);
  private readonly publishNotice = inject(PublishNoticeService);
  private timer: ReturnType<typeof setTimeout> | undefined;
  private destroyed = false;

  protected readonly dragging = signal(false);
  protected readonly sending = signal(false);
  protected readonly progress = signal(0);
  protected readonly error = signal('');
  protected readonly warning = signal('');
  protected readonly success = signal('');
  protected readonly duplicateOf = signal<number | null>(null);
  protected readonly current = signal<UploadSummary | null>(null);
  protected readonly recent = signal<UploadSummary[]>([]);
  protected readonly recentError = signal('');

  ngOnInit(): void {
    this.success.set(this.publishNotice.take());
    void this.loadRecent();
  }

  ngOnDestroy(): void {
    this.destroyed = true;
    clearTimeout(this.timer);
  }

  protected statusLabel(s: UploadStatus, autoPublished = false): string {
    if (s === 'published' && autoPublished) {
      return AUTO_PUBLISHED_LABEL;
    }
    return STATUS_LABELS[s] ?? s;
  }

  protected onDragOver(e: DragEvent): void {
    e.preventDefault();
    this.dragging.set(true);
  }

  protected onDrop(e: DragEvent): void {
    e.preventDefault();
    this.dragging.set(false);
    const file = e.dataTransfer?.files?.[0];
    if (file) {
      void this.send(file);
    }
  }

  protected onPick(e: Event): void {
    const input = e.target as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (file) {
      void this.send(file);
    }
  }

  /** Validates the file in the browser (the server does it again) and uploads it. */
  protected async send(file: File): Promise<void> {
    this.error.set('');
    this.warning.set('');
    this.duplicateOf.set(null);
    // An empty type is not a rejection: some browsers/OS leave it empty and the server checks the content.
    if (file.type !== '' && !ACCEPTED.includes(file.type)) {
      this.error.set('El archivo debe ser una imagen PNG, JPG o WebP.');
      return;
    }
    if (file.size > MAX_BYTES) {
      this.error.set('La imagen supera el máximo de 10 MB.');
      return;
    }
    this.sending.set(true);
    this.progress.set(0);
    this.current.set(null);
    try {
      const up = await this.uploads.upload(file, (p) => this.progress.set(p));
      this.current.set(up);
      this.schedulePoll(up.id);
      void this.loadRecent();
    } catch (err) {
      const existing = duplicateId(err);
      if (existing !== null) {
        this.duplicateOf.set(existing);
        this.warning.set('Esta imagen ya se había subido.');
      } else {
        this.error.set(errorMessage(err));
      }
    } finally {
      this.sending.set(false);
    }
  }

  private schedulePoll(id: number): void {
    clearTimeout(this.timer);
    this.timer = setTimeout(() => void this.poll(id), POLL_MS);
  }

  private async poll(id: number): Promise<void> {
    try {
      const up = await this.uploads.get(id);
      if (this.destroyed || this.current()?.id !== id) {
        return;
      }
      this.current.set(up);
      if (up.status === 'queued' || up.status === 'extracting') {
        this.schedulePoll(id);
      } else {
        void this.loadRecent();
      }
    } catch (err) {
      if (!this.destroyed) {
        this.error.set(errorMessage(err));
      }
    }
  }

  private async loadRecent(): Promise<void> {
    try {
      this.recent.set(await this.uploads.list());
      this.recentError.set('');
    } catch (err) {
      this.recentError.set(errorMessage(err));
    }
  }
}
