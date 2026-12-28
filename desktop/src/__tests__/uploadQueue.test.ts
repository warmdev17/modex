import { afterEach, describe, expect, it, vi } from 'vitest';
import { IDLE_UPLOAD_PROGRESS, UploadQueue, type UploadQueueProgress } from '../lib/uploadQueue';
import { ModexWSClient } from '../lib/wsClient';

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function makeFile(name: string, content = 'x'): File {
  return new File([content], name, { type: 'text/plain' });
}

function makeAbortError(): Error {
  const err = new Error('The operation was aborted.');
  err.name = 'AbortError';
  return err;
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('UploadQueue', () => {
  it('uploads files sequentially in FIFO order and emits incremental onUploaded callbacks', async () => {
    const started: string[] = [];
    const uploaded: string[] = [];
    const errors: unknown[] = [];
    const progressLog: UploadQueueProgress[] = [];
    const pending = new Map<string, ReturnType<typeof deferred<string>>>();

    const queue = new UploadQueue<string>({
      uploadFn: (file) => {
        started.push(file.name);
        const d = deferred<string>();
        pending.set(file.name, d);
        return d.promise;
      },
      onUploaded: (item) => uploaded.push(item),
      onError: (err) => errors.push(err),
      onProgress: (p) => progressLog.push(p),
    });

    queue.enqueue([makeFile('a.png'), makeFile('b.png')]);
    expect(started).toEqual(['a.png']);
    expect(queue.getProgress()).toEqual({
      uploading: true,
      activeFileName: 'a.png',
      completedCount: 0,
      totalCount: 2,
    });

    pending.get('a.png')!.resolve('path/a.png');
    await Promise.resolve();
    await Promise.resolve();

    expect(uploaded).toEqual(['path/a.png']);
    expect(started).toEqual(['a.png', 'b.png']);
    expect(queue.getProgress()).toEqual({
      uploading: true,
      activeFileName: 'b.png',
      completedCount: 1,
      totalCount: 2,
    });

    pending.get('b.png')!.resolve('path/b.png');
    await Promise.resolve();
    await Promise.resolve();

    expect(uploaded).toEqual(['path/a.png', 'path/b.png']);
    expect(errors).toEqual([]);
    expect(queue.getProgress()).toEqual(IDLE_UPLOAD_PROGRESS);
    expect(progressLog[progressLog.length - 1]).toEqual(IDLE_UPLOAD_PROGRESS);
  });

  it('appends additional enqueued files while running without duplicating or dropping earlier items', async () => {
    const started: string[] = [];
    const uploaded: string[] = [];
    const pending = new Map<string, ReturnType<typeof deferred<string>>>();

    const queue = new UploadQueue<string>({
      uploadFn: (file) => {
        started.push(file.name);
        const d = deferred<string>();
        pending.set(file.name, d);
        return d.promise;
      },
      onUploaded: (item) => uploaded.push(item),
      onError: vi.fn(),
      onProgress: vi.fn(),
    });

    queue.enqueue([makeFile('first.txt')]);
    expect(queue.getProgress().totalCount).toBe(1);

    queue.enqueue([makeFile('second.txt'), makeFile('third.txt')]);
    expect(started).toEqual(['first.txt']);
    expect(queue.getProgress()).toEqual({
      uploading: true,
      activeFileName: 'first.txt',
      completedCount: 0,
      totalCount: 3,
    });

    pending.get('first.txt')!.resolve('p/1');
    await Promise.resolve();
    await Promise.resolve();
    expect(started).toEqual(['first.txt', 'second.txt']);
    expect(queue.getProgress().completedCount).toBe(1);
    expect(queue.getProgress().totalCount).toBe(3);

    pending.get('second.txt')!.resolve('p/2');
    await Promise.resolve();
    await Promise.resolve();
    expect(started).toEqual(['first.txt', 'second.txt', 'third.txt']);
    expect(queue.getProgress().completedCount).toBe(2);
    expect(queue.getProgress().totalCount).toBe(3);

    pending.get('third.txt')!.resolve('p/3');
    await Promise.resolve();
    await Promise.resolve();
    expect(uploaded).toEqual(['p/1', 'p/2', 'p/3']);
    expect(queue.getProgress()).toEqual(IDLE_UPLOAD_PROGRESS);
  });

  it('aborts in-flight upload on cancelAll, clears remaining queue, resets progress, and ignores AbortError', async () => {
    const started: string[] = [];
    const signals: AbortSignal[] = [];
    const uploaded: string[] = [];
    const onError = vi.fn();
    const first = deferred<string>();

    const queue = new UploadQueue<string>({
      uploadFn: (file, signal) => {
        started.push(file.name);
        signals.push(signal);
        return first.promise;
      },
      onUploaded: (item) => uploaded.push(item),
      onError,
      onProgress: vi.fn(),
    });

    queue.enqueue([makeFile('a.txt'), makeFile('b.txt'), makeFile('c.txt')]);
    expect(signals[0].aborted).toBe(false);

    queue.cancelAll();
    expect(signals[0].aborted).toBe(true);
    expect(queue.getProgress()).toEqual(IDLE_UPLOAD_PROGRESS);

    first.reject(makeAbortError());
    await Promise.resolve();
    await Promise.resolve();

    expect(started).toEqual(['a.txt']);
    expect(uploaded).toEqual([]);
    expect(onError).not.toHaveBeenCalled();
    expect(queue.getProgress()).toEqual(IDLE_UPLOAD_PROGRESS);
  });

  it('ignores late resolution or rejection from a cancelled generation after re-enqueueing', async () => {
    const calls: Array<{ name: string; signal: AbortSignal; d: ReturnType<typeof deferred<string>> }> = [];
    const uploaded: string[] = [];
    const onError = vi.fn();

    const queue = new UploadQueue<string>({
      uploadFn: (file, signal) => {
        const d = deferred<string>();
        calls.push({ name: file.name, signal, d });
        return d.promise;
      },
      onUploaded: (item) => uploaded.push(item),
      onError,
      onProgress: vi.fn(),
    });

    queue.enqueue([makeFile('stale.txt')]);
    queue.cancelAll();
    queue.enqueue([makeFile('fresh.txt')]);

    // Stale upload rejects after the new upload has started.
    calls[0].d.reject(new Error('late network error'));
    await Promise.resolve();
    await Promise.resolve();

    expect(onError).not.toHaveBeenCalled();
    expect(queue.getProgress()).toEqual({
      uploading: true,
      activeFileName: 'fresh.txt',
      completedCount: 0,
      totalCount: 1,
    });

    calls[1].d.resolve('ok/fresh.txt');
    await Promise.resolve();
    await Promise.resolve();

    expect(uploaded).toEqual(['ok/fresh.txt']);
    expect(queue.getProgress()).toEqual(IDLE_UPLOAD_PROGRESS);
  });

  it('surfaces non-abort errors and continues draining subsequent queued files', async () => {
    const uploaded: string[] = [];
    const errors: Array<{ message: string; name: string }> = [];

    const queue = new UploadQueue<string>({
      uploadFn: async (file) => {
        if (file.name === 'bad.txt') {
          throw new Error('File too large');
        }
        return `ok/${file.name}`;
      },
      onUploaded: (item) => uploaded.push(item),
      onError: (err, file) => errors.push({ message: (err as Error).message, name: file.name }),
      onProgress: vi.fn(),
    });

    queue.enqueue([makeFile('bad.txt'), makeFile('good.txt')]);
    await vi.waitFor(() => {
      expect(queue.getProgress()).toEqual(IDLE_UPLOAD_PROGRESS);
    });

    expect(errors).toEqual([{ message: 'File too large', name: 'bad.txt' }]);
    expect(uploaded).toEqual(['ok/good.txt']);
  });

  it('ignores empty enqueue and avoids redundant progress events when cancelling while idle', () => {
    const onProgress = vi.fn();
    const queue = new UploadQueue<string>({
      uploadFn: async () => 'ok',
      onUploaded: vi.fn(),
      onError: vi.fn(),
      onProgress,
    });

    queue.enqueue([]);
    queue.cancelAll();
    expect(onProgress).not.toHaveBeenCalled();
  });

  it('reports non-cancelled AbortError, drains remaining files, and returns to idle', async () => {
    const uploaded: string[] = [];
    const errors: Array<{ message: string; name: string }> = [];
    const queue = new UploadQueue<string>({
      uploadFn: async (file) => {
        if (file.name === 'timeout.txt') {
          const err = new Error('Internal request timeout');
          err.name = 'AbortError';
          throw err;
        }
        return `ok/${file.name}`;
      },
      onUploaded: (item) => uploaded.push(item),
      onError: (err, file) => errors.push({ message: (err as Error).message, name: file.name }),
      onProgress: vi.fn(),
    });

    queue.enqueue([makeFile('timeout.txt'), makeFile('next.txt')]);
    await vi.waitFor(() => {
      expect(queue.getProgress()).toEqual(IDLE_UPLOAD_PROGRESS);
    });

    expect(errors).toEqual([{ message: 'Internal request timeout', name: 'timeout.txt' }]);
    expect(uploaded).toEqual(['ok/next.txt']);
  });

  it('forwards AbortSignal from ModexWSClient.uploadAttachment to fetch', async () => {
    const fetchSpy = vi.fn(async (_url: string, init?: RequestInit) => {
      expect(init?.signal).toBe(ctrl.signal);
      return new Response(JSON.stringify({ path: '/tmp/a.png', name: 'a.png', kind: 'image', size: 12 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    vi.stubGlobal('fetch', fetchSpy);

    const ctrl = new AbortController();
    const client = new ModexWSClient({ url: 'http://127.0.0.1:4321', ws_url: 'ws://127.0.0.1:4321/ws', token: 'tok' });
    const item = await client.uploadAttachment(makeFile('a.png', 'bytes'), ctrl.signal);

    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(item).toEqual({ path: '/tmp/a.png', name: 'a.png', kind: 'image', size: 12 });
  });

  it('serves freshly uploaded image previews from local Blob cache without a second fetch', async () => {
    const fetchSpy = vi.fn(async () => {
      return new Response(JSON.stringify({ path: '/tmp/cached.png', name: 'cached.png', kind: 'image', size: 5 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    vi.stubGlobal('fetch', fetchSpy);
    const origCreateObjectURL = URL.createObjectURL;
    const createObjectURLSpy = vi.fn(() => 'blob:local-cached');
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createObjectURLSpy });
    try {
      const client = new ModexWSClient({ url: 'http://127.0.0.1:4321', ws_url: 'ws://127.0.0.1:4321/ws', token: 'tok' });
      const file = makeFile('cached.png', 'bytes');
      const uploaded = await client.uploadAttachment(file);
      const previewUrl = await client.fetchAttachmentObjectUrl(uploaded.path);
      expect(previewUrl).toBe('blob:local-cached');
      expect(fetchSpy).toHaveBeenCalledTimes(1);
      expect(createObjectURLSpy).toHaveBeenCalledWith(file);
      client.close();
    } finally {
      Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: origCreateObjectURL });
    }
  });
});
