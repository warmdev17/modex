import { memo, useCallback, useEffect, useRef, useState } from 'react';
import { ChatGlyph } from './icons/ChatGlyph';
import { MessageBubble } from './MessageBubble';
import { SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import type { ParsedFileLink } from '../lib/fileLinks';
import type { AttachmentItem, ChatMessage, DetailLevel } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface ChatTranscriptProps {
  t: Dict;
  threadId: string;
  messages: ChatMessage[];
  loadingThread: boolean;
  historyCursor: string | null;
  detail: DetailLevel;
  client: ModexWSClient | null;
  onLoadOlder: () => void;
  onPreviewImage: (src: string, alt: string) => void;
  onOpenAttachment?: (att: AttachmentItem) => void;
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void;
  onOpenFileLink?: (link: ParsedFileLink) => void;
}

export const ChatTranscript = memo(function ChatTranscript({
  t,
  threadId,
  messages,
  loadingThread,
  historyCursor,
  detail,
  client,
  onLoadOlder,
  onPreviewImage,
  onOpenAttachment,
  onOpenPreviewLink,
  onOpenFileLink,
}: ChatTranscriptProps) {
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const innerRef = useRef<HTMLDivElement | null>(null);
  const pinnedRef = useRef(true);
  const jumpingRef = useRef(false);
  const jumpTimerRef = useRef<number | null>(null);
  const prevThreadRef = useRef('');
  const [showJump, setShowJump] = useState(false);

  const cancelJump = useCallback(() => {
    jumpingRef.current = false;
    if (jumpTimerRef.current !== null) {
      window.clearTimeout(jumpTimerRef.current);
      jumpTimerRef.current = null;
    }
  }, []);

  useEffect(() => () => cancelJump(), [cancelJump]);

  const handleStreamingAdvance = useCallback(() => {
    const el = scrollRef.current;
    if (el && pinnedRef.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, []);

  const handleScroll = () => {
    const el = scrollRef.current;
    if (!el) return;
    const distance = el.scrollHeight - el.scrollTop - el.clientHeight;
    const isNearBottom = distance < 72;
    if (jumpingRef.current) {
      if (isNearBottom) {
        cancelJump();
        pinnedRef.current = true;
        setShowJump(false);
      }
      return;
    }
    pinnedRef.current = isNearBottom;
    setShowJump(!isNearBottom && el.scrollHeight > el.clientHeight + 120);
  };

  useEffect(() => {
    if (threadId !== prevThreadRef.current) {
      prevThreadRef.current = threadId;
      cancelJump();
      pinnedRef.current = true;
      setShowJump(false);
    }
  }, [cancelJump, threadId]);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el || !pinnedRef.current) return;
    el.scrollTop = el.scrollHeight;
  }, [messages, loadingThread]);

  useEffect(() => {
    const inner = innerRef.current;
    if (!inner || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => {
      const el = scrollRef.current;
      if (el && pinnedRef.current) {
        el.scrollTop = el.scrollHeight;
      }
    });
    observer.observe(inner);
    return () => observer.disconnect();
  }, [threadId]);

  const jumpToBottom = () => {
    const el = scrollRef.current;
    if (!el) return;
    cancelJump();
    jumpingRef.current = true;
    pinnedRef.current = true;
    setShowJump(false);
    jumpTimerRef.current = window.setTimeout(() => {
      jumpTimerRef.current = null;
      jumpingRef.current = false;
    }, 650);
    el.scrollTo({ top: el.scrollHeight, behavior: 'smooth' });
  };

  return (
    <div style={{ flex: 1, minHeight: 0, position: 'relative', display: 'flex', flexDirection: 'column' }}>
      <div
        className="mx-transcript-scroll"
        ref={scrollRef}
        onScroll={handleScroll}
        onWheel={cancelJump}
        onTouchStart={cancelJump}
        onPointerDown={cancelJump}
      >
        <div className="mx-transcript-inner" ref={innerRef}>
          {historyCursor && (
            <div style={{ display: 'flex', justifyContent: 'center' }}>
              <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={onLoadOlder}>
                <ChatGlyph name="send" size={13} />
                <span>{t.loadOlder}</span>
              </button>
            </div>
          )}

          {loadingThread && messages.length === 0 ? (
            <div
              role="status"
              aria-busy="true"
              aria-label="Loading conversation…"
              style={{ display: 'flex', flexDirection: 'column', gap: 18, padding: '8px 0' }}
            >
              <div
                className="mx-skeleton-card"
                style={{
                  alignSelf: 'flex-end',
                  width: '44%',
                  maxWidth: 340,
                  background: 'var(--mx-mantle)',
                  border: '1px solid var(--mx-hairline)',
                  borderRadius: 'var(--mx-r-card)',
                  padding: '12px 14px',
                }}
              >
                <SkeletonLines widths={['86%', '58%']} height={12} gap={8} />
              </div>
              <div className="mx-skeleton-card" style={{ width: '92%' }}>
                <SkeletonLines widths={['36%', '94%', '88%', '64%']} height={13} gap={9} />
              </div>
              <div
                className="mx-skeleton-card"
                style={{
                  alignSelf: 'flex-end',
                  width: '36%',
                  maxWidth: 280,
                  background: 'var(--mx-mantle)',
                  border: '1px solid var(--mx-hairline)',
                  borderRadius: 'var(--mx-r-card)',
                  padding: '12px 14px',
                }}
              >
                <SkeletonLines widths={['78%']} height={12} gap={8} />
              </div>
              <div className="mx-skeleton-card" style={{ width: '86%' }}>
                <SkeletonLines widths={['48%', '96%', '72%']} height={13} gap={9} />
              </div>
            </div>
          ) : (
            messages.map((m) => (
              <MessageBubble
                key={m.id}
                t={t}
                msg={m}
                detail={detail}
                client={client}
                onPreviewImage={onPreviewImage}
                onOpenAttachment={onOpenAttachment}
                onOpenPreviewLink={onOpenPreviewLink}
                onOpenFileLink={onOpenFileLink}
                onStreamingAdvance={m.streaming ? handleStreamingAdvance : undefined}
              />
            ))
          )}
        </div>
      </div>

      {showJump && (
        <button
          type="button"
          className="mx-btn mx-btn-sm mx-btn-outlined"
          onClick={jumpToBottom}
          style={{
            position: 'absolute',
            bottom: 12,
            right: 24,
            zIndex: 15,
            background: 'var(--mx-surface)',
          }}
        >
          <ChatGlyph name="down" size={13} />
          <span>{t.jumpToBottom}</span>
        </button>
      )}
    </div>
  );
});
