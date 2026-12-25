import { useState } from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Composer } from '../components/Composer';
import { stringsFor } from '../i18n/strings';
import type { AttachmentItem } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

const t = stringsFor('en');

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function makeFile(name: string): File {
  return new File(['hello'], name, { type: 'text/plain' });
}

function makeAbortError(): Error {
  const err = new Error('Aborted');
  err.name = 'AbortError';
  return err;
}

function Harness({
  client,
  threadId = 't1',
  onToast = vi.fn(),
}: {
  client: ModexWSClient;
  threadId?: string;
  onToast?: (msg: string, isError?: boolean) => void;
}) {
  const [attachments, setAttachments] = useState<AttachmentItem[]>([]);
  return (
    <Composer
      t={t}
      client={client}
      activeThreadId={threadId}
      activeAgent="codex"
      agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: ['plan_mode', 'steer'] }]}
      workspace="/repo"
      models={[]}
      activeModel="m"
      activeEffort=""
      activeMode="default"
      availableModes={['default', 'plan']}
      modeOptions={[]}
      thoughtOptions={[]}
      plannerOption={null}
      executorOption={null}
      permissionState={null}
      activeTurnId=""
      pendingTurn={false}
      stoppingTurn={false}
      draftText=""
      attachments={attachments}
      slashCommands={[]}
      onChangeDraft={vi.fn()}
      onChangeAttachments={setAttachments}
      onSend={vi.fn()}
      onInterrupt={vi.fn()}
      onChangeModel={vi.fn()}
      onChangeEffort={vi.fn()}
      onChangeMode={vi.fn()}
      onChangeOption={vi.fn()}
      onLoadPermissions={vi.fn()}
      onChangePermissionProfile={vi.fn()}
      onToggleTerminal={vi.fn()}
      onToggleInspector={vi.fn()}
      onOpenSettings={vi.fn()}
      onPreviewImage={vi.fn()}
      onToast={onToast}
    />
  );
}

