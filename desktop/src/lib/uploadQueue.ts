export interface UploadQueueProgress {
  uploading: boolean;
  activeFileName: string;
  completedCount: number;
  totalCount: number;
}

export const IDLE_UPLOAD_PROGRESS: UploadQueueProgress = {
  uploading: false,
  activeFileName: '',
  completedCount: 0,
  totalCount: 0,
};

export interface UploadQueueOptions<TItem> {
  uploadFn: (file: File, signal: AbortSignal) => Promise<TItem>;
  onUploaded: (item: TItem, file: File) => void;
  onError: (err: unknown, file: File) => void;
  onProgress: (progress: UploadQueueProgress) => void;
}

export function isUploadAbortError(err: unknown, signal?: AbortSignal): boolean {
  if (signal?.aborted) return true;
  if (!err || typeof err !== 'object') return false;
  return (err as { name?: unknown }).name === 'AbortError';
}

export class UploadQueue<TItem> {
  private readonly options: UploadQueueOptions<TItem>;
  private queue: File[] = [];
  private running = false;
  private generation = 0;
  private activeController: AbortController | null = null;
  private progress: UploadQueueProgress = { ...IDLE_UPLOAD_PROGRESS };

  constructor(options: UploadQueueOptions<TItem>) {
    this.options = options;
  }

  getProgress(): UploadQueueProgress {
    return { ...this.progress };
  }

  enqueue(files: FileList | File[]): void {
    const list = Array.from(files);
    if (list.length === 0) return;
    this.queue.push(...list);
    this.progress = {
      ...this.progress,
      uploading: true,
      totalCount: this.progress.totalCount + list.length,
    };
    if (this.running) {
      this.emitProgress();
      return;
    }
    void this.drain(this.generation);
  }

  cancelAll(): void {
    const hadWork = this.running || this.queue.length > 0 || this.progress.uploading;
    this.generation += 1;
    this.queue = [];
    this.running = false;
    const ctrl = this.activeController;
    this.activeController = null;
    this.progress = { ...IDLE_UPLOAD_PROGRESS };
    if (hadWork) {
      this.emitProgress();
    }
    if (ctrl && !ctrl.signal.aborted) {
      ctrl.abort();
    }
  }

  private emitProgress(): void {
    this.options.onProgress({ ...this.progress });
  }

  private async drain(myGen: number): Promise<void> {
    this.running = true;
    try {
      while (myGen === this.generation && this.queue.length > 0) {
        const file = this.queue.shift()!;
        const ctrl = new AbortController();
        this.activeController = ctrl;
        this.progress = {
          uploading: true,
          activeFileName: file.name || 'attachment',
          completedCount: this.progress.completedCount,
          totalCount: this.progress.totalCount,
        };
        this.emitProgress();

        try {
          const uploaded = await this.options.uploadFn(file, ctrl.signal);
          if (myGen !== this.generation || ctrl.signal.aborted) return;
          this.options.onUploaded(uploaded, file);
        } catch (err) {
          if (myGen !== this.generation || ctrl.signal.aborted) return;
          this.options.onError(err, file);
        } finally {
          if (this.activeController === ctrl) {
            this.activeController = null;
          }
        }

        if (myGen !== this.generation) return;
        this.progress = {
          ...this.progress,
          completedCount: this.progress.completedCount + 1,
        };
      }

      if (myGen === this.generation) {
        this.running = false;
        this.progress = { ...IDLE_UPLOAD_PROGRESS };
        this.emitProgress();
      }
    } finally {
      if (myGen === this.generation && this.running && this.queue.length === 0) {
        const wasUploading = this.progress.uploading;
        this.running = false;
        this.progress = { ...IDLE_UPLOAD_PROGRESS };
        if (wasUploading) {
          this.emitProgress();
        }
      }
    }
  }
}
