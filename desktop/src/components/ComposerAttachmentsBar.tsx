import { useCallback, useEffect, useRef, useState } from 'react';
import { Loader2 } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import { IDLE_UPLOAD_PROGRESS, UploadQueue, type UploadQueueProgress } from '../lib/uploadQueue';
import type { AttachmentItem } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

function ComposerImageTile({
  att,
  index,
  client,
  onRemove,
  onPreviewImage,
}: {
  att: AttachmentItem;
  index: number;
  client: ModexWSClient | null;
  onRemove: () => void;
  onPreviewImage: (src: string, alt: string) => void;
}) {
  const [blobUrl, setBlobUrl] = useState<string>('');

  useEffect(() => {
    if (!client || !att.path) return;
    let cancelled = false;
    let createdUrl = '';
    const ctrl = new AbortController();
    client
      .fetchAttachmentObjectUrl(att.path, ctrl.signal)
      .then((u) => {
        if (cancelled) {
          URL.revokeObjectURL(u);
          return;
        }
        createdUrl = u;
        setBlobUrl(u);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
      ctrl.abort();
      if (createdUrl) URL.revokeObjectURL(createdUrl);
    };
  }, [att.path, client]);

  const caption = att.name && !att.name.startsWith('clip-') ? att.name : `Image #${index + 1}`;

  return (
    <div className="mx-att-tile" title={caption}>
      <button
        type="button"
        className="mx-att-tile-btn"
        disabled={!blobUrl}
        onClick={() => {
          if (blobUrl) onPreviewImage(blobUrl, caption);
        }}
        aria-label={`Preview ${caption}`}
      >
        {blobUrl ? (
          <img className="mx-att-tile-img" src={blobUrl} alt={caption} />
        ) : (
          <ChatGlyph name="image" size={20} style={{ color: 'var(--mx-accent)' }} />
        )}
      </button>
      <button
        type="button"
        className="mx-att-tile-remove"
        aria-label="Remove attachment"
        onClick={(e) => {
          e.stopPropagation();
          onRemove();
        }}
      >
        <ChatGlyph name="close" size={11} />
      </button>
    </div>
  );
}

export interface UseComposerUploadQueueOptions {
  client: ModexWSClient | null;
  activeThreadId: string;
  onChangeAttachments: (next: AttachmentItem[] | ((prev: AttachmentItem[]) => AttachmentItem[])) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function useComposerUploadQueue({
  client,
  activeThreadId,
  onChangeAttachments,
  onToast,
}: UseComposerUploadQueueOptions) {
  const [uploadProgress, setUploadProgress] = useState<UploadQueueProgress>(IDLE_UPLOAD_PROGRESS);
  const clientRef = useRef(client);
  clientRef.current = client;
  const onChangeAttachmentsRef = useRef(onChangeAttachments);
  onChangeAttachmentsRef.current = onChangeAttachments;
  const onToastRef = useRef(onToast);
  onToastRef.current = onToast;
  const mountedRef = useRef(true);
  const uploadQueueRef = useRef<UploadQueue<AttachmentItem> | null>(null);
  const prevClientRef = useRef(client);
  const prevUploadThreadIdRef = useRef(activeThreadId);

  useEffect(() => {
    if (!uploadQueueRef.current) {
      uploadQueueRef.current = new UploadQueue<AttachmentItem>({
        uploadFn: (file, signal) => {
          const activeClient = clientRef.current;
          if (!activeClient) {
            return Promise.reject(new Error('Not connected'));
          }
          return activeClient.uploadAttachment(file, signal);
        },
        onUploaded: (item) => {
          if (mountedRef.current) {
            onChangeAttachmentsRef.current((prev) => [...prev, item]);
          }
        },
        onError: (err) => {
          if (mountedRef.current) {
            onToastRef.current(err instanceof Error ? err.message : 'Upload failed', true);
          }
        },
        onProgress: (progress) => {
          if (mountedRef.current) {
            setUploadProgress(progress);
          }
        },
      });
    }
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      uploadQueueRef.current?.cancelAll();
    };
  }, []);

  useEffect(() => {
    if (prevClientRef.current !== client || prevUploadThreadIdRef.current !== activeThreadId) {
      prevClientRef.current = client;
      prevUploadThreadIdRef.current = activeThreadId;
      uploadQueueRef.current?.cancelAll();
    }
  }, [activeThreadId, client]);

  const uploadFiles = useCallback((files: FileList | File[]) => {
    if (!clientRef.current || !uploadQueueRef.current) return;
    uploadQueueRef.current.enqueue(files);
  }, []);

  const cancelUploads = useCallback(() => {
    uploadQueueRef.current?.cancelAll();
  }, []);

  return { uploadProgress, uploadFiles, cancelUploads };
}

export function ComposerUploadProgressRow({
  t,
  progress,
  onCancel,
}: {
  t: Dict;
  progress: UploadQueueProgress;
  onCancel: () => void;
}) {
  if (!progress.uploading) return null;
  return (
    <div className="mx-upload-queue-row">
      <div className="mx-upload-queue-chip" role="status" aria-live="polite">
        <Loader2 size={13} className="mx-spin mx-upload-queue-spinner" aria-hidden="true" />
        <span className="mx-upload-queue-label">
          {`Uploading ${progress.activeFileName} (${Math.min(progress.completedCount + 1, progress.totalCount)}/${progress.totalCount})`}
        </span>
        <button type="button" className="mx-upload-queue-cancel" onClick={onCancel}>
          {t.cancel}
        </button>
      </div>
    </div>
  );
}

export interface ComposerAttachmentsBarProps {
  attachments: AttachmentItem[];
  client: ModexWSClient | null;
  onChangeAttachments: (next: AttachmentItem[] | ((prev: AttachmentItem[]) => AttachmentItem[])) => void;
  onPreviewImage: (src: string, alt: string) => void;
  onOpenAttachment?: (att: AttachmentItem) => void;
}

export function ComposerAttachmentsBar({
  attachments,
  client,
  onChangeAttachments,
  onPreviewImage,
  onOpenAttachment,
}: ComposerAttachmentsBarProps) {
  if (attachments.length === 0) return null;
  return (
    <div className="mx-att-row">
      {attachments.map((att, idx) =>
        att.kind === 'image' ? (
          <ComposerImageTile
            key={`${att.path}-${idx}`}
            att={att}
            index={idx}
            client={client}
            onPreviewImage={onPreviewImage}
            onRemove={() => onChangeAttachments((prev) => prev.filter((_, i) => i !== idx))}
          />
        ) : (
          <span key={`${att.path}-${idx}`} className={`mx-att-chip ${onOpenAttachment && att.path ? 'clickable' : ''}`}>
            {onOpenAttachment && att.path ? (
              <button
                type="button"
                style={{ background: 'transparent', border: 'none', color: 'inherit', padding: 0, cursor: 'pointer', font: 'inherit' }}
                onClick={() => onOpenAttachment(att)}
                title={att.path || att.name}
              >
                {att.name}
              </button>
            ) : (
              <span>{att.name}</span>
            )}
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 18, height: 18 }}
              aria-label="Remove attachment"
              onClick={() => onChangeAttachments((prev) => prev.filter((_, i) => i !== idx))}
            >
              <ChatGlyph name="close" size={12} />
            </button>
          </span>
        ),
      )}
    </div>
  );
}