describe('Composer non-blocking FIFO upload queue', () => {
  it('keeps attach button enabled during upload, queues dropped files sequentially, and appends each item incrementally', async () => {
    const pending = new Map<string, ReturnType<typeof deferred<AttachmentItem>>>();
    const uploadAttachment = vi.fn((file: File, _signal?: AbortSignal) => {
      const d = deferred<AttachmentItem>();
      pending.set(file.name, d);
      return d.promise;
    });
    const client = {
      uploadAttachment,
      fetchAttachmentObjectUrl: vi.fn(),
    } as unknown as ModexWSClient;
    const onToast = vi.fn();

    const { container } = render(<Harness client={client} onToast={onToast} />);
    const fileInput = container.querySelector('input[type="file"]') as HTMLInputElement;
    const attachBtn = screen.getByRole('button', { name: t.attachFiles }) as HTMLButtonElement;

    await act(async () => {
      fireEvent.change(fileInput, { target: { files: [makeFile('one.txt'), makeFile('two.txt')] } });
    });

    expect(attachBtn.disabled).toBe(false);
    expect(screen.getByText('Uploading one.txt (1/2)')).toBeTruthy();
    expect(uploadAttachment).toHaveBeenCalledTimes(1);

    // Enqueue a third file via drop while one.txt is still in flight.
    const composerOuter = container.querySelector('.mx-composer-outer') as HTMLElement;
    await act(async () => {
      fireEvent.drop(composerOuter, { dataTransfer: { files: [makeFile('three.txt')] } });
    });

    expect(attachBtn.disabled).toBe(false);
    expect(screen.getByText('Uploading one.txt (1/3)')).toBeTruthy();
    expect(uploadAttachment).toHaveBeenCalledTimes(1);

    await act(async () => {
      pending.get('one.txt')!.resolve({ path: '/tmp/one.txt', name: 'one.txt', kind: 'file' });
    });

    expect(screen.getByText('one.txt')).toBeTruthy();
    expect(screen.getByText('Uploading two.txt (2/3)')).toBeTruthy();
    expect(uploadAttachment).toHaveBeenCalledTimes(2);

    await act(async () => {
      pending.get('two.txt')!.resolve({ path: '/tmp/two.txt', name: 'two.txt', kind: 'file' });
    });

    expect(screen.getByText('two.txt')).toBeTruthy();
    expect(screen.getByText('Uploading three.txt (3/3)')).toBeTruthy();
    expect(uploadAttachment).toHaveBeenCalledTimes(3);

    await act(async () => {
      pending.get('three.txt')!.resolve({ path: '/tmp/three.txt', name: 'three.txt', kind: 'file' });
    });

    expect(screen.getByText('three.txt')).toBeTruthy();
    expect(screen.queryByText(/Uploading /)).toBeNull();
    expect(onToast).not.toHaveBeenCalled();
  });

  it('aborts in-flight upload on Cancel click, drops queued files, and suppresses AbortError toast', async () => {
    const signals: AbortSignal[] = [];
    const first = deferred<AttachmentItem>();
    const uploadAttachment = vi.fn((_file: File, signal?: AbortSignal) => {
      if (signal) signals.push(signal);
      return first.promise;
    });
    const client = {
      uploadAttachment,
      fetchAttachmentObjectUrl: vi.fn(),
    } as unknown as ModexWSClient;
    const onToast = vi.fn();

    const { container } = render(<Harness client={client} onToast={onToast} />);
    const fileInput = container.querySelector('input[type="file"]') as HTMLInputElement;

    await act(async () => {
      fireEvent.change(fileInput, { target: { files: [makeFile('slow.txt'), makeFile('queued.txt')] } });
    });

    expect(screen.getByText('Uploading slow.txt (1/2)')).toBeTruthy();
    expect(signals).toHaveLength(1);
    expect(signals[0].aborted).toBe(false);

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: t.cancel }));
      first.reject(makeAbortError());
    });

    expect(signals[0].aborted).toBe(true);
    expect(uploadAttachment).toHaveBeenCalledTimes(1);
    expect(screen.queryByText(/Uploading /)).toBeNull();
    expect(onToast).not.toHaveBeenCalled();
  });

  it('aborts active upload cleanly when Composer unmounts', async () => {
    let capturedSignal: AbortSignal | undefined;
    const d = deferred<AttachmentItem>();
    const uploadAttachment = vi.fn((_file: File, signal?: AbortSignal) => {
      capturedSignal = signal;
      return d.promise;
    });
    const client = {
      uploadAttachment,
      fetchAttachmentObjectUrl: vi.fn(),
    } as unknown as ModexWSClient;
    const onToast = vi.fn();

    const { container, unmount } = render(<Harness client={client} onToast={onToast} />);
    const fileInput = container.querySelector('input[type="file"]') as HTMLInputElement;

    await act(async () => {
      fireEvent.change(fileInput, { target: { files: [makeFile('leaving.txt')] } });
    });

    expect(capturedSignal?.aborted).toBe(false);
    unmount();
    expect(capturedSignal?.aborted).toBe(true);

    await act(async () => {
      d.reject(makeAbortError());
    });
    expect(onToast).not.toHaveBeenCalled();
  });

  it('shows error toast for non-abort failure and continues uploading remaining queued files', async () => {
    const uploadAttachment = vi.fn(async (file: File) => {
      if (file.name === 'fail.txt') throw new Error('Disk full');
      return { path: `/tmp/${file.name}`, name: file.name, kind: 'file' as const };
    });
    const client = {
      uploadAttachment,
      fetchAttachmentObjectUrl: vi.fn(),
    } as unknown as ModexWSClient;
    const onToast = vi.fn();

    const { container } = render(<Harness client={client} onToast={onToast} />);
    const fileInput = container.querySelector('input[type="file"]') as HTMLInputElement;

    await act(async () => {
      fireEvent.change(fileInput, { target: { files: [makeFile('fail.txt'), makeFile('ok.txt')] } });
    });

    expect(await screen.findByText('ok.txt')).toBeTruthy();
    expect(onToast).toHaveBeenCalledWith('Disk full', true);
    expect(screen.queryByText(/Uploading /)).toBeNull();
  });

  it('cancels active uploads when switching activeThreadId so files do not leak across threads', async () => {
    let capturedSignal: AbortSignal | undefined;
    const d = deferred<AttachmentItem>();
    const uploadAttachment = vi.fn((_file: File, signal?: AbortSignal) => {
      capturedSignal = signal;
      return d.promise;
    });
    const client = {
      uploadAttachment,
      fetchAttachmentObjectUrl: vi.fn(),
    } as unknown as ModexWSClient;
    const onToast = vi.fn();

    const { container, rerender } = render(<Harness client={client} threadId="t1" onToast={onToast} />);
    const fileInput = container.querySelector('input[type="file"]') as HTMLInputElement;

    await act(async () => {
      fireEvent.change(fileInput, { target: { files: [makeFile('thread-a.txt')] } });
    });
    expect(capturedSignal?.aborted).toBe(false);

    rerender(<Harness client={client} threadId="t2" onToast={onToast} />);
    expect(capturedSignal?.aborted).toBe(true);

    await act(async () => {
      d.resolve({ path: '/tmp/thread-a.txt', name: 'thread-a.txt', kind: 'file' });
    });
    expect(screen.queryByText('thread-a.txt')).toBeNull();
    expect(screen.queryByText(/Uploading /)).toBeNull();
    expect(onToast).not.toHaveBeenCalled();
  });
});
